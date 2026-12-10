package replay

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ariel17/oracle/backend/internal/ports"
)

func TestReplay(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.json")
	if err := os.WriteFile(path, []byte(`{"rules":[{"match":"asked why","response":{"a":1}}],"default":{"a":0}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	req := func(s string) ports.LLMRequest {
		return ports.LLMRequest{Messages: []ports.Message{{Role: ports.RoleUser, Content: s}}}
	}
	if out, _ := l.Structured(ctx, req("The listener asked why."), nil); string(out) != `{"a":1}` {
		t.Errorf("rule: %s", out)
	}
	if out, _ := l.Structured(ctx, req("Explain."), nil); string(out) != `{"a":0}` {
		t.Errorf("default: %s", out)
	}
	for s, err := range l.Stream(ctx, req("x")) {
		if err != nil || s != `{"a":0}` {
			t.Errorf("stream: %q %v", s, err)
		}
	}
	if _, err := l.Embed(ctx, nil); err == nil {
		t.Error("embed")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := l.Structured(cancelled, req("x"), nil); err == nil {
		t.Error("cancelled")
	}
	if _, err := (&LLM{}).Structured(ctx, req("x"), nil); err == nil {
		t.Error("no default")
	}
	if _, err := Load(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("missing file")
	}
	_ = os.WriteFile(path, []byte("{"), 0o600)
	if _, err := Load(path); err == nil {
		t.Error("bad json")
	}
	for range l.Stream(cancelled, req("x")) {
	}
}
