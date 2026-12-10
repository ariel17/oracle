// Package replay is a ports.LLM that answers from recorded responses, for
// end-to-end tests and demos without an API key. It never touches the
// network.
//
// The fixture file is JSON:
//
//	{"rules": [{"match": "asked why", "response": {...}}], "default": {...}}
//
// Structured returns the response of the first rule whose match appears in
// the request's messages, else the default.
package replay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"os"
	"strings"

	"github.com/ariel17/oracle/backend/internal/ports"
)

// Rule answers requests that contain Match.
type Rule struct {
	Match    string          `json:"match"`
	Response json.RawMessage `json:"response"`
}

// LLM replays recorded structured responses.
type LLM struct {
	Rules   []Rule          `json:"rules"`
	Default json.RawMessage `json:"default"`
}

var _ ports.LLM = (*LLM)(nil)

// Load reads a fixture file.
func Load(path string) (*LLM, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("replay: %w", err)
	}
	var l LLM
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, fmt.Errorf("replay: %s: %w", path, err)
	}
	return &l, nil
}

// Structured implements ports.LLM.
func (l *LLM) Structured(ctx context.Context, req ports.LLMRequest, _ []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var all strings.Builder
	for _, m := range req.Messages {
		all.WriteString(m.Content)
		all.WriteByte('\n')
	}
	text := all.String()
	for _, r := range l.Rules {
		if r.Match != "" && strings.Contains(text, r.Match) {
			return r.Response, nil
		}
	}
	if len(l.Default) == 0 {
		return nil, errors.New("replay: no rule matches and no default response")
	}
	return l.Default, nil
}

// Stream implements ports.LLM; Oracle's walkthrough uses Structured only.
func (l *LLM) Stream(ctx context.Context, req ports.LLMRequest) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		out, err := l.Structured(ctx, req, nil)
		if err != nil {
			yield("", err)
			return
		}
		yield(string(out), nil)
	}
}

// Embed implements ports.LLM.
func (l *LLM) Embed(context.Context, []string) ([][]float32, error) {
	return nil, errors.New("replay: embeddings are not supported")
}
