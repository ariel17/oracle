package session

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/adapters/replay"
	"github.com/ariel17/oracle/backend/internal/adapters/sysclock"
	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/fakes"
)

const specMD = `# Webhooks

## Entrega

Los webhooks se reintentan cinco veces.

## Seguridad

Cada entrega se firma con HMAC.
`

type recorder struct {
	mu   sync.Mutex
	msgs []struct {
		typ     string
		payload any
	}
}

func (r *recorder) emit(typ string, payload any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, struct {
		typ     string
		payload any
	}{typ, payload})
}

func (r *recorder) of(typ string) []any {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []any
	for _, m := range r.msgs {
		if m.typ == typ {
			out = append(out, m.payload)
		}
	}
	return out
}

func (r *recorder) waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (r *recorder) lastState() State {
	s := r.of(TypeState)
	if len(s) == 0 {
		return State{}
	}
	return s[len(s)-1].(State)
}

var explanation = json.RawMessage(`{"claim":"Lo dice el spec.","reasons":[{"text":"Así figura en la sección","origin":"spec","ref":"none"},{"text":"Se deduce del resto","origin":"deduction","ref":""}],"assumptions":[],"alternatives":[],"examples":[],"change":"","confidence":"high"}`)

func setup(t *testing.T, wpm int) (*Manager, *recorder, *fakes.Metrics) {
	t.Helper()
	src := fakes.NewSpecSource()
	src.Add(ports.SpecRef{Source: domain.SourceFile, Path: "/specs/webhooks.md"}, "Webhooks", specMD)
	src.Add(ports.SpecRef{Source: domain.SourceFile, Path: "/specs/empty.md"}, "Empty", "# Empty\n")
	rec := &recorder{}
	m := fakes.NewMetrics()
	mgr := New(Deps{Source: src, LLM: &replay.LLM{Default: explanation}, Clock: sysclock.Clock{}, Metrics: m, WordsPerMinute: wpm, Window: 50 * time.Millisecond}, rec.emit)
	t.Cleanup(func() {
		mgr.Stop()
		if v := m.Violations(); len(v) > 0 {
			t.Errorf("metric violations: %v", v)
		}
	})
	return mgr, rec, m
}

func TestSessionWalksAndCaptionsWithOrigins(t *testing.T) {
	mgr, rec, m := setup(t, 1_000_000)
	if err := mgr.Start(context.Background(), "/specs/webhooks.md", "", ""); err != nil {
		t.Fatal(err)
	}
	rec.waitFor(t, func() bool { return len(rec.of(TypeEnded)) == 1 })

	outline := rec.of(TypeOutline)[0].(Outline)
	if outline.Title != "Webhooks" || outline.Mode != "explain-only" || len(outline.Items) != 2 || outline.Items[1].SectionPath[1] != "Seguridad" {
		t.Fatalf("outline = %+v", outline)
	}
	origins := map[string]bool{}
	for _, c := range rec.of(TypeCaption) {
		origins[c.(Caption).Origin] = true
	}
	// The fabricated spec ref was downgraded: inference, never a false "spec" reason.
	for _, o := range []string{"spec", "deduction", "inference"} {
		if !origins[o] {
			t.Errorf("no caption with origin %q: %v", o, rec.of(TypeCaption))
		}
	}
	if st := rec.lastState(); st.State != "done" || st.Total != 2 {
		t.Errorf("last state = %+v", st)
	}
	if m.Sum(ports.MetricSessions, ports.A("mode", "explain-only")) != 1 {
		t.Error("session not counted")
	}
}

func TestSessionControls(t *testing.T) {
	mgr, rec, m := setup(t, 30) // 2 s per word: captions stay on screen
	ctx := context.Background()
	if err := mgr.Control(ctx, ActionPause); err == nil {
		t.Fatal("control without a session accepted")
	}
	if err := mgr.Start(ctx, "/specs/webhooks.md", domain.ModeExplainOnly, ""); err != nil {
		t.Fatal(err)
	}
	rec.waitFor(t, func() bool { return rec.lastState().State == "explaining" && len(rec.of(TypeCaption)) > 0 })

	steps := []struct {
		action string
		want   func(State) bool
	}{
		{ActionPause, func(s State) bool { return s.State == "paused" }},
		{ActionResume, func(s State) bool { return s.State == "explaining" && s.Index == 0 }},
		{ActionNext, func(s State) bool { return s.State == "explaining" && s.Index == 1 }},
		{ActionPrevious, func(s State) bool { return s.State == "explaining" && s.Index == 0 }},
		{ActionRepeat, func(s State) bool { return s.State == "explaining" && s.Index == 0 }},
	}
	for _, st := range steps {
		before := len(rec.of(TypeState))
		if err := mgr.Control(ctx, st.action); err != nil {
			t.Fatalf("%s: %v", st.action, err)
		}
		rec.waitFor(t, func() bool { return len(rec.of(TypeState)) > before && st.want(rec.lastState()) })
	}

	// A mode switch restarts at the current paragraph.
	if err := mgr.Control(ctx, ActionNext); err != nil {
		t.Fatal(err)
	}
	rec.waitFor(t, func() bool { return rec.lastState().Index == 1 })
	if err := mgr.SwitchMode(ctx, domain.ModeSkim); err != nil {
		t.Fatal(err)
	}
	rec.waitFor(t, func() bool { return len(rec.of(TypeOutline)) == 2 })
	if o := rec.of(TypeOutline)[1].(Outline); o.Mode != "skim" {
		t.Errorf("outline after switch = %+v", o)
	}
	rec.waitFor(t, func() bool { s := rec.lastState(); return s.State == "explaining" && s.Index == 1 })

	if err := mgr.Control(ctx, ActionEnd); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Control(ctx, ActionNext); err == nil {
		t.Error("control after end accepted")
	}
	if err := mgr.SwitchMode(ctx, domain.ModeSkim); err == nil {
		t.Error("mode switch without a session accepted")
	}
	if m.Sum(ports.MetricManualControls, ports.A("action", "pause")) != 1 {
		t.Error("controls not counted")
	}
}

func TestSessionErrors(t *testing.T) {
	mgr, _, _ := setup(t, 150)
	ctx := context.Background()
	if err := mgr.Start(ctx, "/specs/missing.md", "", ""); err == nil {
		t.Error("missing spec accepted")
	}
	if err := mgr.Start(ctx, "/specs/empty.md", "", ""); err == nil {
		t.Error("empty spec accepted")
	}
	if err := mgr.Start(ctx, "/specs/webhooks.md", "aloud", ""); err == nil {
		t.Error("unknown mode accepted")
	}
	if err := mgr.Start(ctx, "/specs/webhooks.md", "", ""); err != nil {
		t.Fatal(err)
	}
	noLLM := New(Deps{Source: fakes.NewSpecSource(), Clock: sysclock.Clock{}}, func(string, any) {})
	if err := noLLM.Start(ctx, "/specs/webhooks.md", "", ""); err != ErrNoLLM {
		t.Errorf("no LLM: %v", err)
	}
	if err := mgr.Control(ctx, "dance"); err == nil {
		t.Error("unknown action accepted")
	}
	if got := preview(string(make([]rune, 0)) + "  a   b  "); got != "a b" {
		t.Errorf("preview = %q", got)
	}
	long := ""
	for range 100 {
		long += "x"
	}
	if got := []rune(preview(long)); len(got) != 80 {
		t.Errorf("preview length = %d", len(got))
	}
}
