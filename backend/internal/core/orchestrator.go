package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
)

// State is a session state from inception §8.
type State string

const (
	StateIdle       State = "idle"
	StateReading    State = "reading"
	StateExplaining State = "explaining"
	StateWindow     State = "window"
	StateListening  State = "listening"
	StateAnswering  State = "answering"
	StatePaused     State = "paused"
	StateDone       State = "done"
)

// IntentKind is what the user asked for (inception §4.4). Intent detection
// itself lives elsewhere (#25); the orchestrator receives the result.
type IntentKind string

const (
	IntentWhy          IntentKind = "why"
	IntentExample      IntentKind = "example"
	IntentSimplify     IntentKind = "simplify"
	IntentAlternatives IntentKind = "alternatives"
	IntentQuestion     IntentKind = "free_question"
	IntentContinue     IntentKind = "continue"
	IntentRepeat       IntentKind = "repeat"
	IntentNavigate     IntentKind = "navigate"
	IntentNote         IntentKind = "note"
	IntentPause        IntentKind = "pause"
	IntentNoise        IntentKind = "noise"
)

// Navigation targets for IntentNavigate. Any other target is a section name.
const (
	TargetPrevious = "previous"
	TargetNext     = "next"
)

// Intent is a classified user utterance, or the same command from the UI.
type Intent struct {
	Kind   IntentKind
	Text   string // the question or the note, when there is one
	Target string // IntentNavigate: TargetPrevious, TargetNext, or a section name
}

// RequestKind is what the explainer is asked to produce.
type RequestKind string

const (
	RequestExplain      RequestKind = "explain"
	RequestWhy          RequestKind = "why"
	RequestExample      RequestKind = "example"
	RequestSimplify     RequestKind = "simplify"
	RequestAlternatives RequestKind = "alternatives"
	RequestQuestion     RequestKind = "question"
)

// ExplainRequest asks for spoken text about a segment.
type ExplainRequest struct {
	Kind       RequestKind
	Segment    domain.Segment
	Mode       domain.ReadingMode
	Level      int           // depth level, 0 for the walkthrough explanation
	Anchor     domain.Cursor // sentence the question is about (zero for RequestExplain)
	AnchorText string        // that sentence's text, as it was spoken
	Question   string
}

// Spoken is one sentence to say and where what it states comes from. Read
// spec text is OriginSpec; every explanation sentence carries the origin of
// the reason it states (faithfulness, inception §9.5), shown in captions.
type Spoken struct {
	Text   string
	Origin domain.Origin
}

// Texts returns the text of each sentence.
func Texts(s []Spoken) []string {
	out := make([]string, len(s))
	for i, x := range s {
		out[i] = x.Text
	}
	return out
}

// FromSpec marks spec sentences, which are said as written.
func FromSpec(texts []string) []Spoken {
	out := make([]Spoken, len(texts))
	for i, t := range texts {
		out[i] = Spoken{Text: t, Origin: domain.OriginSpec}
	}
	return out
}

// Explainer produces the sentences to speak for a request. The explanation
// engine (#17) implements it.
type Explainer interface {
	Explain(ctx context.Context, req ExplainRequest) ([]Spoken, error)
}

// Speaker speaks sentences and returns when they have all been played or ctx
// is cancelled. The app reports the playback position separately, with
// VoiceDetected, when the user interrupts.
type Speaker interface {
	Speak(ctx context.Context, sentences []Spoken) error
}

// Snapshot is the orchestrator's state as seen from outside.
type Snapshot struct {
	State  State
	Cursor domain.Cursor
	Depth  int
}

// Observer receives every transition. It is called from the orchestrator's
// loop, so it must not block.
type Observer func(Snapshot, domain.Event)

// Config configures a walkthrough.
type Config struct {
	SessionID string
	Segments  []domain.Segment // in reading order
	Mode      domain.ReadingMode
	Window    time.Duration // pause between paragraphs; default 1.5s
	MaxDepth  int           // deepest "why" level; default 2 (MVP)
	StartAt   string        // segment id to start from (a mode switch restarts here); "" = the first
}

// Deps are the orchestrator's collaborators.
type Deps struct {
	Speaker   Speaker
	Explainer Explainer
	Clock     ports.Clock
	Observer  Observer
	Metrics   ports.Metrics // nil: no metrics
}

