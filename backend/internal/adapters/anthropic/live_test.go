//go:build live

package anthropic

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/ports"
)

// Run with: ANTHROPIC_API_KEY=... go test -tags live ./internal/adapters/anthropic/
// Never runs in CI. Uses the small model to keep cost negligible.
func liveClient(t *testing.T) *Client {
	t.Helper()
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		t.Skip("ANTHROPIC_API_KEY not set")
	}
	c, err := New(Config{APIKey: key, Model: "claude-haiku-5-5"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLiveStream(t *testing.T) {
	c := liveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var b strings.Builder
	for tok, err := range c.Stream(ctx, ports.LLMRequest{MaxTokens: 50, Messages: []ports.Message{
		{Role: ports.RoleUser, Content: "Respondé solo con la palabra: listo"},
	}}) {
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString(tok)
	}
	if !strings.Contains(strings.ToLower(b.String()), "listo") {
		t.Fatalf("unexpected completion %q", b.String())
	}
}

func TestLiveStructured(t *testing.T) {
	c := liveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	schema := []byte(`{"type":"object","properties":{"origin":{"type":"string","enum":["spec","inference"]}},"required":["origin"],"additionalProperties":false}`)
	out, err := c.Structured(ctx, ports.LLMRequest{MaxTokens: 100, Messages: []ports.Message{
		{Role: ports.RoleUser, Content: `The spec says "we retry 3 times". Is "retries happen 3 times" from the spec or an inference?`},
	}}, schema)
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Origin string }
	if err := json.Unmarshal(out, &got); err != nil || (got.Origin != "spec" && got.Origin != "inference") {
		t.Fatalf("structured = %s, %v", out, err)
	}
}
