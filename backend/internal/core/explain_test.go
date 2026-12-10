package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/fakes"
)

func engineDoc() DocContext {
	return DocContext{
		Document: domain.Document{
			ID: "doc", Title: "Webhooks",
			Summary:  "Cómo se entregan los webhooks.",
			Glossary: map[string]string{"HMAC": "firma con clave", "DLQ": "cola de fallidos"},
		},
		Segments: []domain.Segment{
			{ID: "s1", SectionPath: []string{"Webhooks", "Entrega"}, Text: "Los webhooks se reintentan cinco veces."},
			{ID: "s2", SectionPath: []string{"Webhooks", "Seguridad"}, Text: "Cada entrega se firma con HMAC."},
		},
		References: []domain.Reference{{SourceID: "s1", TargetID: "s2", Kind: "depends_on"}},
		PRTitle:    "Spec de webhooks",
		PRComments: map[string]string{"c1": "Cinco reintentos alcanzan para el SLA."},
	}
}

func modelJSON(t *testing.T, m modelExplanation) []byte {
	t.Helper()
	if m.Reasons == nil {
		m.Reasons = []modelReason{}
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func explainReq(kind RequestKind, level int) ExplainRequest {
	return ExplainRequest{
		Kind: kind, Level: level, Mode: domain.ModeExplainOnly,
		Segment:    engineDoc().Segments[0],
		AnchorText: "Los webhooks se reintentan cinco veces.",
	}
}

func TestVerifyOrigins(t *testing.T) {
	tests := []struct {
		name       string
		in         modelReason
		wantOrigin domain.Origin
		wantRef    string
	}{
		{"spec citation that exists", modelReason{"se firma", "spec", "s2"}, domain.OriginSpec, "s2"},
		{"fabricated spec citation", modelReason{"lo pide legal", "spec", "s99"}, domain.OriginInference, ""},
		{"spec citation without ref", modelReason{"lo pide legal", "spec", ""}, domain.OriginInference, ""},
		{"pr comment that exists", modelReason{"alcanza para el SLA", "pr", "c1"}, domain.OriginPR, "c1"},
		{"fabricated pr comment", modelReason{"el autor lo quiso", "pr", "c9"}, domain.OriginInference, ""},
		{"deduction drops its ref", modelReason{"se deduce", "deduction", "s1"}, domain.OriginDeduction, ""},
		{"unknown origin", modelReason{"algo", "author", "s1"}, domain.OriginInference, ""},
		{"inference keeps no ref", modelReason{"quizá", "inference", "s1"}, domain.OriginInference, ""},
	}
	e := NewExplanationEngine(fakes.NewLLM(), nil, nil, engineDoc(), "")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exp := e.verify(explainReq(RequestWhy, 1), modelExplanation{Claim: "c", Reasons: []modelReason{tt.in}, Confidence: "high"})
			if len(exp.Reasons) != 1 {
				t.Fatalf("reasons = %d, want 1", len(exp.Reasons))
			}
			got := exp.Reasons[0]
			if got.Origin != tt.wantOrigin || got.Ref != tt.wantRef {
				t.Errorf("got (%s, %q), want (%s, %q)", got.Origin, got.Ref, tt.wantOrigin, tt.wantRef)
			}
			if err := exp.Validate(); err != nil {
				t.Errorf("verified explanation invalid: %v", err)
			}
		})
	}
}

func TestVerifyNormalizesConfidenceAndLevel(t *testing.T) {
	e := NewExplanationEngine(fakes.NewLLM(), nil, nil, engineDoc(), "")
	req := explainReq(RequestWhy, 7)
	exp := e.verify(req, modelExplanation{Claim: " c ", Confidence: "certain", Reasons: []modelReason{{Text: "  ", Origin: "spec", Ref: "s1"}}})
	if exp.Confidence != domain.ConfidenceLow {
		t.Errorf("confidence = %q, want low", exp.Confidence)
	}
	if exp.Level != domain.MaxDepth {
		t.Errorf("level = %d, want %d", exp.Level, domain.MaxDepth)
	}
	if len(exp.Reasons) != 0 {
		t.Errorf("empty reason kept: %+v", exp.Reasons)
	}
	if exp.Claim != "c" {
		t.Errorf("claim = %q", exp.Claim)
	}
}