// Orchestrator drives one walkthrough session. All state lives in the
// goroutine running Run; the other methods only post inputs to it.
type Orchestrator struct {
	cfg    Config
	deps   Deps
	inputs chan input
	segs   []domain.Segment

	// Loop-owned state.
	state      State
	cursor     domain.Cursor
	segIndex   int
	stack      []domain.Cursor
	resume     resumePoint
	job        *job
	jobSeq     int
	loopCtx    context.Context
	jobs       sync.WaitGroup
	lastSpeak  []Spoken // sentences of the item being spoken
	lastFrom   int      // index in lastSpeak where the current playback started
	anchorText string   // text of the sentence the cursor points at
}

// resumePoint is where the walkthrough continues after an interruption.
type resumePoint struct {
	state     State // StateReading, StateExplaining, or StateWindow
	segIndex  int
	sentence  int
	sentences []Spoken // what was being spoken, to resume mid-item
}

type job struct {
	id     int
	cancel context.CancelFunc
	done   chan struct{} // closed when the job's goroutine has returned
}

type input interface{ isInput() }

type voiceInput struct{ pos domain.Cursor }
type intentInput struct{ intent Intent }
type jobDone struct{ err error }

// explained carries the explainer's output back to the loop.
type explained struct {
	sentences []Spoken
	from      int
	answer    bool
	err       error
	kind      RequestKind
	started   time.Time
}

// tagged wraps a job result with the id of the job that produced it.
type tagged struct {
	id int
	in input
}

func (voiceInput) isInput()  {}
func (intentInput) isInput() {}
func (jobDone) isInput()     {}
func (explained) isInput()   {}
func (tagged) isInput()      {}

// ErrNotRunning is returned when an input is sent after Run has returned.
var ErrNotRunning = errors.New("orchestrator is not running")

// NewOrchestrator returns an orchestrator for one session. In changes-only
// mode, unchanged segments are skipped.
func NewOrchestrator(cfg Config, deps Deps) *Orchestrator {
	if cfg.Window <= 0 {
		cfg.Window = 1500 * time.Millisecond
	}
	if cfg.MaxDepth <= 0 || cfg.MaxDepth > domain.MaxDepth {
		cfg.MaxDepth = 2
	}
	if cfg.Mode == "" {
		cfg.Mode = domain.ModeExplainOnly
	}
	segs := cfg.Segments
	if cfg.Mode == domain.ModeChangesOnly {
		segs = nil
		for _, s := range cfg.Segments {
			if s.Change != domain.ChangeUnchanged && s.Change != "" {
				segs = append(segs, s)
			}
		}
	}
	if deps.Metrics == nil {
		deps.Metrics = ports.NoopMetrics{}
	}
	return &Orchestrator{cfg: cfg, deps: deps, segs: segs, inputs: make(chan input), state: StateIdle}
}

// VoiceDetected reports that the user started talking. pos is the playback
// position when the audio was cut: segment, sentence index within what was
// being spoken, and word.
func (o *Orchestrator) VoiceDetected(ctx context.Context, pos domain.Cursor) error {
	return o.send(ctx, voiceInput{pos: pos})
}

// HandleIntent delivers a classified utterance or a UI command.
func (o *Orchestrator) HandleIntent(ctx context.Context, in Intent) error {
	return o.send(ctx, intentInput{intent: in})
}

func (o *Orchestrator) send(ctx context.Context, in input) error {
	select {
	case o.inputs <- in:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run walks the document until the last segment is done or ctx is
// cancelled. It owns every goroutine it starts and waits for them before
// returning, so nothing keeps speaking or generating afterwards.
func (o *Orchestrator) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		o.jobs.Wait()
	}()
	o.loopCtx = ctx

	if len(o.segs) == 0 {
		o.transition(StateDone, "no segments to walk")
		return nil
	}
	start := 0
	for i, s := range o.segs {
		if s.ID == o.cfg.StartAt {
			start = i
		}
	}
	o.enterItem(start)

	for {
		if o.state == StateDone {
			o.stopJob()
			return nil
		}
		select {
		case <-ctx.Done():
			o.stopJob()
			if errors.Is(ctx.Err(), context.Canceled) {
				return nil
			}
			return ctx.Err()
		case in := <-o.inputs:
			o.handle(in)
		}
	}
}

// ---------------------------------------------------------------- loop

