package core

import (
	"context"
	"strings"
	"testing"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/fakes"
)

func TestChangeSummary(t *testing.T) {
	tests := []struct {
		name, before, after, want string
		ok                        bool
	}{
		{"one word", "Se reintenta cinco veces.", "Se reintenta siete veces.", "Antes decía «cinco»; ahora dice «siete».", true},
		{"last word keeps no punctuation", "Se rotan cada noventa días.", "Se rotan cada treinta horas.", "Antes decía «noventa días»; ahora dice «treinta horas».", true},
		{"added", "Se firma con HMAC.", "Se firma con HMAC y SHA-256.", "Antes decía «HMAC»; ahora dice «HMAC y SHA-256».", true},
		{"pure insertion", "Se firma siempre.", "Se firma con HMAC siempre.", "Se agregó «con HMAC».", true},
		{"pure deletion", "Se firma con HMAC siempre.", "Se firma siempre.", "Se quitó «con HMAC».", true},
		{"too big", "Uno dos tres cuatro cinco seis.", "Siete ocho nueve diez once doce.", "", false},
		{"identical", "Igual.", "Igual.", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ChangeSummary(tt.before, tt.after)
			if got != tt.want || ok != tt.ok {
				t.Errorf("got (%q, %v), want (%q, %v)", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestExplainSaysWhatChangedFirst(t *testing.T) {
	doc := engineDoc()
	doc.Previous = map[string]string{"s1": "Los webhooks se reintentan tres veces."}
	modified := func(mode domain.ReadingMode, text string) ExplainRequest {
		r := explainReq(RequestExplain, 0)
		r.Mode = mode
		r.Segment.Change = domain.ChangeModified
		r.Segment.Text = text
		return r
	}
	tests := []struct {
		name      string
		req       ExplainRequest
		change    string
		wantFirst string
		source    string
	}{
		{"small edit summarized locally", modified(domain.ModeChangesOnly, "Los webhooks se reintentan cinco veces."), "ignored",
			"Antes decía «tres»; ahora dice «cinco».", "local"},
		{"large edit uses the model", modified(domain.ModeChangesOnly, "Las entregas fallidas pasan a una cola y se reintentan a mano."), "Ahora los fallos van a una cola manual",
			"Ahora los fallos van a una cola manual.", "model"},
		{"no summary at all", modified(domain.ModeChangesOnly, "Las entregas fallidas pasan a una cola y se reintentan a mano."), "",
			"Este párrafo cambió.", "none"},
		{"other modes don't announce changes", modified(domain.ModeExplainOnly, "Los webhooks se reintentan cinco veces."), "x",
			"Claim.", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := fakes.NewMetrics()
			llm := fakes.NewLLM()
			llm.QueueStructured(modelJSON(t, modelExplanation{Claim: "Claim.", Change: tt.change, Confidence: "high"}))
			got, err := NewExplanationEngine(llm, nil, m, doc, "").Explain(context.Background(), tt.req)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) == 0 || got[0].Text != tt.wantFirst {
				t.Fatalf("first sentence %q, want %q (all: %q)", got, tt.wantFirst, got)
			}
			user := llm.Requests()[0].Messages[2].Content
			if hasPrev := strings.Contains(user, "previous text"); hasPrev != (tt.source != "") {
				t.Errorf("previous text in prompt = %v", hasPrev)
			}
			if tt.source != "" {
				if s := m.Sum(ports.MetricChangeSummaries, ports.A("summary.source", tt.source)); s != 1 {
					t.Errorf("summary source %s = %v", tt.source, s)
				}
			}
			if v := m.Violations(); len(v) > 0 {
				t.Errorf("violations: %v", v)
			}
		})
	}
}
