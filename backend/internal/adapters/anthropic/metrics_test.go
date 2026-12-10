package anthropic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/fakes"
)

func meteredClient(t *testing.T, url string) (*Client, *fakes.Metrics) {
	t.Helper()
	m := fakes.NewMetrics()
	c, err := New(Config{APIKey: "test-key", BaseURL: url, RetryBase: time.Millisecond, Metrics: m})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if v := m.Violations(); len(v) > 0 {
			t.Errorf("metric violations: %v", v)
		}
	})
	return c, m
}

func TestMetricsStructuredTokensAndDuration(t *testing.T) {
	srv := (&recorder{}).server(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(fixture(t, "structured.json"))
	})
	c, m := meteredClient(t, srv.URL)
	if _, err := c.Structured(context.Background(), req, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	model := ports.A("llm.model", DefaultModel)
	if got := m.Sum(ports.MetricLLMTokens, model, ports.A("llm.token.type", "input")); got != 120 {
		t.Errorf("input tokens = %v, want 120", got)
	}
	if got := m.Sum(ports.MetricLLMTokens, model, ports.A("llm.token.type", "output")); got != 40 {
		t.Errorf("output tokens = %v, want 40", got)
	}
	d := m.Points(ports.MetricLLMDuration, model, ports.A("llm.operation", "structured"))
	if len(d) != 1 || d[0].Value < 0 {
		t.Fatalf("duration points = %+v", d)
	}
	for _, a := range d[0].Attrs {
		if a.Key == "error.type" {
			t.Errorf("success recorded with error.type %q", a.Value)
		}
	}
}

func TestMetricsStreamUsage(t *testing.T) {
	srv := (&recorder{}).server(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write(fixture(t, "stream.sse"))
	})
	c, m := meteredClient(t, srv.URL)
	if _, err := collect(t, c.Stream(context.Background(), req)); err != nil {
		t.Fatal(err)
	}
	if got := m.Sum(ports.MetricLLMTokens, ports.A("llm.token.type", "input")); got != 25 {
		t.Errorf("input tokens = %v, want 25", got)
	}
	if got := m.Sum(ports.MetricLLMTokens, ports.A("llm.token.type", "output")); got != 12 {
		t.Errorf("output tokens = %v, want 12 (from message_delta)", got)
	}
	if n := len(m.Points(ports.MetricLLMDuration, ports.A("llm.operation", "stream"))); n != 1 {
		t.Errorf("stream durations = %d, want 1", n)
	}
}

func TestMetricsRetriesAndErrors(t *testing.T) {
	var calls atomic.Int32
	srv := (&recorder{}).server(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 4 {
			w.WriteHeader(529)
			fmt.Fprint(w, `{"type":"error","error":{"type":"overloaded_error","message":"m"}}`)
			return
		}
		_, _ = w.Write(fixture(t, "structured.json"))
	})
	c, m := meteredClient(t, srv.URL)
	if _, err := c.Structured(context.Background(), req, []byte(`{}`)); err == nil {
		t.Fatal("want error after retries")
	}
	if got := m.Sum(ports.MetricLLMRetries, ports.A("error.type", "overloaded")); got != 2 {
		t.Errorf("retries = %v, want 2", got)
	}
	if n := len(m.Points(ports.MetricLLMDuration, ports.A("error.type", "overloaded"))); n != 1 {
		t.Errorf("failed durations = %d, want 1", n)
	}
}

func TestErrorTypeAndModelAttr(t *testing.T) {
	for err, want := range map[error]string{
		nil:                    "none",
		context.Canceled:       "canceled",
		&APIError{Status: 429}: "rate_limited",
		&APIError{Status: 529}: "overloaded",
		&APIError{Status: 200, Type: "overloaded_error"}: "overloaded",
		&APIError{Status: 502}:                           "server",
		&APIError{Status: 200}:                           "stream",
		&APIError{Status: 400}:                           "client",
		errors.New("dial tcp"):                           "transport",
	} {
		if got := errorType(err); got != want {
			t.Errorf("errorType(%v) = %q, want %q", err, got, want)
		}
	}
	if modelAttr("claude-haiku-5-5") != "claude-haiku-5-5" || modelAttr("My Model") != "other" {
		t.Error("modelAttr")
	}
}