func (o *Orchestrator) handle(in input) {
	switch in := in.(type) {
	case tagged:
		if o.job == nil || in.id != o.job.id {
			return // stale: the job was cancelled by a transition
		}
		o.job = nil
		switch r := in.in.(type) {
		case jobDone:
			o.onJobDone(r.err)
		case explained:
			o.deps.Metrics.Record(o.loopCtx, ports.MetricExplainWait,
				o.deps.Clock.Now().Sub(r.started).Seconds(),
				ports.WithError(r.err, ports.A("request.kind", string(r.kind)))...)
			if r.err != nil {
				o.onJobDone(r.err)
				return
			}
			if !r.answer {
				o.lastSpeak = r.sentences
			}
			o.speakJob(r.sentences, r.from, !r.answer)
		}
	case voiceInput:
		o.onVoice(in.pos)
	case intentInput:
		o.onIntent(in.intent)
	}
}

func (o *Orchestrator) onJobDone(err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		o.deps.Metrics.Add(o.loopCtx, ports.MetricErrors, 1, ports.WithError(err, ports.A("component", "orchestrator"))...)
		o.emit(domain.EventTransition, "job failed: "+err.Error())
		o.enterWindow()
		return
	}
	switch o.state {
	case StateReading:
		o.startExplaining(0)
	case StateExplaining:
		o.enterWindow()
	case StateWindow:
		o.advance()
	case StateAnswering:
		// The answer ends with "¿sigo?": wait for the user.
	}
}

func (o *Orchestrator) onVoice(pos domain.Cursor) {
	switch o.state {
	case StateReading, StateExplaining:
		// Positions from the app are relative to what this playback started
		// with; make them absolute within the item.
		cut := pos.Sentence + o.lastFrom
		o.resume = resumePoint{state: o.state, segIndex: o.segIndex, sentence: cut, sentences: o.lastSpeak}
		at := cutAnchor(domain.Cursor{Sentence: cut, Word: pos.Word})
		o.cursor = domain.Cursor{SegmentID: o.segs[o.segIndex].ID, Sentence: at}
		o.anchorText = sentenceAt(o.lastSpeak, at)
	case StateWindow:
		seg := o.segs[o.segIndex]
		last := max(len(o.lastSpeak)-1, 0)
		o.resume = resumePoint{state: StateWindow, segIndex: o.segIndex}
		o.cursor = domain.Cursor{SegmentID: seg.ID, Sentence: last}
		o.anchorText = sentenceAt(o.lastSpeak, last)
	case StateAnswering, StatePaused:
		// Keep the walkthrough resume point; the anchor stays the same.
	default:
		return
	}
	o.stopJob()
	o.deps.Metrics.Add(o.loopCtx, ports.MetricInterruptions, 1, ports.A("state", string(o.state)))
	o.emit(domain.EventInterruption, string(o.state))
	o.transition(StateListening, "voice detected")
}

func (o *Orchestrator) onIntent(in Intent) {
	o.emit(domain.EventIntent, string(in.Kind))
	o.deps.Metrics.Add(o.loopCtx, ports.MetricIntents, 1, ports.A("intent.kind", string(in.Kind)))
	if in.Kind == IntentNoise && o.state == StateListening {
		o.deps.Metrics.Add(o.loopCtx, ports.MetricFalseBargeIn, 1) // NFR-05
	}

	// UI commands can arrive in any state; voice intents arrive in Listening.
	switch in.Kind {
	case IntentPause:
		if o.state != StateListening && o.state != StatePaused {
			o.onVoice(o.cursor) // capture a resume point as if interrupted
		}
		o.stopJob()
		o.transition(StatePaused, "pause")
		return
	case IntentNavigate:
		o.navigate(in.Target)
		return
	case IntentContinue, IntentRepeat:
		// Manual controls (#28): resume from pause, or repeat the current
		// item from any walkthrough state, without having to speak first.
		switch o.state {
		case StatePaused:
			o.transition(StateListening, "manual "+string(in.Kind))
		case StateReading, StateExplaining, StateWindow:
			if in.Kind == IntentRepeat {
				o.onVoice(o.cursor)
			}
		}
	}

	if o.state != StateListening {
		return
	}
	switch in.Kind {
	case IntentNoise:
		o.resumeWalkthrough(false)
	case IntentContinue:
		o.stack = nil
		o.resumeWalkthrough(false)
	case IntentRepeat:
		o.stack = nil
		o.resumeWalkthrough(true)
	case IntentNote:
		o.emit(domain.EventNote, "")
		o.resumeWalkthrough(false)
	case IntentWhy:
		o.answer(RequestWhy, in, true)
	case IntentExample:
		o.answer(RequestExample, in, false)
	case IntentSimplify:
		o.answer(RequestSimplify, in, false)
	case IntentAlternatives:
		o.answer(RequestAlternatives, in, false)
	case IntentQuestion:
		o.answer(RequestQuestion, in, false)
	}
}

