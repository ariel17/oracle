package core

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/fakes"
)

// ---------------------------------------------------------------- test doubles

// speaker records what it is asked to say. With block set, Speak returns only
// when its context is cancelled, which lets tests interrupt "mid-sentence".
type speaker struct {
	block bool

	mu     sync.Mutex
	calls  [][]string
	active int
}

func (s *speaker) Speak(ctx context.Context, spoken []Spoken) error {
	sentences := Texts(spoken)
	s.mu.Lock()
	s.calls = append(s.calls, slices.Clone(sentences))
	s.active++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.active--
		s.mu.Unlock()
	}()
	if !s.block {
		return ctx.Err()
	}
	<-ctx.Done()
	return ctx.Err()
}

func (s *speaker) last() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.calls) == 0 {
		return nil
	}
	return s.calls[len(s.calls)-1]
}

func (s *speaker) activeCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

// explainer answers with two sentences naming the request, or fails.
type explainer struct {
	err error

	mu   sync.Mutex
	reqs []ExplainRequest
}

func (e *explainer) Explain(ctx context.Context, req ExplainRequest) ([]Spoken, error) {
	e.mu.Lock()
	e.reqs = append(e.reqs, req)
	e.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e.err != nil {
		return nil, e.err
	}
	head := fmt.Sprintf("%s %s L%d", req.Kind, req.Segment.ID, req.Level)
	return FromSpec([]string{head + ".", head + " second.", head + " third."}), nil
}

func (e *explainer) requests() []ExplainRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.reqs)
}

// harness runs an orchestrator and exposes what it observed.
type harness struct {
	t       *testing.T
	o       *Orchestrator
	sp      *speaker
	ex      *explainer
	clock   *fakes.Clock
	metrics *fakes.Metrics
	snaps   chan Snapshot

	mu     sync.Mutex
	events []domain.Event

	cancel context.CancelFunc
	done   chan error
}

func segments() []domain.Segment {
	return []domain.Segment{
		{ID: "s1", Order: 1, SectionPath: []string{"Intro"}, Sentences: []string{"One a.", "One b.", "One c."}, Change: domain.ChangeUnchanged},
		{ID: "s2", Order: 2, SectionPath: []string{"Design"}, Sentences: []string{"Two a.", "Two b."}, Change: domain.ChangeModified},
		{ID: "s3", Order: 3, SectionPath: []string{"Security", "Tokens"}, Sentences: []string{"Three a."}, Change: domain.ChangeNew},
	}
}

func start(t *testing.T, cfg Config, sp *speaker, ex *explainer) *harness {
	t.Helper()
	if cfg.Segments == nil {
		cfg.Segments = segments()
	}
	h := &harness{
		t: t, sp: sp, ex: ex,
		clock:   fakes.NewClock(time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)),
		snaps:   make(chan Snapshot, 10000),
		done:    make(chan error, 1),
		metrics: fakes.NewMetrics(),
	}
	h.o = NewOrchestrator(cfg, Deps{
		Speaker:   sp,
		Explainer: ex,
		Clock:     h.clock,
		Metrics:   h.metrics,
		Observer: func(s Snapshot, e domain.Event) {
			h.mu.Lock()
			h.events = append(h.events, e)
			h.mu.Unlock()
			if e.Kind == domain.EventTransition {
				h.snaps <- s
			}
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	go func() { h.done <- h.o.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-h.done:
		case <-time.After(2 * time.Second):
			t.Error("Run did not return after cancel")
		}
		if v := h.metrics.Violations(); len(v) > 0 {
			t.Errorf("metric violations: %v", v)
		}
	})
	return h
}

// waitState consumes snapshots until one with the wanted state (and segment,
// if given) arrives.
func (h *harness) waitState(want State, segID string) Snapshot {
	h.t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		select {
		case s := <-h.snaps:
			if s.State == want && (segID == "" || s.Cursor.SegmentID == segID) {
				return s
			}
		case <-timeout:
			h.t.Fatalf("timed out waiting for state %s (segment %q)", want, segID)
		}
	}
}