func TestExplainSpeaksOriginAndUngroundedFirst(t *testing.T) {
	tests := []struct {
		name    string
		model   modelExplanation
		want    []string // substrings, in order
		notWant []string
	}{
		{
			name: "spec reason names the section",
			model: modelExplanation{Claim: "Se reintenta cinco veces.", Confidence: "high",
				Reasons: []modelReason{{Text: "Cada entrega va firmada", Origin: "spec", Ref: "s2"}}},
			want:    []string{"Se reintenta cinco veces.", "Según la sección Seguridad, cada entrega va firmada."},
			notWant: []string{"no lo justifica"},
		},
		{
			name: "no grounded reason says so before the inference",
			model: modelExplanation{Claim: "Se reintenta cinco veces.", Confidence: "medium",
				Reasons: []modelReason{{Text: "Lo exige el equipo legal", Origin: "spec", Ref: "nope"}}},
			want: []string{"Se reintenta cinco veces.", "El spec no lo justifica.", "Una razón probable es que lo exige el equipo legal."},
		},
		{
			name: "pr and deduction are said out loud",
			model: modelExplanation{Claim: "C.", Confidence: "high", Reasons: []modelReason{
				{Text: "Cinco alcanzan para el SLA", Origin: "pr", Ref: "c1"},
				{Text: "El backoff es exponencial", Origin: "deduction"},
			}},
			want: []string{"En el review del PR, cinco alcanzan para el SLA.", "Se deduce de otras partes del spec que el backoff es exponencial."},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			llm := fakes.NewLLM()
			llm.QueueStructured(modelJSON(t, tt.model))
			e := NewExplanationEngine(llm, fakes.NewStore(), nil, engineDoc(), "")
			got, err := e.Explain(context.Background(), explainReq(RequestExplain, 0))
			if err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(Texts(got), "\n")
			pos := 0
			for _, w := range tt.want {
				i := strings.Index(joined[pos:], w)
				if i < 0 {
					t.Fatalf("missing %q (in order) in:\n%s", w, joined)
				}
				pos += i + len(w)
			}
			for _, w := range tt.notWant {
				if strings.Contains(joined, w) {
					t.Errorf("unexpected %q in:\n%s", w, joined)
				}
			}
		})
	}
}

