package stdioipc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/core"
)

func TestHandle(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want Message
	}{
		{name: "ping", in: `{"type":"ping","id":"1"}`, want: Message{Type: TypePong, ID: "1"}},
		{name: "ping without id", in: `{"type":"ping"}`, want: Message{Type: TypePong}},
		{name: "unknown type", in: `{"type":"dance","id":"7"}`, want: Message{Type: TypeError, ID: "7", Error: `unknown message type "dance"`}},
		{name: "invalid json", in: `not json`, want: Message{Type: TypeError, Error: "invalid json"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Handle([]byte(tt.in)); got != tt.want {
				t.Errorf("Handle(%s) = %+v, want %+v", tt.in, got, tt.want)
			}
		})
	}
}

func decodeAll(t *testing.T, out string) []Message {
	t.Helper()
	var msgs []Message
	dec := json.NewDecoder(strings.NewReader(out))
	for {
		var m Message
		if err := dec.Decode(&m); err == io.EOF {
			return msgs
		} else if err != nil {
			t.Fatalf("decode output %q: %v", out, err)
		}
		msgs = append(msgs, m)
	}
}

func TestServeAnswersUntilEOF(t *testing.T) {
	in := strings.NewReader("{\"type\":\"ping\",\"id\":\"a\"}\n\n{\"type\":\"ping\",\"id\":\"b\"}\n")
	var out bytes.Buffer

	if err := Serve(context.Background(), in, &out, core.NewStatus("test")); err != nil {
		t.Fatalf("Serve: %v", err)
	}

	got := decodeAll(t, out.String())
	want := []Message{
		{Type: TypeReady, Version: "test"},
		{Type: TypePong, ID: "a"},
		{Type: TypePong, ID: "b"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d messages %+v, want %+v", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("message %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestServeReturnsOnCancel(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, pr, io.Discard, core.NewStatus("test")) }()

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve after cancel: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not return after context cancellation")
	}
}
