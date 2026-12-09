package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/ports"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// recorder captures requests and answers with a scripted handler.
type recorder struct {
	mu     sync.Mutex
	bodies []requestBody
	heads  []http.Header
}

func (r *recorder) server(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var b requestBody
		_ = json.NewDecoder(req.Body).Decode(&b)
		r.mu.Lock()
		r.bodies = append(r.bodies, b)
		r.heads = append(r.heads, req.Header.Clone())
		r.mu.Unlock()
		h(w, req)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func client(t *testing.T, url string) *Client {
	t.Helper()
	c, err := New(Config{APIKey: "test-key", BaseURL: url, RetryBase: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

var req = ports.LLMRequest{Messages: []ports.Message{
	{Role: ports.RoleSystem, Content: "You explain specs."},
	{Role: ports.RoleSystem, Content: "<spec>the whole spec</spec>"},
	{Role: ports.RoleUser, Content: "¿Por qué?"},
}}

func collect(t *testing.T, seq func(func(string, error) bool)) (string, error) {
	t.Helper()
	var b strings.Builder
	var gotErr error
	for tok, err := range seq {
		if err != nil {
			gotErr = err
			break
		}
		b.WriteString(tok)
	}
	return b.String(), gotErr
}

func TestNewRequiresKey(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("want an error without an API key")
	}
}

func TestStream(t *testing.T) {
	rec := &recorder{}
	srv := rec.server(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write(fixture(t, "stream.sse"))
	})
	text, err := collect(t, client(t, srv.URL).Stream(context.Background(), req))
	if err != nil || text != "El spec lo justifica en la sección 3." {
		t.Fatalf("stream = %q, %v", text, err)
	}

	b, h := rec.bodies[0], rec.heads[0]
	if h.Get("x-api-key") != "test-key" || h.Get("anthropic-version") != APIVersion {
		t.Errorf("headers = %v", h)
	}
	if !b.Stream || b.Model != DefaultModel || b.MaxTokens != DefaultMaxTokens {
		t.Errorf("body = %+v", b)
	}
	if len(b.System) != 2 || b.System[0].CacheControl != nil || b.System[1].CacheControl == nil || b.System[1].CacheControl.Type != "ephemeral" {
		t.Errorf("system blocks = %+v; want the last one cached", b.System)
	}
	if len(b.Messages) != 1 || b.Messages[0].Role != "user" {
		t.Errorf("messages = %+v", b.Messages)
	}
}

func TestStreamErrorEvent(t *testing.T) {
	srv := (&recorder{}).server(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"delta\":{\"type\":\"text_delta\",\"text\":\"Hola\"}}\n\n")
		fmt.Fprint(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n")
	})
	text, err := collect(t, client(t, srv.URL).Stream(context.Background(), req))
	var apiErr *APIError
	if text != "Hola" || !errors.As(err, &apiErr) || apiErr.Type != "overloaded_error" {
		t.Fatalf("got %q, %v; want the text before the error, then an overloaded_error", text, err)
	}
}

func TestStreamCutWithoutStop(t *testing.T) {
	srv := (&recorder{}).server(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"delta\":{\"type\":\"text_delta\",\"text\":\"Hola\"}}\n\n")
	})
	if _, err := collect(t, client(t, srv.URL).Stream(context.Background(), req)); err == nil || !strings.Contains(err.Error(), "without message_stop") {
		t.Fatalf("err = %v", err)
	}
}