// calls returns how many times Speak has been called.
func (h *harness) calls() int {
	h.sp.mu.Lock()
	defer h.sp.mu.Unlock()
	return len(h.sp.calls)
}

// waitSpeaking waits until the speaker is busy with a call (blocking speaker).
func (h *harness) waitSpeaking(calls int) {
	h.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.sp.mu.Lock()
		n, a := len(h.sp.calls), h.sp.active
		h.sp.mu.Unlock()
		if n >= calls && a > 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	h.t.Fatalf("speaker never reached call %d", calls)
}

func (h *harness) voice(pos domain.Cursor) {
	h.t.Helper()
	if err := h.o.VoiceDetected(context.Background(), pos); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) intent(in Intent) {
	h.t.Helper()
	if err := h.o.HandleIntent(context.Background(), in); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) transitions() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, e := range h.events {
		if e.Kind == domain.EventTransition {
			out = append(out, e.Detail[:strings.Index(e.Detail, ":")])
		}
	}
	return out
}

// ---------------------------------------------------------------- walkthrough

func TestWalkthroughByMode(t *testing.T) {
	tests := []struct {
		name  string
		mode  domain.ReadingMode
		segs  []string
		reads bool
	}{
		{name: "explain only", mode: domain.ModeExplainOnly, segs: []string{"s1", "s2", "s3"}},
		{name: "skim", mode: domain.ModeSkim, segs: []string{"s1", "s2", "s3"}},
		{name: "read and explain", mode: domain.ModeReadAndExplain, segs: []string{"s1", "s2", "s3"}, reads: true},
		{name: "changes only skips unchanged", mode: domain.ModeChangesOnly, segs: []string{"s2", "s3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := start(t, Config{Mode: tt.mode}, &speaker{}, &explainer{})
			for _, id := range tt.segs {
				if tt.reads {
					h.waitState(StateReading, id)
				}
				h.waitState(StateExplaining, id)
				h.waitState(StateWindow, id)
				h.clock.Advance(1500 * time.Millisecond)
			}
			h.waitState(StateDone, "")
			if err := <-h.done; err != nil {
				t.Fatalf("Run = %v", err)
			}
			h.done <- nil // let cleanup drain

			reqs := h.ex.requests()
			if len(reqs) != len(tt.segs) {
				t.Fatalf("explain requests = %d, want %d", len(reqs), len(tt.segs))
			}
			for i, r := range reqs {
				if r.Kind != RequestExplain || r.Segment.ID != tt.segs[i] || r.Mode != tt.mode || r.Level != 0 {
					t.Errorf("request %d = %+v", i, r)
				}
			}
		})
	}
}

func TestWindowWaitsForItsDuration(t *testing.T) {
	h := start(t, Config{Window: 2 * time.Second}, &speaker{}, &explainer{})
	h.waitState(StateWindow, "s1")
	h.clock.Advance(1999 * time.Millisecond)
	select {
	case s := <-h.snaps:
		t.Fatalf("left the window early: %+v", s)
	case <-time.After(50 * time.Millisecond):
	}
	h.clock.Advance(time.Millisecond)
	h.waitState(StateExplaining, "s2")
}

func TestNoSegmentsIsDoneImmediately(t *testing.T) {
	segs := []domain.Segment{{ID: "s1", Change: domain.ChangeUnchanged, Sentences: []string{"x"}}}
	h := start(t, Config{Mode: domain.ModeChangesOnly, Segments: segs}, &speaker{}, &explainer{})
	h.waitState(StateDone, "")
}

// ---------------------------------------------------------------- interruptions

