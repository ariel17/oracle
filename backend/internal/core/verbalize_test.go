package core

import (
	"bufio"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/fakes"
)

// rawSymbols must never reach the speech engine (#18).
var rawSymbols = []string{"{", "}", "|", "->", "=>", "<", ">", "[", "]", "`", "*", "#", "_", "=", "~", "$", "\\", "/", "://"}

func TestVerbalizeFixturesHaveNoRawSymbols(t *testing.T) {
	f, err := os.Open("testdata/unspeakable.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m := fakes.NewMetrics()
	v := NewVerbalizer(map[string]string{"DLQ": "cola de mensajes fallidos"}, m)
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "# ") {
			continue
		}
		n++
		got := v.Sentence(context.Background(), line)
		for _, sym := range rawSymbols {
			if strings.Contains(got, sym) {
				t.Errorf("%q\n  → %q still has %q", line, got, sym)
			}
		}
		if strings.TrimSpace(got) == "" {
			t.Errorf("%q verbalized to nothing", line)
		}
	}
	if n < 10 {
		t.Fatalf("only %d fixtures read", n)
	}
	if v := m.Violations(); len(v) > 0 {
		t.Errorf("metric violations: %v", v)
	}
}

func TestVerbalizeCases(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"arrow", "cliente -> API", "cliente a API"},
		{"comparison", "si n >= 5", "si n mayor o igual que 5"},
		{"inequality and conjunction", "a != b && c == d", "a distinto de b y c igual a d"},
		{"assignment", "x = 3", "x igual a 3"},
		{"snake case", "max_retry_count", "max retry count"},
		{"code span", "llama a `retry`", "llama a retry"},
		{"url with path", "Ver https://www.example.com/docs/retry-policy.html.", "Ver un enlace a example.com, sobre retry policy."},
		{"url host only", "en https://example.com/", "en un enlace a example.com"},
		{"file path", "en backend/internal/core/explain.go hay", "en el archivo explain.go hay"},
		{"relative path", "mirá ./app/src/main.ts", "mirá el archivo main.ts"},
		{"percent", "el 100% de", "el 100 por ciento de"},
		{"plain text untouched", "Se reintenta cinco veces.", "Se reintenta cinco veces."},
		{"y/o is not a path", "uno y/o otro", "uno y o otro"},
	}
	v := NewVerbalizer(nil, nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := v.Sentence(context.Background(), tt.in); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAcronymExpandedOncePerSession(t *testing.T) {
	m := fakes.NewMetrics()
	glossary := map[string]string{
		"HMAC":       "código de autenticación con clave. Se usa para firmar.",
		"DLQ":        "cola de mensajes fallidos",
		"SLA":        "un acuerdo de nivel de servicio que define con mucho detalle cuánto puede fallar el sistema por mes",
		"idempotent": "que repetirlo no cambia el resultado",
	}
	v := NewVerbalizer(glossary, m)
	ctx := context.Background()
	got := v.Sentences(ctx, []string{
		"Cada entrega se firma con HMAC.",
		"El HMAC va en un header.",
		"Lo fallido va a la DLQ, y la DLQ se revisa a mano.",
		"El SLA es de un minuto.",
	})
	want := []string{
		"Cada entrega se firma con HMAC, código de autenticación con clave.",
		"El HMAC va en un header.",
		"Lo fallido va a la DLQ, cola de mensajes fallidos, y la DLQ se revisa a mano.",
		"El SLA es de un minuto.", // definition too long to say inline
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("sentence %d = %q, want %q", i, got[i], want[i])
		}
	}
	if s := m.Sum(ports.MetricSpeechConversions, ports.A("conversion.kind", "acronym")); s != 2 {
		t.Errorf("acronym conversions = %v, want 2", s)
	}

	// A new session expands again.
	again := NewVerbalizer(glossary, nil).Sentence(ctx, "El HMAC va en un header.")
	if !strings.Contains(again, "código de autenticación") {
		t.Errorf("new session didn't expand: %q", again)
	}
	if v := m.Violations(); len(v) > 0 {
		t.Errorf("metric violations: %v", v)
	}
}

func TestVerbalizingSpeakerKeepsSentenceCount(t *testing.T) {
	sp := &speaker{}
	vs := VerbalizingSpeaker{Speaker: sp, Verbalizer: NewVerbalizer(nil, nil)}
	in := []string{"a -> b.", "`x`", "Tercera."}
	if err := vs.Speak(context.Background(), FromSpec(in)); err != nil {
		t.Fatal(err)
	}
	got := sp.last()
	if len(got) != len(in) || got[0] != "a a b." || got[1] != "x" {
		t.Errorf("spoke %q", got)
	}
}

func TestReadAndExplainNeverReadsTablesOrCode(t *testing.T) {
	segs := []domain.Segment{
		{ID: "t1", Order: 1, Type: domain.SegmentTable, Sentences: []string{"| a | b |", "| 1 | 2 |"}},
		{ID: "c1", Order: 2, Type: domain.SegmentCode, Sentences: []string{"func f() {}"}},
		{ID: "p1", Order: 3, Type: domain.SegmentParagraph, Sentences: []string{"Texto."}},
	}
	h := start(t, Config{Mode: domain.ModeReadAndExplain, Segments: segs}, &speaker{}, &explainer{})
	h.waitState(StateExplaining, "t1")
	h.waitState(StateWindow, "t1")
	h.clock.Advance(1500 * time.Millisecond)
	h.waitState(StateExplaining, "c1")
	h.waitState(StateWindow, "c1")
	h.clock.Advance(1500 * time.Millisecond)
	h.waitState(StateReading, "p1")
	for _, call := range h.sp.all() {
		for _, s := range call {
			if strings.Contains(s, "|") || strings.Contains(s, "{") {
				t.Errorf("read raw table or code: %q", s)
			}
		}
	}
}

func TestExplainTaskForTablesAndCode(t *testing.T) {
	for typ, want := range map[domain.SegmentType]string{
		domain.SegmentTable:     "table",
		domain.SegmentCode:      "code block",
		domain.SegmentParagraph: "Explain this segment",
	} {
		req := explainReq(RequestExplain, 0)
		req.Segment.Type = typ
		if got := taskFor(req); !strings.Contains(got, want) {
			t.Errorf("%s: task %q doesn't mention %q", typ, got, want)
		}
	}
}

func (s *speaker) all() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]string(nil), s.calls...)
}