func TestExplainCachesWalkthroughExplanations(t *testing.T) {
	llm := fakes.NewLLM()
	llm.QueueStructured(modelJSON(t, modelExplanation{Claim: "Se reintenta.", Confidence: "high"}))
	store := fakes.NewStore()
	e := NewExplanationEngine(llm, store, nil, engineDoc(), "")
	req := explainReq(RequestExplain, 0)

	first, err := e.Explain(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	second, err := e.Explain(context.Background(), req) // no scripted result left: must hit the cache
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if strings.Join(Texts(first), "|") != strings.Join(Texts(second), "|") {
		t.Errorf("cached %q, want %q", second, first)
	}
	if n := len(llm.Requests()); n != 1 {
		t.Errorf("llm calls = %d, want 1", n)
	}
	if _, err := store.GetExplanation(context.Background(), ports.ExplanationKey{SegmentID: "s1", Level: 0, Mode: domain.ModeExplainOnly}); err != nil {
		t.Errorf("not cached: %v", err)
	}

	// A different mode is a different cache entry.
	other := req
	other.Mode = domain.ModeSkim
	if _, err := e.Explain(context.Background(), other); err == nil {
		t.Error("skim mode reused the explain-only cache entry")
	}
}

func TestExplainDoesNotCacheInterruptions(t *testing.T) {
	llm := fakes.NewLLM()
	llm.QueueStructured(
		modelJSON(t, modelExplanation{Claim: "A.", Confidence: "high"}),
		modelJSON(t, modelExplanation{Claim: "B.", Confidence: "high"}),
	)
	e := NewExplanationEngine(llm, fakes.NewStore(), nil, engineDoc(), "")
	req := explainReq(RequestQuestion, 1)
	req.Question = "¿cuántas veces?"
	for range 2 {
		if _, err := e.Explain(context.Background(), req); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(llm.Requests()); n != 2 {
		t.Errorf("llm calls = %d, want 2", n)
	}
}

func TestExplainByKind(t *testing.T) {
	model := modelExplanation{
		Claim:        "Se reintenta cinco veces.",
		Reasons:      []modelReason{{Text: "Lo dice la sección", Origin: "spec", Ref: "s1"}},
		Assumptions:  []string{"El receptor es idempotente"},
		Alternatives: []string{"Reintentar sin límite"},
		Examples:     []string{"Si el receptor responde 500, se reintenta a los 2 segundos"},
		Confidence:   "low",
	}
	tests := []struct {
		name    string
		req     ExplainRequest
		want    []string
		notWant []string
	}{
		{"why level 1 gives assumptions", explainReq(RequestWhy, 1),
			[]string{"Esto supone que el receptor es idempotente.", "No estoy seguro", "¿Sigo?"},
			[]string{"Se reintenta cinco veces.", "Otra opción"}},
		{"why level 2 adds alternatives", explainReq(RequestWhy, 2),
			[]string{"Otra opción habría sido reintentar sin límite."}, nil},
		{"example", explainReq(RequestExample, 1),
			[]string{"Si el receptor responde 500", "¿Sigo?"}, []string{"Según"}},
		{"alternatives", explainReq(RequestAlternatives, 1),
			[]string{"Una alternativa era reintentar sin límite."}, nil},
		{"walkthrough level 0 skips assumptions and the prompt", explainReq(RequestExplain, 0),
			[]string{"Se reintenta cinco veces."}, []string{"supone", "¿Sigo?", "No estoy seguro"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			llm := fakes.NewLLM()
			llm.QueueStructured(modelJSON(t, model))
			e := NewExplanationEngine(llm, nil, nil, engineDoc(), "")
			got, err := e.Explain(context.Background(), tt.req)
			if err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(Texts(got), "\n")
			for _, w := range tt.want {
				if !strings.Contains(joined, w) {
					t.Errorf("missing %q in:\n%s", w, joined)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(joined, w) {
					t.Errorf("unexpected %q in:\n%s", w, joined)
				}
			}
		})
	}
}

func TestExplainSkimSaysOnlyTheClaim(t *testing.T) {
	llm := fakes.NewLLM()
	llm.QueueStructured(modelJSON(t, modelExplanation{Claim: "Reintenta cinco veces.", Confidence: "high",
		Reasons: []modelReason{{Text: "x", Origin: "spec", Ref: "s1"}}}))
	e := NewExplanationEngine(llm, nil, nil, engineDoc(), "")
	req := explainReq(RequestExplain, 0)
	req.Mode = domain.ModeSkim
	got, err := e.Explain(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Text != "Reintenta cinco veces." {
		t.Errorf("got %q", got)
	}
}

func TestExplainRequestCarriesContext(t *testing.T) {
	llm := fakes.NewLLM()
	llm.QueueStructured(
		modelJSON(t, modelExplanation{Claim: "Primera afirmación.", Confidence: "high"}),
		modelJSON(t, modelExplanation{Claim: "Segunda.", Confidence: "high"}),
	)
	e := NewExplanationEngine(llm, nil, nil, engineDoc(), "model-x")
	if _, err := e.Explain(context.Background(), explainReq(RequestExplain, 0)); err != nil {
		t.Fatal(err)
	}
	req := explainReq(RequestWhy, 1)
	if _, err := e.Explain(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	reqs := llm.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	r := reqs[1]
	if r.Model != "model-x" {
		t.Errorf("model = %q", r.Model)
	}
	system := r.Messages[1].Content
	for _, w := range []string{"Spec de webhooks", "Cómo se entregan", "DLQ: cola de fallidos", "[s2]"} {
		if !strings.Contains(system, w) {
			t.Errorf("system context missing %q", w)
		}
	}
	if strings.Index(system, "DLQ") > strings.Index(system, "HMAC:") {
		t.Error("glossary not sorted: the cached prefix would change between calls")
	}
	if reqs[0].Messages[1].Content != system {
		t.Error("system context differs between calls; prompt caching would miss")
	}
	user := r.Messages[2].Content
	for _, w := range []string{"asked why", "Webhooks > Entrega", "interrupted at this sentence", "depends_on [s2]", "Primera afirmación."} {
		if !strings.Contains(user, w) {
			t.Errorf("user message missing %q:\n%s", w, user)
		}
	}
}

func TestExplainErrors(t *testing.T) {
	ctx := context.Background()

	llm := fakes.NewLLM()
	llm.Err = errors.New("boom")
	if _, err := NewExplanationEngine(llm, nil, nil, engineDoc(), "").Explain(ctx, explainReq(RequestExplain, 0)); err == nil {
		t.Error("llm error not returned")
	}

	llm = fakes.NewLLM()
	llm.QueueStructured([]byte("not json"))
	if _, err := NewExplanationEngine(llm, nil, nil, engineDoc(), "").Explain(ctx, explainReq(RequestExplain, 0)); err == nil {
		t.Error("bad json not reported")
	}

	llm = fakes.NewLLM()
	llm.QueueStructured(modelJSON(t, modelExplanation{Claim: "c", Confidence: "high"}))
	req := explainReq(RequestExplain, 0)
	req.Segment.ID = ""
	if _, err := NewExplanationEngine(llm, nil, nil, engineDoc(), "").Explain(ctx, req); err == nil {
		t.Error("invalid explanation not reported")
	}

	ctxDone, cancel := context.WithCancel(ctx)
	cancel()
	llm = fakes.NewLLM()
	llm.QueueStructured(modelJSON(t, modelExplanation{Claim: "c", Confidence: "high"}))
	if _, err := NewExplanationEngine(llm, fakes.NewStore(), nil, engineDoc(), "").Explain(ctxDone, explainReq(RequestExplain, 0)); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: err = %v", err)
	}
}

func TestShortSentences(t *testing.T) {
	long := "El sistema reintenta cada entrega fallida, con un backoff exponencial que empieza en dos segundos, " +
		"y la manda a la cola de fallidos cuando agota los cinco intentos configurados por defecto en el servicio."
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{"short gets a period", "Se firma con HMAC", []string{"Se firma con HMAC."}},
		{"parentheses and lists removed", "- Usa una cola (Kafka) y `retry`", []string{"Usa una cola, Kafka, y retry."}},
		{"empty", "  ", nil},
		{"question kept", "¿Sigo?", []string{"¿Sigo?"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := shortSentences(tt.in)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
	t.Run("long is split under the limit at clause boundaries", func(t *testing.T) {
		got := shortSentences(long)
		if len(got) < 2 {
			t.Fatalf("not split: %q", got)
		}
		for _, s := range got {
			if n := len(strings.Fields(s)); n > maxSpokenWords {
				t.Errorf("%d words: %q", n, s)
			}
			if strings.ContainsAny(s, "()[]") {
				t.Errorf("brackets left: %q", s)
			}
		}
		if !strings.HasSuffix(got[0], "segundos.") { // the comma nearest the middle
			t.Errorf("first part %q didn't break at the comma", got[0])
		}
	})
	t.Run("no commas still splits", func(t *testing.T) {
		got := shortSentences(strings.Repeat("palabra ", 50))
		for _, s := range got {
			if n := len(strings.Fields(s)); n > maxSpokenWords {
				t.Errorf("%d words: %q", n, s)
			}
		}
	})
}

func TestLowerFirstKeepsAcronyms(t *testing.T) {
	for in, want := range map[string]string{"HMAC firma": "HMAC firma", "Cada uno": "cada uno", "": "", "É": "é"} {
		if got := lowerFirst(in); got != want {
			t.Errorf("lowerFirst(%q) = %q, want %q", in, got, want)
		}
	}
}

// Level-0 explanations must fit in 20–45 s of speech (#17). At the ~150
// words per minute of Spanish TTS that is 50–112 words; the engine bounds
// level 0 to the claim and two reasons, so a model answer within the prompt's
// limits can't exceed it.
func TestLevelZeroFitsSpeechBudget(t *testing.T) {
	twenty := strings.TrimSpace(strings.Repeat("palabra ", 19)) + " fin"
	model := modelExplanation{Claim: twenty, Confidence: "high", Assumptions: []string{twenty, twenty}}
	for range 6 {
		model.Reasons = append(model.Reasons, modelReason{Text: twenty, Origin: "spec", Ref: "s1"})
	}
	llm := fakes.NewLLM()
	llm.QueueStructured(modelJSON(t, model))
	got, err := NewExplanationEngine(llm, nil, nil, engineDoc(), "").Explain(context.Background(), explainReq(RequestExplain, 0))
	if err != nil {
		t.Fatal(err)
	}
	words := len(strings.Fields(strings.Join(Texts(got), " ")))
	if secs := float64(words) / 150 * 60; secs > 45 {
		t.Errorf("level 0 is %d words ≈ %.0f s, over 45 s", words, secs)
	}
}

func TestSpokenSentencesCarryOrigins(t *testing.T) {
	model := modelExplanation{
		Claim: "Se reintenta cinco veces.", Confidence: "low",
		Reasons: []modelReason{
			{Text: "Lo pide la sección", Origin: "spec", Ref: "s2"},
			{Text: "El SLA lo exige", Origin: "pr", Ref: "c1"},
			{Text: "Combina dos reglas", Origin: "deduction"},
			{Text: "Lo inventé", Origin: "spec", Ref: "nope"},
		},
		Assumptions: []string{"El receptor es idempotente"},
	}
	llm := fakes.NewLLM()
	llm.QueueStructured(modelJSON(t, model))
	store := fakes.NewStore()
	e := NewExplanationEngine(llm, store, nil, engineDoc(), "")
	got, err := e.Explain(context.Background(), explainReq(RequestWhy, 1))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]domain.Origin{
		"Según la sección Seguridad":           domain.OriginSpec,
		"En el review del PR":                  domain.OriginPR,
		"Se deduce de otras partes":            domain.OriginDeduction,
		"Una razón probable es que lo inventé": domain.OriginInference,
		"Esto supone que":                      domain.OriginInference,
		"No estoy seguro":                      "",
		"¿Sigo?":                               "",
	}
	for prefix, origin := range want {
		found := false
		for _, s := range got {
			if strings.HasPrefix(s.Text, prefix) {
				found = true
				if s.Origin != origin {
					t.Errorf("%q: origin %q, want %q", s.Text, s.Origin, origin)
				}
			}
		}
		if !found {
			t.Errorf("no sentence starting %q in %q", prefix, Texts(got))
		}
	}

	// Origins survive the cache.
	llm.QueueStructured(modelJSON(t, model))
	first, _ := e.Explain(context.Background(), explainReq(RequestExplain, 0))
	cached, err := e.Explain(context.Background(), explainReq(RequestExplain, 0))
	if err != nil || len(cached) != len(first) {
		t.Fatalf("cached = %v, %v", cached, err)
	}
	for i := range first {
		if cached[i] != first[i] {
			t.Errorf("cached[%d] = %+v, want %+v", i, cached[i], first[i])
		}
	}
	if first[0].Origin != domain.OriginSpec {
		t.Errorf("claim origin = %q", first[0].Origin)
	}
	if got := splitSpoken("legacy line"); got[0].Origin != domain.OriginInference {
		t.Errorf("legacy cache line origin = %q", got[0].Origin)
	}
}