func TestInterruptionGoesToListeningFromEveryWalkthroughState(t *testing.T) {
	tests := []struct {
		name  string
		mode  domain.ReadingMode
		state State
	}{
		{name: "reading", mode: domain.ModeReadAndExplain, state: StateReading},
		{name: "explaining", mode: domain.ModeExplainOnly, state: StateExplaining},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := start(t, Config{Mode: tt.mode}, &speaker{block: true}, &explainer{})
			h.waitState(tt.state, "s1")
			h.waitSpeaking(1)
			h.voice(domain.Cursor{SegmentID: "s1", Sentence: 1, Word: 5})
			s := h.waitState(StateListening, "s1")
			if s.Cursor.Sentence != 1 {
				t.Fatalf("cursor = %+v, want sentence 1", s.Cursor)
			}
		})
	}

	t.Run("window", func(t *testing.T) {
		h := start(t, Config{}, &speaker{}, &explainer{})
		h.waitState(StateWindow, "s1")
		h.voice(domain.Cursor{})
		s := h.waitState(StateListening, "s1")
		if s.Cursor.Sentence != 2 {
			t.Fatalf("anchor in window = %+v, want the paragraph's last sentence", s.Cursor)
		}
	})
}

func TestNoiseResumesFromTheCutSentence(t *testing.T) {
	tests := []struct {
		name string
		mode domain.ReadingMode
		want []string
	}{
		{name: "while reading", mode: domain.ModeReadAndExplain, want: []string{"One b.", "One c."}},
		{name: "while explaining", mode: domain.ModeExplainOnly, want: []string{"explain s1 L0 second.", "explain s1 L0 third."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := start(t, Config{Mode: tt.mode}, &speaker{block: true}, &explainer{})
			first := StateExplaining
			if tt.mode == domain.ModeReadAndExplain {
				first = StateReading
			}
			h.waitState(first, "s1")
			h.waitSpeaking(1)
			explains := len(h.ex.requests())
			h.voice(domain.Cursor{SegmentID: "s1", Sentence: 1})
			h.waitState(StateListening, "")
			h.intent(Intent{Kind: IntentNoise})
			h.waitState(first, "s1")
			h.waitSpeaking(2)
			if got := h.sp.last(); !slices.Equal(got, tt.want) {
				t.Fatalf("resumed with %q, want %q", got, tt.want)
			}
			if got := len(h.ex.requests()); got != explains {
				t.Fatalf("resume asked the explainer again (%d → %d requests)", explains, got)
			}
		})
	}
}

func TestNoiseInWindowReturnsToWindow(t *testing.T) {
	h := start(t, Config{}, &speaker{}, &explainer{})
	h.waitState(StateWindow, "s1")
	h.voice(domain.Cursor{})
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentNoise})
	h.waitState(StateWindow, "s1")
	h.clock.Advance(1500 * time.Millisecond)
	h.waitState(StateExplaining, "s2")
}

func TestRepeatRestartsTheItem(t *testing.T) {
	h := start(t, Config{}, &speaker{block: true}, &explainer{})
	h.waitState(StateExplaining, "s1")
	h.waitSpeaking(1)
	h.voice(domain.Cursor{SegmentID: "s1", Sentence: 2})
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentRepeat})
	h.waitState(StateExplaining, "s1")
	h.waitSpeaking(2)
	if got := h.sp.last(); len(got) != 3 {
		t.Fatalf("repeat spoke %q, want the whole explanation", got)
	}
}

// ---------------------------------------------------------------- depth stack

