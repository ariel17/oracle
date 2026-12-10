package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
)

// ExplainModel is the default model for explanations (decision 0002).
const ExplainModel = "claude-sonnet-5-5"

// DocContext is what the engine knows about the spec being walked.
type DocContext struct {
	Document   domain.Document // with Summary and Glossary from preprocessing
	Segments   []domain.Segment
	References []domain.Reference
	PRTitle    string
	PRBody     string
	// PRComments maps comment ids to their text; a "pr" reason must cite one
	// of them. Empty until review comments are loaded (#19, phase 2).
	PRComments map[string]string
	// Previous maps a modified segment's id to its text in the base
	// revision, for changes-only mode (FR-14).
	Previous map[string]string
}

// ExplanationEngine implements Explainer (#17): it asks the model for a
// structured explanation, verifies every citation, and turns the result into
// short spoken sentences that say where each reason comes from. The
// faithfulness rules (inception §9.5) are enforced here, in code, not left
// to the model.
type ExplanationEngine struct {
	llm     ports.LLM
	store   ports.Store
	metrics ports.Metrics
	doc     DocContext
	model   string

	specText string
	byID     map[string]domain.Segment

	mu        sync.Mutex
	explained []string // claims already explained this session, oldest first
}

var _ Explainer = (*ExplanationEngine)(nil)

// NewExplanationEngine returns an engine for one document. store caches
// walkthrough explanations; metrics may be nil; model "" means ExplainModel.
func NewExplanationEngine(llm ports.LLM, store ports.Store, metrics ports.Metrics, doc DocContext, model string) *ExplanationEngine {
	if metrics == nil {
		metrics = ports.NoopMetrics{}
	}
	if model == "" {
		model = ExplainModel
	}
	byID := make(map[string]domain.Segment, len(doc.Segments))
	for _, s := range doc.Segments {
		byID[s.ID] = s
	}
	return &ExplanationEngine{
		llm: llm, store: store, metrics: metrics, doc: doc, model: model,
		specText: renderSpecContext(doc), byID: byID,
	}
}

// Explain implements Explainer.
func (e *ExplanationEngine) Explain(ctx context.Context, req ExplainRequest) ([]Spoken, error) {
	out, err := e.explain(ctx, req)
	if err != nil && !errors.Is(err, context.Canceled) {
		e.metrics.Add(ctx, ports.MetricErrors, 1, ports.WithError(err, ports.A("component", "explain"))...)
	}
	return out, err
}

func (e *ExplanationEngine) explain(ctx context.Context, req ExplainRequest) ([]Spoken, error) {
	key := ports.ExplanationKey{SegmentID: req.Segment.ID, Level: req.Level, Mode: req.Mode}
	cacheable := req.Kind == RequestExplain
	if cacheable && e.store != nil {
		cached, err := e.store.GetExplanation(ctx, key)
		if err == nil || errors.Is(err, ports.ErrNotFound) {
			e.metrics.Add(ctx, ports.MetricExplainCache, 1, ports.A("cache.hit", strconv.FormatBool(err == nil)))
		}
		if err == nil {
			e.remember(cached.Claim)
			return splitSpoken(cached.Spoken), nil
		} else if !errors.Is(err, ports.ErrNotFound) {
			return nil, fmt.Errorf("explain: cache: %w", err)
		}
	}

	raw, err := e.llm.Structured(ctx, e.request(req), explanationSchema)
	if err != nil {
		return nil, fmt.Errorf("explain: %w", err)
	}
	var out modelExplanation
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("explain: decode: %w", err)
	}
	exp := e.verify(req, out)
	sentences := e.speak(req, exp, out.Examples)
	if prev, ok := e.changedFrom(req); ok {
		sentences = append(e.speakChange(ctx, prev, req.Segment.Text, out.Change), sentences...)
	}
	exp.Spoken = joinSpoken(sentences)
	if err := exp.Validate(); err != nil {
		return nil, fmt.Errorf("explain: %w", err)
	}

	if cacheable && e.store != nil {
		if err := e.store.SaveExplanation(ctx, key, exp); err != nil {
			return nil, fmt.Errorf("explain: cache: %w", err)
		}
	}
	e.remember(exp.Claim)
	return sentences, nil
}

