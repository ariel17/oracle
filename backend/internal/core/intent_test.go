package core

import (
	"bufio"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/fakes"
)

// labeled is one row of testdata/intents.tsv.
type labeled struct {
	utterance string
	kind      IntentKind
	target    string
}

func loadLabeled(t *testing.T) []labeled {
	t.Helper()
	f, err := os.Open("testdata/intents.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []labeled
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") || strings.TrimSpace(line) == "" {
			continue
		}
		cols := strings.Split(line, "\t")
		l := labeled{utterance: cols[0], kind: IntentKind(cols[1])}
		if len(cols) > 2 {
			l.target = cols[2]
		}
		out = append(out, l)
	}
	if len(out) < 150 {
		t.Fatalf("labeled set has %d utterances, want at least 150", len(out))
	}
	return out
}

func TestNormalizeUtterance(t *testing.T) {
	tests := map[string]string{
		"¿Por qué?":        "por que",
		"  Dale,   SEGUÍ!": "dale segui",
		"Ajá…":             "aja",
		"I don't get it":   "i dont get it",
		"exactly-once?":    "exactly-once",
		"¡¿…?!":            "",
	}
	for in, want := range tests {
		if got := normalizeUtterance(in); got != want {
			t.Errorf("normalizeUtterance(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestFastPathNeverMisclassifies checks every labeled utterance the fast path
// claims: a wrong local match would skip the model and act on the wrong intent.
func TestFastPathNeverMisclassifies(t *testing.T) {
	var matched int
	for _, l := range loadLabeled(t) {
		in, ok := fastPath(normalizeUtterance(l.utterance))
		if !ok {
			continue
		}
		matched++
		if in.Kind != l.kind || (l.kind == IntentNavigate && in.Target != l.target) {
			t.Errorf("fast path: %q → %s %q, labeled %s %q", l.utterance, in.Kind, in.Target, l.kind, l.target)
		}
	}
	t.Logf("fast path handles %d of the labeled utterances without a model call", matched)
	if matched < 40 {
		t.Errorf("fast path covers only %d utterances; the common short ones should not need the model", matched)
	}
}

func TestDetectFastPath(t *testing.T) {
	llm := fakes.NewLLM()
	d := NewIntentDetector(llm, nil, "")
	tests := []struct {
		in   string
		want Intent
	}{
		{"", Intent{Kind: IntentNoise}},
		{"   ", Intent{Kind: IntentNoise}},
		{"Dale, seguí", Intent{Kind: IntentContinue}},
		{"ajá", Intent{Kind: IntentNoise}},
		{"¿Cómo?", Intent{Kind: IntentRepeat}},
		{"Pará", Intent{Kind: IntentPause}},
		{"Volvé al anterior", Intent{Kind: IntentNavigate, Target: TargetPrevious}},
		{"¿Por qué?", Intent{Kind: IntentWhy, Text: "por que"}},
	}
	for _, tt := range tests {
		got := d.Detect(context.Background(), tt.in)
		if !got.FastPath || got.Intent != tt.want || got.Err != nil {
			t.Errorf("Detect(%q) = %+v, want fast %+v", tt.in, got, tt.want)
		}
	}
	if n := len(llm.Requests()); n != 0 {
		t.Fatalf("fast path made %d model calls", n)
	}
}

func TestDetectWithModel(t *testing.T) {
	tests := []struct {
		name   string
		reply  string
		in     string
		want   Intent
		hasErr bool
	}{
		{name: "question keeps the user's words", reply: `{"intent":"free_question","target":""}`, in: "¿Qué es un broker?", want: Intent{Kind: IntentQuestion, Text: "¿Qué es un broker?"}},
		{name: "why with a concept", reply: `{"intent":"why","target":""}`, in: "¿Por qué Kafka?", want: Intent{Kind: IntentWhy, Text: "¿Por qué Kafka?"}},
		{name: "note", reply: `{"intent":"note","target":""}`, in: "Anotá que falta el rollback", want: Intent{Kind: IntentNote, Text: "Anotá que falta el rollback"}},
		{name: "navigate to a section", reply: `{"intent":"navigate","target":"seguridad"}`, in: "Andá a seguridad", want: Intent{Kind: IntentNavigate, Target: "seguridad"}},
		{name: "navigate keyword is normalized", reply: `{"intent":"navigate","target":"Previous"}`, in: "Volvé un párrafo", want: Intent{Kind: IntentNavigate, Target: TargetPrevious}},
		{name: "navigate without target falls back", reply: `{"intent":"navigate","target":""}`, in: "Andá", want: Intent{Kind: IntentQuestion, Text: "Andá"}},
		{name: "continue drops text", reply: `{"intent":"continue","target":""}`, in: "Bien, continuá", want: Intent{Kind: IntentContinue}},
		{name: "unknown intent falls back", reply: `{"intent":"open_pr","target":""}`, in: "Abrí otro PR", want: Intent{Kind: IntentQuestion, Text: "Abrí otro PR"}},
		{name: "malformed reply falls back", reply: `not json`, in: "algo raro", want: Intent{Kind: IntentQuestion, Text: "algo raro"}, hasErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			llm := fakes.NewLLM()
			llm.QueueStructured([]byte(tt.reply))
			got := NewIntentDetector(llm, nil, "").Detect(context.Background(), tt.in)
			if got.FastPath || got.Intent != tt.want || (got.Err != nil) != tt.hasErr {
				t.Fatalf("Detect(%q) = %+v, want %+v (err %v)", tt.in, got, tt.want, tt.hasErr)
			}
			req := llm.Requests()[0]
			if req.Model != IntentModel || len(req.Messages) != 2 || req.Messages[1].Content != tt.in || req.Messages[0].Role != ports.RoleSystem {
				t.Fatalf("request = %+v", req)
			}
		})
	}
}

func TestDetectModelFailureFallsBack(t *testing.T) {
	llm := fakes.NewLLM()
	llm.Err = errors.New("provider down")
	got := NewIntentDetector(llm, nil, "custom-model").Detect(context.Background(), "¿Qué pasa si se cae?")
	if got.Err == nil || got.Intent != (Intent{Kind: IntentQuestion, Text: "¿Qué pasa si se cae?"}) {
		t.Fatalf("Detect = %+v, want a free question and the error", got)
	}
}

func TestDetectCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	llm := fakes.NewLLM()
	llm.QueueStructured([]byte(`{"intent":"why","target":""}`))
	got := NewIntentDetector(llm, nil, "").Detect(ctx, "¿Y la retención por qué?")
	if !errors.Is(got.Err, context.Canceled) || got.Intent.Kind != IntentQuestion {
		t.Fatalf("Detect on a cancelled context = %+v", got)
	}
}