func TestDepthStack(t *testing.T) {
	h := start(t, Config{MaxDepth: 2}, &speaker{block: true}, &explainer{})
	h.waitState(StateExplaining, "s1")
	h.waitSpeaking(1)
	anchor := domain.Cursor{SegmentID: "s1", Sentence: 1, Word: 5}
	wantAnchor := domain.Cursor{SegmentID: "s1", Sentence: 1}

	ask := func(kind IntentKind, wantDepth int) {
		t.Helper()
		n := h.calls()
		h.voice(anchor)
		h.waitState(StateListening, "")
		h.intent(Intent{Kind: kind, Text: "q"})
		s := h.waitState(StateAnswering, "")
		h.waitSpeaking(n + 1)
		if s.Depth != wantDepth {
			t.Fatalf("after %s depth = %d, want %d", kind, s.Depth, wantDepth)
		}
	}

	ask(IntentWhy, 1)
	ask(IntentWhy, 2)
	ask(IntentWhy, 2) // capped at MaxDepth
	ask(IntentExample, 2)

	reqs := h.ex.requests()
	last := reqs[len(reqs)-1]
	if last.Kind != RequestExample || last.Anchor != wantAnchor || last.AnchorText != "explain s1 L0 second." || last.Level != 2 || last.Question != "q" {
		t.Fatalf("last request = %+v", last)
	}

	// A question about another sentence replaces the stack.
	h.voice(anchor)
	h.waitState(StateListening, "")
	n := h.calls()
	h.intent(Intent{Kind: IntentContinue})
	h.waitState(StateExplaining, "s1")
	h.waitSpeaking(n + 1)
	h.voice(domain.Cursor{SegmentID: "s1", Sentence: 2, Word: 5})
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentWhy})
	if s := h.waitState(StateAnswering, ""); s.Depth != 1 {
		t.Fatalf("depth after a new anchor = %d, want 1", s.Depth)
	}
}

func TestContinueAfterAnswerClearsStackAndResumes(t *testing.T) {
	h := start(t, Config{}, &speaker{block: true}, &explainer{})
	h.waitState(StateExplaining, "s1")
	h.waitSpeaking(1)
	h.voice(domain.Cursor{SegmentID: "s1", Sentence: 1})
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentWhy})
	h.waitState(StateAnswering, "")
	h.waitSpeaking(2)

	h.voice(domain.Cursor{})
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentContinue})
	s := h.waitState(StateExplaining, "s1")
	if s.Depth != 0 {
		t.Fatalf("depth after continue = %d, want 0", s.Depth)
	}
	h.waitSpeaking(3)
	if got := h.sp.last(); !slices.Equal(got, []string{"explain s1 L0 second.", "explain s1 L0 third."}) {
		t.Fatalf("resumed with %q, want the explanation from the cut sentence", got)
	}
}

func TestAnswerWaitsForTheUserWhenDone(t *testing.T) {
	h := start(t, Config{}, &speaker{block: true}, &explainer{})
	h.waitState(StateExplaining, "s1")
	h.waitSpeaking(1)
	h.voice(domain.Cursor{SegmentID: "s1"})
	h.waitState(StateListening, "")
	h.sp.mu.Lock()
	h.sp.block = false
	h.sp.mu.Unlock()
	h.intent(Intent{Kind: IntentQuestion, Text: "¿qué es un broker?"})
	h.waitState(StateAnswering, "")
	select {
	case s := <-h.snaps:
		t.Fatalf("left Answering without the user: %+v", s)
	case <-time.After(100 * time.Millisecond):
	}
}

// ---------------------------------------------------------------- pause, navigation

func TestPauseAndResume(t *testing.T) {
	h := start(t, Config{}, &speaker{block: true}, &explainer{})
	h.waitState(StateExplaining, "s1")
	h.waitSpeaking(1)
	h.intent(Intent{Kind: IntentPause}) // from the UI, mid-explanation
	h.waitState(StatePaused, "s1")
	if n := h.sp.activeCount(); n != 0 {
		t.Fatalf("%d speech still playing while paused", n)
	}
	h.voice(domain.Cursor{})
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentContinue})
	h.waitState(StateExplaining, "s1")
}