// ---------------------------------------------------------------- walkthrough

func (o *Orchestrator) enterItem(i int) {
	o.segIndex = i
	o.cursor = domain.Cursor{SegmentID: o.segs[i].ID}
	if o.cfg.Mode == domain.ModeReadAndExplain && speakable(o.segs[i].Type) {
		o.startReading(0, nil)
		return
	}
	o.startExplaining(0)
}

func (o *Orchestrator) startReading(fromSentence int, sentences []Spoken) {
	if sentences == nil {
		sentences = FromSpec(sentencesOf(o.segs[o.segIndex]))
	}
	o.transition(StateReading, "read segment")
	o.speak(sentences, fromSentence, nil)
}

func (o *Orchestrator) startExplaining(fromSentence int) {
	seg := o.segs[o.segIndex]
	o.transition(StateExplaining, "explain segment")
	req := ExplainRequest{Kind: RequestExplain, Segment: seg, Mode: o.cfg.Mode}
	o.speak(nil, fromSentence, &req)
}

func (o *Orchestrator) resumeExplaining(sentences []Spoken, fromSentence int) {
	o.transition(StateExplaining, "resume explanation")
	o.speak(sentences, fromSentence, nil)
}

func (o *Orchestrator) enterWindow() {
	// Register the timer before announcing the state, so an observer that
	// advances a fake clock on seeing StateWindow can't miss it.
	after := o.deps.Clock.After(o.cfg.Window)
	o.transition(StateWindow, "paragraph done")
	o.startJob(func(ctx context.Context) input {
		select {
		case <-after:
			return jobDone{}
		case <-ctx.Done():
			return jobDone{err: ctx.Err()}
		}
	})
}

func (o *Orchestrator) advance() {
	if o.segIndex+1 >= len(o.segs) {
		o.transition(StateDone, "end of document")
		return
	}
	o.enterItem(o.segIndex + 1)
}

func (o *Orchestrator) resumeWalkthrough(fromStart bool) {
	r := o.resume
	o.segIndex = r.segIndex
	o.cursor = domain.Cursor{SegmentID: o.segs[r.segIndex].ID}
	sentence := r.sentence
	if fromStart {
		sentence = 0
	}
	switch r.state {
	case StateReading:
		o.startReading(sentence, r.sentences)
	case StateExplaining:
		if fromStart || r.sentences == nil {
			o.startExplaining(0)
		} else {
			o.resumeExplaining(r.sentences, sentence)
		}
	case StateWindow:
		if fromStart {
			o.startExplaining(0)
		} else {
			o.enterWindow()
		}
	default:
		o.enterItem(r.segIndex)
	}
}

func (o *Orchestrator) navigate(target string) {
	o.stopJob()
	o.stack = nil
	var next int
	switch target {
	case TargetPrevious:
		next = max(o.segIndex-1, 0)
	case TargetNext:
		if o.segIndex+1 >= len(o.segs) {
			o.emit(domain.EventNavigation, "next: already at the end")
			o.transition(StateDone, "end of document")
			return
		}
		next = o.segIndex + 1
	default:
		i, ok := o.findSection(target)
		if !ok {
			o.emit(domain.EventNavigation, "section not found")
			o.resumeOrRestart()
			return
		}
		next = i
	}
	o.emit(domain.EventNavigation, target)
	o.enterItem(next)
}

func (o *Orchestrator) resumeOrRestart() {
	if o.resume.state != "" {
		o.resumeWalkthrough(false)
		return
	}
	o.enterItem(o.segIndex)
}

func (o *Orchestrator) findSection(name string) (int, bool) {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return 0, false
	}
	for i, s := range o.segs {
		for _, part := range s.SectionPath {
			if strings.Contains(strings.ToLower(part), want) {
				return i, true
			}
		}
	}
	return 0, false
}

// ---------------------------------------------------------------- answers

func (o *Orchestrator) answer(kind RequestKind, in Intent, deepen bool) {
	a := conceptAnchor(in.Text, anchor{cursor: o.cursor, text: o.anchorText}, o.segs, o.segIndex)
	anchor := a.cursor
	switch {
	case deepen && len(o.stack) > 0 && o.stack[len(o.stack)-1] == anchor:
		if len(o.stack) < o.cfg.MaxDepth {
			o.stack = append(o.stack, anchor)
		}
	case deepen:
		o.stack = []domain.Cursor{anchor}
	case len(o.stack) == 0 || o.stack[len(o.stack)-1] != anchor:
		o.stack = []domain.Cursor{anchor}
	}
	req := ExplainRequest{
		Kind:       kind,
		Segment:    o.segs[o.segIndex],
		Mode:       o.cfg.Mode,
		Level:      len(o.stack),
		Anchor:     anchor,
		AnchorText: a.text,
		Question:   in.Text,
	}
	o.transition(StateAnswering, string(kind))
	o.speak(nil, 0, &req)
}

