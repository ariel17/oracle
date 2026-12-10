package ports

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestInstrumentsCatalog(t *testing.T) {
	seen := map[string]bool{}
	for _, in := range Instruments() {
		if seen[in.Name] {
			t.Errorf("duplicate instrument %q", in.Name)
		}
		seen[in.Name] = true
		if !strings.HasPrefix(in.Name, "oracle.") {
			t.Errorf("%q: names start with oracle.", in.Name)
		}
		if in.Kind == Histogram && !strings.HasSuffix(in.Name, ".duration") {
			t.Errorf("%q: histograms here are durations and end in .duration", in.Name)
		}
		if in.Kind == Histogram && in.Unit != "s" {
			t.Errorf("%q: durations are in seconds", in.Name)
		}
		if in.Description == "" || in.Unit == "" {
			t.Errorf("%q: missing unit or description", in.Name)
		}
	}
}

func TestValidateMeasurement(t *testing.T) {
	tests := []struct {
		name    string
		metric  string
		kind    InstrumentKind
		attrs   []Attr
		wantErr string
	}{
		{"ok counter", MetricIntents, Counter, []Attr{A("intent.kind", "free_question")}, ""},
		{"ok model id", MetricLLMTokens, Counter, []Attr{A("llm.model", "claude-sonnet-5-5"), A("llm.token.type", "cache_read")}, ""},
		{"unknown metric", "oracle.nope", Counter, nil, "not in the catalog"},
		{"wrong kind", MetricIntents, Histogram, nil, "is a counter"},
		{"undeclared key", MetricIntents, Counter, []Attr{A("question", "x")}, "not declared"},
		{"free text value", MetricIntents, Counter, []Attr{A("intent.kind", "¿por qué se reintenta?")}, "short identifier"},
		{"uppercase value", MetricErrors, Counter, []Attr{A("component", "Explain")}, "short identifier"},
		{"empty value", MetricErrors, Counter, []Attr{A("component", "")}, "short identifier"},
		{"long value", MetricErrors, Counter, []Attr{A("component", strings.Repeat("a", 65))}, "short identifier"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateMeasurement(tt.metric, tt.kind, tt.attrs)
			if tt.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestErrorTypeAndHelpers(t *testing.T) {
	for err, want := range map[error]string{
		nil:                                   "",
		context.Canceled:                      "canceled",
		fmt.Errorf("x: %w", context.Canceled): "canceled",
		context.DeadlineExceeded:              "deadline_exceeded",
		errors.New("boom"):                    "error",
	} {
		if got := ErrorType(err); got != want {
			t.Errorf("ErrorType(%v) = %q, want %q", err, got, want)
		}
	}
	if got := WithError(nil, A("k", "v")); len(got) != 1 {
		t.Errorf("WithError(nil) = %v", got)
	}
	if got := WithError(errors.New("x")); len(got) != 1 || got[0] != A("error.type", "error") {
		t.Errorf("WithError(err) = %v", got)
	}
	for n, want := range map[int]string{0: "le10", 10: "le10", 11: "le50", 200: "le200", 201: "gt200"} {
		if got := SizeBucket(n); got != want {
			t.Errorf("SizeBucket(%d) = %q, want %q", n, got, want)
		}
	}
	NoopMetrics{}.Record(context.Background(), MetricErrors, 1)
	NoopMetrics{}.Add(context.Background(), MetricErrors, 1)
}