// changedFrom returns the base text of a modified segment when the walkthrough
// is in changes-only mode, where the change is said before the explanation.
func (e *ExplanationEngine) changedFrom(req ExplainRequest) (string, bool) {
	if req.Kind != RequestExplain || req.Mode != domain.ModeChangesOnly || req.Segment.Change != domain.ChangeModified {
		return "", false
	}
	prev, ok := e.doc.Previous[req.Segment.ID]
	return prev, ok
}

// speakChange says what changed: locally for a small edit, otherwise the
// model's summary.
func (e *ExplanationEngine) speakChange(ctx context.Context, before, after, model string) []Spoken {
	if s, ok := ChangeSummary(before, after); ok {
		e.metrics.Add(ctx, ports.MetricChangeSummaries, 1, ports.A("summary.source", "local"))
		return []Spoken{{Text: s, Origin: domain.OriginSpec}}
	}
	if model = clean(model); model != "" {
		e.metrics.Add(ctx, ports.MetricChangeSummaries, 1, ports.A("summary.source", "model"))
		return withOrigin(domain.OriginDeduction, shortSentences(model))
	}
	e.metrics.Add(ctx, ports.MetricChangeSummaries, 1, ports.A("summary.source", "none"))
	return []Spoken{{Text: "Este párrafo cambió.", Origin: domain.OriginSpec}}
}