// TestStreamCancellation cancels mid-stream and checks that tokens stop and
// the server sees the connection close promptly.
func TestStreamCancellation(t *testing.T) {
	closed := make(chan struct{})
	srv := (&recorder{}).server(t, func(w http.ResponseWriter, r *http.Request) {
		fl := w.(http.Flusher)
		for i := 0; ; i++ {
			_, err := fmt.Fprintf(w, "event: content_block_delta\ndata: {\"delta\":{\"type\":\"text_delta\",\"text\":\"t%d \"}}\n\n", i)
			if err != nil {
				close(closed)
				return
			}
			fl.Flush()
			select {
			case <-r.Context().Done():
				close(closed)
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var n int
	var gotErr error
	for _, err := range client(t, srv.URL).Stream(ctx, req) {
		if err != nil {
			gotErr = err
			break
		}
		if n++; n == 3 {
			cancel()
		}
	}
	if !errors.Is(gotErr, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", gotErr)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("server never saw the connection close after cancel")
	}
}

func TestStreamCallerBreakClosesConnection(t *testing.T) {
	closed := make(chan struct{})
	srv := (&recorder{}).server(t, func(w http.ResponseWriter, r *http.Request) {
		fl := w.(http.Flusher)
		for {
			fmt.Fprint(w, "event: content_block_delta\ndata: {\"delta\":{\"type\":\"text_delta\",\"text\":\"x\"}}\n\n")
			fl.Flush()
			select {
			case <-r.Context().Done():
				close(closed)
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	})
	for range client(t, srv.URL).Stream(context.Background(), req) {
		break
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("breaking out of the stream did not close the connection")
	}
}

func TestStructured(t *testing.T) {
	rec := &recorder{}
	srv := rec.server(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(fixture(t, "structured.json"))
	})
	schema := []byte(`{"type":"object","properties":{"claim":{"type":"string"}},"required":["claim"]}`)
	out, err := client(t, srv.URL).Structured(context.Background(), req, schema)
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Claim string }
	if err := json.Unmarshal(out, &got); err != nil || got.Claim != "Events are delivered at-least-once" {
		t.Fatalf("structured = %s, %v", out, err)
	}
	b := rec.bodies[0]
	if b.Stream || b.OutputConfig == nil || b.OutputConfig.Format.Type != "json_schema" || string(b.OutputConfig.Format.Schema) != string(schema) {
		t.Fatalf("body = %+v", b)
	}
}

func TestStructuredFailures(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{name: "truncated", body: `{"stop_reason":"max_tokens","content":[{"type":"text","text":"{\"cl"}]}`, wantErr: "truncated"},
		{name: "invalid json", body: `{"stop_reason":"end_turn","content":[{"type":"text","text":"not json"}]}`, wantErr: "not valid JSON"},
		{name: "no text", body: `{"stop_reason":"refusal","content":[]}`, wantErr: "no text block"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := (&recorder{}).server(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, tt.body) })
			_, err := client(t, srv.URL).Structured(context.Background(), req, []byte(`{}`))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
	c := client(t, "http://unused")
	if _, err := c.Structured(context.Background(), req, nil); err == nil {
		t.Error("nil schema should fail")
	}
	if _, err := c.Structured(context.Background(), req, []byte("{nope")); err == nil {
		t.Error("invalid schema should fail")
	}
}

func TestRetries(t *testing.T) {
	tests := []struct {
		name      string
		statuses  []int
		wantCalls int32
		wantErr   string
	}{
		{name: "overloaded then ok", statuses: []int{529, 200}, wantCalls: 2},
		{name: "rate limited twice then ok", statuses: []int{429, 500, 200}, wantCalls: 3},
		{name: "gives up after max retries", statuses: []int{529, 529, 529, 529}, wantCalls: 3, wantErr: "overloaded_error"},
		{name: "no retry on bad request", statuses: []int{400, 200}, wantCalls: 1, wantErr: "invalid_request_error"},
		{name: "no retry on auth error", statuses: []int{401, 200}, wantCalls: 1, wantErr: "authentication_error"},
	}
	errType := map[int]string{400: "invalid_request_error", 401: "authentication_error", 429: "rate_limit_error", 500: "api_error", 529: "overloaded_error"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := (&recorder{}).server(t, func(w http.ResponseWriter, r *http.Request) {
				st := tt.statuses[calls.Add(1)-1]
				if st != 200 {
					w.WriteHeader(st)
					fmt.Fprintf(w, `{"type":"error","error":{"type":%q,"message":"m"}}`, errType[st])
					return
				}
				_, _ = w.Write(fixture(t, "structured.json"))
			})
			_, err := client(t, srv.URL).Structured(context.Background(), req, []byte(`{}`))
			if calls.Load() != tt.wantCalls {
				t.Errorf("calls = %d, want %d", calls.Load(), tt.wantCalls)
			}
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestRetryAfterHeaderAndCancelDuringBackoff(t *testing.T) {
	srv := (&recorder{}).server(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("retry-after", "30")
		w.WriteHeader(429)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := client(t, srv.URL).Structured(ctx, req, []byte(`{}`))
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatalf("err = %v after %v; want a prompt deadline error while waiting the 30 s retry-after", err, time.Since(start))
	}
}

func TestBuildBodyValidation(t *testing.T) {
	c := client(t, "http://unused")
	if _, err := c.buildBody(ports.LLMRequest{Messages: []ports.Message{{Role: ports.RoleSystem, Content: "only system"}}}, false, nil); err == nil {
		t.Error("a request without user messages should fail")
	}
	if _, err := c.buildBody(ports.LLMRequest{Messages: []ports.Message{{Role: "tool", Content: "x"}}}, false, nil); err == nil {
		t.Error("an unknown role should fail")
	}
	b, err := c.buildBody(ports.LLMRequest{Model: "claude-haiku-5-5", MaxTokens: 50, Messages: []ports.Message{{Role: ports.RoleUser, Content: "hi"}}}, false, nil)
	if err != nil || b.Model != "claude-haiku-5-5" || b.MaxTokens != 50 || b.System != nil {
		t.Errorf("body = %+v, %v", b, err)
	}
}

func TestEmbedUnsupported(t *testing.T) {
	if _, err := client(t, "http://unused").Embed(context.Background(), []string{"x"}); !errors.Is(err, ErrEmbeddingsUnsupported) {
		t.Fatalf("err = %v", err)
	}
}

func TestReadSSE(t *testing.T) {
	in := "event: a\ndata: line1\ndata: line2\n\n: comment\n\ndata: no name\n\nevent: b\nretry: 10\ndata:x\n\n"
	var got []string
	for ev, err := range readSSE(io.NopCloser(strings.NewReader(in))) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, ev.name+"="+string(ev.data))
	}
	want := []string{"a=line1\nline2", "message=no name", "b=x"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("events = %q, want %q", got, want)
	}
}