func TestNavigation(t *testing.T) {
	tests := []struct {
		name    string
		target  string
		want    State
		wantSeg string
	}{
		{name: "next", target: TargetNext, want: StateExplaining, wantSeg: "s3"},
		{name: "previous", target: TargetPrevious, want: StateExplaining, wantSeg: "s1"},
		{name: "section by name", target: "tokens", want: StateExplaining, wantSeg: "s3"},
		{name: "unknown section resumes", target: "billing", want: StateExplaining, wantSeg: "s2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := start(t, Config{}, &speaker{}, &explainer{})
			h.waitState(StateWindow, "s1")
			h.clock.Advance(1500 * time.Millisecond)
			h.sp.mu.Lock()
			h.sp.block = true
			h.sp.mu.Unlock()
			h.waitState(StateExplaining, "s2")
			h.waitSpeaking(2)
			h.voice(domain.Cursor{SegmentID: "s2"})
			h.waitState(StateListening, "")
			h.intent(Intent{Kind: IntentNavigate, Target: tt.target})
			h.waitState(tt.want, tt.wantSeg)
		})
	}

	t.Run("next past the end finishes", func(t *testing.T) {
		segs := segments()[:1]
		h := start(t, Config{Segments: segs}, &speaker{block: true}, &explainer{})
		h.waitState(StateExplaining, "s1")
		h.intent(Intent{Kind: IntentNavigate, Target: TargetNext})
		h.waitState(StateDone, "")
	})
}

// ---------------------------------------------------------------- failures and lifecycle

func TestExplainerFailureMovesOn(t *testing.T) {
	h := start(t, Config{}, &speaker{}, &explainer{err: errors.New("provider down")})
	h.waitState(StateWindow, "s1")
	h.clock.Advance(1500 * time.Millisecond)
	h.waitState(StateExplaining, "s2")
}

func TestCancelStopsEverything(t *testing.T) {
	sp := &speaker{block: true}
	h := start(t, Config{}, sp, &explainer{})
	h.waitState(StateExplaining, "s1")
	h.waitSpeaking(1)
	h.cancel()
	select {
	case err := <-h.done:
		if err != nil {
			t.Fatalf("Run after cancel = %v", err)
		}
		h.done <- nil
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return")
	}
	if n := sp.activeCount(); n != 0 {
		t.Fatalf("%d speech still playing after Run returned", n)
	}
	if err := h.o.HandleIntent(cancelledCtx(), Intent{Kind: IntentNoise}); err == nil {
		t.Fatal("sending to a stopped orchestrator should fail")
	}
}

func cancelledCtx() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestEveryTransitionIsAnEvent(t *testing.T) {
	h := start(t, Config{}, &speaker{block: true}, &explainer{})
	h.waitState(StateExplaining, "s1")
	h.waitSpeaking(1)
	h.voice(domain.Cursor{SegmentID: "s1"})
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentWhy})
	h.waitState(StateAnswering, "")
	h.voice(domain.Cursor{})
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentPause})
	h.waitState(StatePaused, "")

	want := []string{
		"idle -> explaining",
		"explaining -> listening",
		"listening -> answering",
		"answering -> listening",
		"listening -> paused",
	}
	if got := h.transitions(); !slices.Equal(got, want) {
		t.Fatalf("transitions = %q\nwant %q", got, want)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.events {
		if e.At.IsZero() {
			t.Fatalf("event without clock time: %+v", e)
		}
	}
}

// TestNoGoroutineLeaks runs 1,000 interruptions and checks that every
// goroutine the orchestrator started is gone once Run returns.
func TestNoGoroutineLeaks(t *testing.T) {
	before := runtime.NumGoroutine()
	func() {
		sp := &speaker{block: true}
		h := start(t, Config{}, sp, &explainer{})
		h.waitState(StateExplaining, "s1")
		for i := range 1000 {
			h.voice(domain.Cursor{SegmentID: "s1", Sentence: i % 3})
			h.waitState(StateListening, "")
			h.intent(Intent{Kind: IntentNoise})
			h.waitState(StateExplaining, "s1")
		}
		h.cancel()
		<-h.done
		h.done <- nil
	}()
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before+1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before+1 {
		buf := make([]byte, 1<<16)
		t.Fatalf("goroutines: %d before, %d after\n%s", before, after, buf[:runtime.Stack(buf, true)])
	}
}