func (e *ExplanationEngine) remember(claim string) {
	if claim == "" {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.explained = append(e.explained, claim)
	if len(e.explained) > 30 {
		e.explained = e.explained[len(e.explained)-30:]
	}
}

// ---------------------------------------------------------------- model I/O

type modelReason struct {
	Text   string `json:"text"`
	Origin string `json:"origin"`
	Ref    string `json:"ref"`
}

type modelExplanation struct {
	Claim        string        `json:"claim"`
	Reasons      []modelReason `json:"reasons"`
	Assumptions  []string      `json:"assumptions"`
	Alternatives []string      `json:"alternatives"`
	Examples     []string      `json:"examples"`
	Change       string        `json:"change"`
	Confidence   string        `json:"confidence"`
}

func (e *ExplanationEngine) request(req ExplainRequest) ports.LLMRequest {
	var b strings.Builder
	seg := req.Segment
	fmt.Fprintf(&b, "Task: %s\n", taskFor(req))
	fmt.Fprintf(&b, "Segment: [%s] in section %q\n", seg.ID, strings.Join(seg.SectionPath, " > "))
	if req.AnchorText != "" {
		fmt.Fprintf(&b, "The listener interrupted at this sentence: %q\n", req.AnchorText)
	}
	if req.Question != "" {
		fmt.Fprintf(&b, "The listener said: %q\n", req.Question)
	}
	if prev, ok := e.changedFrom(req); ok {
		fmt.Fprintf(&b, "This segment changed in the PR. Its previous text was: %q\nIn change, say in one short sentence what changed; leave it empty if nothing meaningful did.\n", prev)
	}
	if n := e.neighbors(seg.ID); n != "" {
		fmt.Fprintf(&b, "Related segments (from the reference graph): %s\n", n)
	}
	e.mu.Lock()
	if len(e.explained) > 0 {
		fmt.Fprintf(&b, "Already explained this session, don't repeat: %s\n", strings.Join(e.explained, " | "))
	}
	e.mu.Unlock()
	return ports.LLMRequest{
		Model:     e.model,
		MaxTokens: 1500,
		Messages: []ports.Message{
			{Role: ports.RoleSystem, Content: explainSystem},
			{Role: ports.RoleSystem, Content: e.specText},
			{Role: ports.RoleUser, Content: b.String()},
		},
	}
}

func taskFor(req ExplainRequest) string {
	switch req.Kind {
	case RequestWhy:
		switch {
		case req.Level <= 1:
			return "The listener asked why. Give the chain of reasoning behind the anchor sentence and its assumptions."
		case req.Level == 2:
			return "The listener asked why again. Go one level deeper: the alternatives and what each would cost."
		default:
			return "The listener keeps asking why. Explain from first principles of the domain."
		}
	case RequestExample:
		return "Give one or two concrete examples of what the anchor sentence means in practice."
	case RequestSimplify:
		return "The listener didn't understand. Restate the claim and its main reason with no jargon."
	case RequestAlternatives:
		return "List the alternatives to this decision and why they were discarded, if the spec says so."
	case RequestQuestion:
		return "Answer the listener's question about the spec. Put the direct answer in claim."
	default:
		switch req.Segment.Type {
		case domain.SegmentTable:
			return "This segment is a table; it won't be read aloud. In claim, describe its structure (how many rows and columns, what is compared) and its main takeaway. Never read cells one by one."
		case domain.SegmentCode:
			return "This segment is a code block; it won't be read aloud. In claim, say what the code does and why it is in the spec. Never read symbols, identifiers letter by letter, or punctuation."
		}
		if req.Mode == domain.ModeSkim {
			return "Skim: state only what this segment claims, in one sentence."
		}
		return "Explain this segment: what it claims and its main reason."
	}
}

// neighbors lists the segments connected to id in the reference graph.
func (e *ExplanationEngine) neighbors(id string) string {
	var parts []string
	for _, r := range e.doc.References {
		switch {
		case r.SourceID == id:
			parts = append(parts, fmt.Sprintf("this %s [%s]", r.Kind, r.TargetID))
		case r.TargetID == id:
			parts = append(parts, fmt.Sprintf("[%s] %s this", r.SourceID, r.Kind))
		}
	}
	return strings.Join(parts, "; ")
}

// ---------------------------------------------------------------- verification

// verify turns the model's output into a domain explanation, downgrading
// every citation that doesn't point to something real (inception §9.5).
func (e *ExplanationEngine) verify(req ExplainRequest, out modelExplanation) domain.Explanation {
	exp := domain.Explanation{
		SegmentID:    req.Segment.ID,
		Level:        min(req.Level, domain.MaxDepth),
		Mode:         req.Mode,
		Claim:        clean(out.Claim),
		Assumptions:  cleanAll(out.Assumptions),
		Alternatives: cleanAll(out.Alternatives),
		Confidence:   domain.Confidence(out.Confidence),
	}
	switch exp.Confidence {
	case domain.ConfidenceLow, domain.ConfidenceMedium, domain.ConfidenceHigh:
	default:
		exp.Confidence = domain.ConfidenceLow
	}
	for _, r := range out.Reasons {
		text := clean(r.Text)
		if text == "" {
			continue
		}
		reason := domain.Reason{Text: text, Origin: domain.Origin(r.Origin), Ref: strings.TrimSpace(r.Ref)}
		switch reason.Origin {
		case domain.OriginSpec:
			if _, ok := e.byID[reason.Ref]; !ok {
				reason.Origin, reason.Ref = domain.OriginInference, ""
			}
		case domain.OriginPR:
			if _, ok := e.doc.PRComments[reason.Ref]; !ok {
				reason.Origin, reason.Ref = domain.OriginInference, ""
			}
		case domain.OriginDeduction:
			reason.Ref = ""
		default:
			reason.Origin, reason.Ref = domain.OriginInference, ""
		}
		exp.Reasons = append(exp.Reasons, reason)
	}
	return exp
}

// ---------------------------------------------------------------- speech

// speak composes the sentences to say. The origin of every reason is said
// out loud; when no reason comes from the spec or the PR, the listener hears
// that before any inference.
//
// Each sentence carries an origin for the captions: the claim restates the
// spec, reasons keep their verified origin, the model's examples,
// alternatives and assumptions are inference, and prompts to the listener
// ("¿Sigo?") carry none.
func (e *ExplanationEngine) speak(req ExplainRequest, exp domain.Explanation, examples []string) []Spoken {
	var out []Spoken
	origin := domain.OriginSpec
	add := func(s string) { out = append(out, withOrigin(origin, shortSentences(s))...) }
	as := func(o domain.Origin, s string) {
		prev := origin
		origin = o
		add(s)
		origin = prev
	}

	if req.Mode == domain.ModeSkim && req.Kind == RequestExplain {
		add(exp.Claim)
		return out
	}

	switch req.Kind {
	case RequestExample:
		for _, ex := range cleanAll(examples) {
			as(domain.OriginInference, ex)
		}
		if len(out) == 0 {
			add(exp.Claim)
		}
	case RequestAlternatives:
		for _, a := range exp.Alternatives {
			as(domain.OriginInference, "Una alternativa era "+lowerFirst(a))
		}
		if len(exp.Alternatives) == 0 {
			add("El spec no menciona alternativas.")
		}
		e.speakReasons(as, exp.Reasons)
	default:
		if req.Kind != RequestWhy {
			add(exp.Claim)
		}
		reasons := exp.Reasons
		if req.Kind == RequestExplain && len(reasons) > 2 {
			reasons = reasons[:2] // level 0: the main reasons only
		}
		e.speakReasons(as, reasons)
		if req.Kind == RequestWhy || req.Level >= 1 {
			for _, a := range exp.Assumptions {
				as(domain.OriginInference, "Esto supone que "+lowerFirst(a))
			}
		}
		if req.Kind == RequestWhy && req.Level >= 2 {
			for _, a := range exp.Alternatives {
				as(domain.OriginInference, "Otra opción habría sido "+lowerFirst(a))
			}
		}
	}

	if exp.Confidence == domain.ConfidenceLow && req.Kind != RequestExplain {
		as("", "No estoy seguro de esto. Si querés, lo dejo como nota.")
	}
	if req.Kind != RequestExplain {
		as("", "¿Sigo?")
	}
	return out
}

func (e *ExplanationEngine) speakReasons(as func(domain.Origin, string), reasons []domain.Reason) {
	add := func(s string) { as(domain.OriginSpec, s) }
	grounded := false
	for _, r := range reasons {
		if r.Origin == domain.OriginSpec || r.Origin == domain.OriginPR || r.Origin == domain.OriginDeduction {
			grounded = true
		}
	}
	if len(reasons) > 0 && !grounded {
		add("El spec no lo justifica.")
	}
	for _, r := range reasons {
		switch r.Origin {
		case domain.OriginSpec:
			where := "el spec"
			if s, ok := e.byID[r.Ref]; ok && len(s.SectionPath) > 0 {
				where = "la sección " + s.SectionPath[len(s.SectionPath)-1]
			}
			as(domain.OriginSpec, "Según "+where+", "+lowerFirst(r.Text))
		case domain.OriginPR:
			as(domain.OriginPR, "En el review del PR, "+lowerFirst(r.Text))
		case domain.OriginDeduction:
			as(domain.OriginDeduction, "Se deduce de otras partes del spec que "+lowerFirst(r.Text))
		default:
			as(domain.OriginInference, "Una razón probable es que "+lowerFirst(r.Text))
		}
	}
}

// maxSpokenWords bounds a spoken sentence (#17: under 20 words).
const maxSpokenWords = 20

// shortSentences cleans s for speech (no parentheses, brackets or list
// markers) and splits it so no sentence exceeds maxSpokenWords, breaking at
// a clause boundary when there is one.
func shortSentences(s string) []string {
	s = speechClean(s)
	if s == "" {
		return nil
	}
	words := strings.Fields(s)
	if len(words) <= maxSpokenWords {
		return []string{ensureTerminal(s)}
	}
	// Prefer a break after a comma, semicolon or colon near the middle.
	cut := -1
	for i := len(words) / 2; i >= 4 && cut < 0; i-- {
		if strings.HasSuffix(words[i-1], ",") || strings.HasSuffix(words[i-1], ";") || strings.HasSuffix(words[i-1], ":") {
			cut = i
		}
	}
	if cut < 0 {
		cut = min(maxSpokenWords, len(words)/2+1)
	}
	first := strings.TrimRight(strings.Join(words[:cut], " "), ",;:")
	rest := strings.Join(words[cut:], " ")
	return append([]string{ensureTerminal(first)}, shortSentences(upperFirst(rest))...)
}

func speechClean(s string) string {
	s = strings.TrimLeft(strings.TrimSpace(s), "-•*+ ") // a list marker
	r := strings.NewReplacer("(", ", ", ")", ", ", "[", "", "]", "", "*", "", "`", "", " - ", ", ", "•", "")
	s = r.Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, " ,", ",")
	for strings.Contains(s, ",,") {
		s = strings.ReplaceAll(s, ",,", ",")
	}
	return strings.Trim(strings.TrimSpace(s), ", ")
}

