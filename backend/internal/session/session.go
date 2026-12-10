// Package session runs one walkthrough for the app (#28): it loads a spec,
// builds the explanation engine and the orchestrator from ports, and turns
// what happens into messages for the UI (outline, state, captions). The
// backend binary wires it to the IPC server.
package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ariel17/oracle/backend/internal/core"
	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/spec"
)

// Message types sent to the app.
const (
	TypeOutline = "session_outline"
	TypeState   = "session_state"
	TypeCaption = "caption"
	TypeEnded   = "session_ended"
)

// Emit sends a message to the app. It must not block for long.
type Emit func(typ string, payload any)

// Deps are the session's collaborators.
type Deps struct {
	Source  ports.SpecSource
	LLM     ports.LLM
	Clock   ports.Clock
	Metrics ports.Metrics
	// WordsPerMinute paces captions while there is no TTS (#23); default 150.
	WordsPerMinute int
	// Window is the pause between paragraphs; 0 means the orchestrator's default.
	Window time.Duration
}

// OutlineItem is one paragraph in the outline.
type OutlineItem struct {
	ID          string   `json:"id"`
	SectionPath []string `json:"sectionPath"`
	Type        string   `json:"type"`
	Preview     string   `json:"preview"`
}

// Outline is sent once per started session.
type Outline struct {
	Title string        `json:"title"`
	Mode  string        `json:"mode"`
	Items []OutlineItem `json:"items"`
}

// State is sent on every transition.
type State struct {
	State     string `json:"state"`
	SegmentID string `json:"segmentId"`
	Index     int    `json:"index"`
	Total     int    `json:"total"`
	Depth     int    `json:"depth"`
}

// Caption is one spoken sentence.
type Caption struct {
	Text   string `json:"text"`
	Origin string `json:"origin"`
}

// ErrNoLLM means no model is configured, so nothing can be explained.
var ErrNoLLM = errors.New("session: no LLM configured; set ANTHROPIC_API_KEY")

// Manager owns at most one running walkthrough.
type Manager struct {
	deps Deps
	emit Emit

	mu   sync.Mutex
	run  *running
	path string

	curMu   sync.Mutex
	current string // segment id last entered, for mode switches
}

type running struct {
	orch   *core.Orchestrator
	cancel context.CancelFunc
	done   chan struct{}
}

// New returns a manager.
func New(deps Deps, emit Emit) *Manager {
	if deps.Metrics == nil {
		deps.Metrics = ports.NoopMetrics{}
	}
	if deps.WordsPerMinute <= 0 {
		deps.WordsPerMinute = 150
	}
	return &Manager{deps: deps, emit: emit}
}

// Start loads the spec at path and walks it in mode from startAt ("" = the
// beginning), replacing any running session.
func (m *Manager) Start(ctx context.Context, path string, mode domain.ReadingMode, startAt string) error {
	if mode == "" {
		mode = domain.ModeExplainOnly
	}
	if !mode.Valid() {
		return fmt.Errorf("session: unknown mode %q", mode)
	}
	if m.deps.LLM == nil {
		return ErrNoLLM
	}
	src, err := m.deps.Source.Fetch(ctx, ports.SpecRef{Source: domain.SourceFile, Path: path})
	if err != nil {
		return fmt.Errorf("session: %w", err)
	}
	segs := spec.Parse(src.ContentHash, src.Content)
	if len(segs) == 0 {
		return errors.New("session: the spec has no readable paragraphs")
	}
	doc := domain.Document{ID: src.ContentHash, Title: src.Title, Source: domain.SourceFile, ContentHash: src.ContentHash}

	m.Stop()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.path = path

	outline := Outline{Title: doc.Title, Mode: string(mode)}
	index := map[string]int{}
	for i, s := range segs {
		index[s.ID] = i
		outline.Items = append(outline.Items, OutlineItem{ID: s.ID, SectionPath: s.SectionPath, Type: string(s.Type), Preview: preview(s.Text)})
	}
	m.emit(TypeOutline, outline)

	engine := core.NewExplanationEngine(m.deps.LLM, nil, m.deps.Metrics, core.DocContext{Document: doc, Segments: segs}, "")
	speaker := core.VerbalizingSpeaker{
		Speaker:    &captionSpeaker{emit: m.emit, clock: m.deps.Clock, wpm: m.deps.WordsPerMinute},
		Verbalizer: core.NewVerbalizer(doc.Glossary, m.deps.Metrics),
	}
	orch := core.NewOrchestrator(core.Config{
		SessionID: doc.ID, Segments: segs, Mode: mode, StartAt: startAt, Window: m.deps.Window,
	}, core.Deps{
		Speaker: speaker, Explainer: engine, Clock: m.deps.Clock, Metrics: m.deps.Metrics,
		Observer: func(s core.Snapshot, _ domain.Event) {
			m.emit(TypeState, State{State: string(s.State), SegmentID: s.Cursor.SegmentID, Index: index[s.Cursor.SegmentID], Total: len(segs), Depth: s.Depth})
			if s.Cursor.SegmentID != "" {
				m.setCurrent(s.Cursor.SegmentID)
			}
		},
	})

	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	r := &running{orch: orch, cancel: cancel, done: make(chan struct{})}
	m.run = r
	m.deps.Metrics.Add(ctx, ports.MetricSessions, 1, ports.A("mode", string(mode)))
	go func() {
		defer close(r.done)
		_ = orch.Run(runCtx)
		m.emit(TypeEnded, struct{}{})
	}()
	return nil
}