// ---------------------------------------------------------------- jobs

// speak speaks sentences[from:], or, when req is set, first asks the
// explainer for the sentences. The explainer's output comes back through the
// loop (explained) so the loop knows what is being said before playback
// starts, and an interruption can resume mid-item.
func (o *Orchestrator) speak(sentences []Spoken, from int, req *ExplainRequest) {
	if req == nil {
		o.lastSpeak = sentences
		o.speakJob(sentences, from, true)
		return
	}
	explainer, r := o.deps.Explainer, *req
	started := o.deps.Clock.Now()
	o.startJob(func(ctx context.Context) input {
		out, err := explainer.Explain(ctx, r)
		if err != nil {
			err = fmt.Errorf("explain: %w", err)
		}
		return explained{sentences: out, from: from, answer: r.Kind != RequestExplain, err: err, kind: r.Kind, started: started}
	})
}

// speakJob plays sentences[from:]. item says whether these are the current
// walkthrough item's sentences (not an answer), whose playback offset is
// needed to turn the app's positions into absolute ones.
func (o *Orchestrator) speakJob(sentences []Spoken, from int, item bool) {
	toSay := sentences
	if from > 0 && from < len(toSay) {
		toSay = toSay[from:]
	} else {
		from = 0
	}
	if item {
		o.lastFrom = from
	}
	speaker := o.deps.Speaker
	o.startJob(func(ctx context.Context) input {
		if err := speaker.Speak(ctx, toSay); err != nil {
			return jobDone{err: fmt.Errorf("speak: %w", err)}
		}
		return jobDone{}
	})
}

// startJob cancels the current job and runs fn in a new goroutine. fn's
// result is delivered to the loop tagged with the job id, so results of
// cancelled jobs are recognized as stale and dropped.
func (o *Orchestrator) startJob(fn func(ctx context.Context) input) {
	o.stopJob()
	ctx, cancel := context.WithCancel(o.loopCtx)
	o.jobSeq++
	id := o.jobSeq
	done := make(chan struct{})
	o.job = &job{id: id, cancel: cancel, done: done}
	o.jobs.Add(1)
	go func() {
		defer o.jobs.Done()
		defer close(done)
		result := tagged{id: id, in: fn(ctx)}
		select {
		case o.inputs <- result:
		case <-ctx.Done():
		}
	}()
}

// stopJob cancels the current job and waits until its goroutine has
// returned, so no speech or generation outlives the state that started it.
// Ports must return promptly on cancellation (see package ports).
func (o *Orchestrator) stopJob() {
	if o.job == nil {
		return
	}
	o.job.cancel()
	<-o.job.done
	o.job = nil
}

// ---------------------------------------------------------------- events

func (o *Orchestrator) transition(to State, detail string) {
	from := o.state
	o.state = to
	o.emit(domain.EventTransition, fmt.Sprintf("%s -> %s: %s", from, to, detail))
}

func (o *Orchestrator) emit(kind domain.EventKind, detail string) {
	if o.deps.Observer == nil {
		return
	}
	ev := domain.Event{
		SessionID: o.cfg.SessionID,
		At:        o.deps.Clock.Now(),
		Kind:      kind,
		Detail:    detail,
		Anchor:    o.cursor,
	}
	o.deps.Observer(Snapshot{State: o.state, Cursor: o.cursor, Depth: len(o.stack)}, ev)
}

func sentenceAt(s []Spoken, i int) string {
	if i >= 0 && i < len(s) {
		return s[i].Text
	}
	return ""
}

func sentencesOf(s domain.Segment) []string {
	if len(s.Sentences) > 0 {
		return s.Sentences
	}
	if strings.TrimSpace(s.Text) == "" {
		return nil
	}
	return []string{s.Text}
}

// speakable reports whether a segment can be read verbatim. Tables and code
// are never read; the explainer describes them instead (FR-10).
func speakable(t domain.SegmentType) bool {
	return t != domain.SegmentTable && t != domain.SegmentCode
}