func ensureTerminal(s string) string {
	s = strings.TrimRight(s, " ,;:")
	if s == "" {
		return s
	}
	if r, _ := utf8.DecodeLastRuneInString(s); r != '.' && r != '?' && r != '!' {
		s += "."
	}
	return s
}

func lowerFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	// Keep acronyms and identifiers: "HMAC", "Kafka" stays if the next letter is upper too.
	if next, _ := utf8.DecodeRuneInString(s[n:]); unicode.IsUpper(next) {
		return s
	}
	return string(unicode.ToLower(r)) + s[n:]
}

func upperFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

func clean(s string) string { return strings.TrimSpace(s) }

func cleanAll(ss []string) []string {
	var out []string
	for _, s := range ss {
		if s = clean(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// The cache stores spoken sentences one per line as "origin<TAB>text".
func joinSpoken(sp []Spoken) string {
	lines := make([]string, len(sp))
	for i, x := range sp {
		lines[i] = string(x.Origin) + "\t" + x.Text
	}
	return strings.Join(lines, "\n")
}

func splitSpoken(s string) []Spoken {
	if s == "" {
		return nil
	}
	var out []Spoken
	for _, line := range strings.Split(s, "\n") {
		origin, text, ok := strings.Cut(line, "\t")
		if !ok {
			origin, text = string(domain.OriginInference), line
		}
		out = append(out, Spoken{Text: text, Origin: domain.Origin(origin)})
	}
	return out
}

func withOrigin(o domain.Origin, texts []string) []Spoken {
	out := make([]Spoken, len(texts))
	for i, t := range texts {
		out[i] = Spoken{Text: t, Origin: o}
	}
	return out
}

// renderSpecContext is the cached system context: the whole spec with ids,
// its summary and glossary, and the PR it comes from.
func renderSpecContext(doc DocContext) string {
	var b strings.Builder
	if doc.PRTitle != "" {
		fmt.Fprintf(&b, "<pull_request title=%q>\n%s\n</pull_request>\n", doc.PRTitle, doc.PRBody)
	}
	if doc.Document.Summary != "" {
		fmt.Fprintf(&b, "<summary>%s</summary>\n", doc.Document.Summary)
	}
	if len(doc.Document.Glossary) > 0 {
		b.WriteString("<glossary>\n")
		// Sorted so the cached prompt prefix is byte-identical across calls.
		for _, t := range slices.Sorted(maps.Keys(doc.Document.Glossary)) {
			fmt.Fprintf(&b, "%s: %s\n", t, doc.Document.Glossary[t])
		}
		b.WriteString("</glossary>\n")
	}
	b.WriteString(renderSpec(doc.Document.Title, doc.Segments))
	return b.String()
}

const explainSystem = `You help a listener understand a technical spec that a voice assistant is reading to them. Answer in the spec's language when it is Spanish, otherwise in Rioplatense Spanish.

Faithfulness rules, which matter more than sounding good:
- Every reason has an origin: "spec" when the spec states it (ref = the id of the segment that states it), "deduction" when it follows from combining parts of the spec, "pr" when a PR comment states it (ref = the comment id), "inference" when it is your own reasoning.
- Never present an inference as the spec's or the author's intention. If the spec doesn't justify something, use "inference".
- Keep every text short: one idea, under 20 words, no lists, no parentheses.
- Set confidence to "low" when you are guessing.`

var explanationSchema = []byte(`{
  "type": "object",
  "properties": {
    "claim": {"type": "string"},
    "reasons": {"type": "array", "items": {
      "type": "object",
      "properties": {
        "text": {"type": "string"},
        "origin": {"type": "string", "enum": ["spec", "deduction", "pr", "inference"]},
        "ref": {"type": "string"}
      },
      "required": ["text", "origin", "ref"], "additionalProperties": false
    }},
    "assumptions": {"type": "array", "items": {"type": "string"}},
    "alternatives": {"type": "array", "items": {"type": "string"}},
    "examples": {"type": "array", "items": {"type": "string"}},
    "change": {"type": "string"},
    "confidence": {"type": "string", "enum": ["low", "medium", "high"]}
  },
  "required": ["claim", "reasons", "assumptions", "alternatives", "examples", "change", "confidence"],
  "additionalProperties": false
}`)
