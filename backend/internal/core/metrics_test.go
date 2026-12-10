package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/fakes"
)

func checkViolations(t *testing.T, m *fakes.Metrics) {
	t.Helper()
	if v := m.Violations(); len(v) > 0 {
		t.Errorf("metric violations: %v", v)
	}
}

func TestPreprocessMetrics(t *testing.T) {
	m := fakes.NewMetrics()
	clock := fakes.NewClock(time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC))
	p := NewPreprocessor(&specLLM{}, fakes.NewStore(), PreprocessOptions{Metrics: m, Clock: clock})
	doc := domain.Document{ID: "d1", ContentHash: "h1"}
	for range 2 {
		if _, err := p.Run(context.Background(), doc, testSegments(12), nil); err != nil {
			t.Fatal(err)
		}
	}
	size := ports.A("spec.size_bucket", "le50")
	if n := len(m.Points(ports.MetricPreprocess, size, ports.A("cache.hit", "false"))); n != 1 {
		t.Errorf("fresh runs = %d, want 1", n)
	}
	if n := len(m.Points(ports.MetricPreprocess, size, ports.A("cache.hit", "true"))); n != 1 {
		t.Errorf("cached runs = %d, want 1", n)
	}

	failing := NewPreprocessor(&specLLM{failOn: "s1"}, fakes.NewStore(), PreprocessOptions{Metrics: m, Clock: clock})
	if _, err := failing.Run(context.Background(), domain.Document{ID: "d2"}, testSegments(3), nil); err == nil {
		t.Fatal("want failure")
	}
	if got := m.Sum(ports.MetricErrors, ports.A("component", "preprocess")); got != 1 {
		t.Errorf("errors = %v, want 1", got)
	}
	if n := len(m.Points(ports.MetricPreprocess, ports.A("error.type", "error"))); n != 1 {
		t.Errorf("failed runs = %d, want 1", n)
	}

	// Without a clock nothing is timed, and nothing breaks.
	untimed := fakes.NewMetrics()
	q := NewPreprocessor(&specLLM{}, fakes.NewStore(), PreprocessOptions{Metrics: untimed})
	if _, err := q.Run(context.Background(), domain.Document{ID: "d3"}, testSegments(2), nil); err != nil {
		t.Fatal(err)
	}
	if n := len(untimed.Points(ports.MetricPreprocess)); n != 0 {
		t.Errorf("timed without a clock: %d points", n)
	}
	checkViolations(t, m)
}

func TestExplanationEngineMetrics(t *testing.T) {
	m := fakes.NewMetrics()
	llm := fakes.NewLLM()
	llm.QueueStructured(modelJSON(t, modelExplanation{Claim: "c", Confidence: "high"}))
	e := NewExplanationEngine(llm, fakes.NewStore(), m, engineDoc(), "")
	for range 2 {
		if _, err := e.Explain(context.Background(), explainReq(RequestExplain, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if got := m.Sum(ports.MetricExplainCache, ports.A("cache.hit", "false")); got != 1 {
		t.Errorf("misses = %v, want 1", got)
	}
	if got := m.Sum(ports.MetricExplainCache, ports.A("cache.hit", "true")); got != 1 {
		t.Errorf("hits = %v, want 1", got)
	}

	llm.Err = errors.New("down")
	if _, err := e.Explain(context.Background(), explainReq(RequestWhy, 1)); err == nil {
		t.Fatal("want error")
	}
	if got := m.Sum(ports.MetricErrors, ports.A("component", "explain")); got != 1 {
		t.Errorf("errors = %v, want 1", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	llm.Err = nil
	_, _ = e.Explain(ctx, explainReq(RequestWhy, 1))
	if got := m.Sum(ports.MetricErrors); got != 1 {
		t.Errorf("a cancellation counted as an error: %v", got)
	}
	checkViolations(t, m)
}

func TestIntentDetectorMetrics(t *testing.T) {
	m := fakes.NewMetrics()
	llm := fakes.NewLLM()
	llm.QueueStructured([]byte(`{"intent":"example","target":""}`))
	d := NewIntentDetector(llm, m, "")
	d.Detect(context.Background(), "Dale, seguí")
	d.Detect(context.Background(), "¿Me das un caso concreto de esto?")
	llm.Err = errors.New("down")
	d.Detect(context.Background(), "¿Y si el receptor se cae a mitad?")

	for _, tc := range []struct{ kind, path string }{
		{"continue", "fast"}, {"example", "model"}, {"free_question", "fallback"},
	} {
		if got := m.Sum(ports.MetricIntentDetections, ports.A("intent.kind", tc.kind), ports.A("intent.path", tc.path)); got != 1 {
			t.Errorf("%s/%s = %v, want 1", tc.kind, tc.path, got)
		}
	}
	checkViolations(t, m)
}