func TestOrchestratorMetrics(t *testing.T) {
	h := start(t, Config{}, &speaker{block: true}, &explainer{})
	h.waitState(StateExplaining, "s1")
	h.waitSpeaking(1)

	// A noise interruption counts as a false barge-in (NFR-05).
	h.voice(domain.Cursor{SegmentID: "s1", Sentence: 1})
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentNoise})
	h.waitState(StateExplaining, "s1")
	h.waitSpeaking(2)

	// A real question does not.
	h.voice(domain.Cursor{SegmentID: "s1"})
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentWhy})
	h.waitState(StateAnswering, "")
	h.waitSpeaking(3)

	m := h.metrics
	if got := m.Sum(ports.MetricInterruptions, ports.A("state", "explaining")); got != 2 {
		t.Errorf("interruptions = %v, want 2", got)
	}
	if got := m.Sum(ports.MetricFalseBargeIn); got != 1 {
		t.Errorf("false barge-ins = %v, want 1", got)
	}
	if got := m.Sum(ports.MetricIntents, ports.A("intent.kind", "why")); got != 1 {
		t.Errorf("why intents = %v, want 1", got)
	}
	if n := len(m.Points(ports.MetricExplainWait, ports.A("request.kind", "why"))); n != 1 {
		t.Errorf("why wait points = %d, want 1", n)
	}
	if n := len(m.Points(ports.MetricExplainWait, ports.A("request.kind", "explain"))); n < 1 {
		t.Errorf("explain wait points = %d, want ≥ 1", n)
	}
}

func TestOrchestratorCountsFailures(t *testing.T) {
	h := start(t, Config{}, &speaker{}, &explainer{err: errors.New("provider down")})
	h.waitState(StateWindow, "s1")
	if got := h.metrics.Sum(ports.MetricErrors, ports.A("component", "orchestrator")); got != 1 {
		t.Errorf("errors = %v, want 1", got)
	}
	if n := len(h.metrics.Points(ports.MetricExplainWait, ports.A("error.type", "error"))); n != 1 {
		t.Errorf("failed wait points = %d, want 1", n)
	}
}

func TestManualControls(t *testing.T) {
	t.Run("continue resumes from pause", func(t *testing.T) {
		h := start(t, Config{}, &speaker{block: true}, &explainer{})
		h.waitState(StateExplaining, "s1")
		h.waitSpeaking(1)
		h.intent(Intent{Kind: IntentPause})
		h.waitState(StatePaused, "")
		h.intent(Intent{Kind: IntentContinue})
		h.waitState(StateExplaining, "s1")
	})
	t.Run("repeat restarts the item without speaking first", func(t *testing.T) {
		h := start(t, Config{}, &speaker{block: true}, &explainer{})
		h.waitState(StateExplaining, "s1")
		h.waitSpeaking(1)
		h.intent(Intent{Kind: IntentRepeat})
		h.waitState(StateExplaining, "s1")
		h.waitSpeaking(2)
		if got := h.sp.last(); got[0] != "explain s1 L0." {
			t.Fatalf("repeat spoke %q", got)
		}
	})
	t.Run("continue while explaining is ignored", func(t *testing.T) {
		h := start(t, Config{}, &speaker{block: true}, &explainer{})
		h.waitState(StateExplaining, "s1")
		h.waitSpeaking(1)
		h.intent(Intent{Kind: IntentContinue})
		h.intent(Intent{Kind: IntentPause}) // still explaining s1 when the pause arrives
		h.waitState(StatePaused, "s1")
	})
	t.Run("starts at the given segment", func(t *testing.T) {
		h := start(t, Config{StartAt: "s2"}, &speaker{}, &explainer{})
		h.waitState(StateExplaining, "s2")
	})
}