func (m *Manager) setCurrent(id string) {
	m.curMu.Lock()
	m.current = id
	m.curMu.Unlock()
}

// Actions the UI can send (#28). Every voice command has one.
const (
	ActionPause    = "pause"
	ActionResume   = "resume"
	ActionNext     = "next"
	ActionPrevious = "previous"
	ActionRepeat   = "repeat"
	ActionEnd      = "end"
)

// Control applies a manual control to the running session.
func (m *Manager) Control(ctx context.Context, action string) error {
	m.mu.Lock()
	r := m.run
	m.mu.Unlock()
	if r == nil {
		return errors.New("session: no session running")
	}
	m.deps.Metrics.Add(ctx, ports.MetricManualControls, 1, ports.A("action", controlAttr(action)))
	var in core.Intent
	switch action {
	case ActionPause:
		in = core.Intent{Kind: core.IntentPause}
	case ActionResume:
		in = core.Intent{Kind: core.IntentContinue}
	case ActionNext:
		in = core.Intent{Kind: core.IntentNavigate, Target: core.TargetNext}
	case ActionPrevious:
		in = core.Intent{Kind: core.IntentNavigate, Target: core.TargetPrevious}
	case ActionRepeat:
		in = core.Intent{Kind: core.IntentRepeat}
	case ActionEnd:
		m.Stop()
		return nil
	default:
		return fmt.Errorf("session: unknown action %q", action)
	}
	if err := r.orch.HandleIntent(ctx, in); err != nil {
		return fmt.Errorf("session: %s: %w", action, err)
	}
	return nil
}

// SwitchMode restarts the running session in mode at the current paragraph.
func (m *Manager) SwitchMode(ctx context.Context, mode domain.ReadingMode) error {
	m.mu.Lock()
	path, running := m.path, m.run != nil
	m.mu.Unlock()
	m.curMu.Lock()
	current := m.current
	m.curMu.Unlock()
	if !running {
		return errors.New("session: no session running")
	}
	return m.Start(ctx, path, mode, current)
}

// Stop ends the running session, if any, and waits for it.
func (m *Manager) Stop() {
	m.mu.Lock()
	r := m.run
	m.run = nil
	m.mu.Unlock()
	if r == nil {
		return
	}
	r.cancel()
	<-r.done
}

func controlAttr(action string) string {
	switch action {
	case ActionPause, ActionResume, ActionNext, ActionPrevious, ActionRepeat, ActionEnd:
		return action
	default:
		return "unknown"
	}
}

func preview(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 80 {
		return string(r[:79]) + "…"
	}
	return text
}

// captionSpeaker shows what would be said, at speaking pace, until the TTS
// adapter (#23) speaks it. It honours cancellation like a real speaker.
type captionSpeaker struct {
	emit  Emit
	clock ports.Clock
	wpm   int
}

func (c *captionSpeaker) Speak(ctx context.Context, sentences []core.Spoken) error {
	for _, s := range sentences {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.emit(TypeCaption, Caption{Text: s.Text, Origin: string(s.Origin)})
		words := len(strings.Fields(s.Text))
		d := time.Duration(float64(words) * float64(time.Minute) / float64(c.wpm))
		select {
		case <-c.clock.After(d):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
