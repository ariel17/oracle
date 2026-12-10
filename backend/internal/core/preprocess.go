package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
)

// PreprocessModel is the default model for preprocessing (decision 0002).
const PreprocessModel = "claude-sonnet-5-5"

// Preprocessor builds the document-level context explanations need
// (inception §9.1): a summary, a glossary, per-segment claims, and the
// reference graph. Embeddings are out of the MVP (decision 0002).
type Preprocessor struct {
	llm         ports.LLM
	store       ports.Store
	model       string
	batchSize   int
	concurrency int
	metrics     ports.Metrics
	clock       ports.Clock
}

// PreprocessOptions tunes a Preprocessor; zero values take the defaults.
type PreprocessOptions struct {
	Model       string        // default PreprocessModel
	BatchSize   int           // segments per claims call; default 25
	Concurrency int           // claims calls in flight; default 4
	Metrics     ports.Metrics // nil: no metrics
	Clock       ports.Clock   // times the run for MetricPreprocess; nil: not timed
}

// NewPreprocessor returns a preprocessor that caches its results in store.
func NewPreprocessor(llm ports.LLM, store ports.Store, opts PreprocessOptions) *Preprocessor {
	if opts.Model == "" {
		opts.Model = PreprocessModel
	}
	if opts.BatchSize <= 0 {
		opts.BatchSize = 25
	}
	if opts.Concurrency <= 0 {
		opts.Concurrency = 4
	}
	if opts.Metrics == nil {
		opts.Metrics = ports.NoopMetrics{}
	}
	return &Preprocessor{
		llm: llm, store: store, model: opts.Model, batchSize: opts.BatchSize, concurrency: opts.Concurrency,
		metrics: opts.Metrics, clock: opts.Clock,
	}
}

// Progress reports how many preprocessing steps are done out of total.
type Progress func(done, total int)

// Result is a preprocessed document.
type Result struct {
	Document   domain.Document
	Segments   []domain.Segment
	References []domain.Reference
	Cached     bool // loaded from the store; no model calls were made
}

// Run preprocesses doc. If the store already holds this document with the
// same content hash, it returns the stored result without calling the model.
// Otherwise it runs one summary call and the claims calls (batched, in
// parallel), saves everything, and returns it. Cancelling ctx stops every
// in-flight call; nothing is saved then.
func (p *Preprocessor) Run(ctx context.Context, doc domain.Document, segments []domain.Segment, progress Progress) (Result, error) {
	var start time.Time
	if p.clock != nil {
		start = p.clock.Now()
	}
	res, err := p.run(ctx, doc, segments, progress)
	if err != nil && !errors.Is(err, context.Canceled) {
		p.metrics.Add(ctx, ports.MetricErrors, 1, ports.WithError(err, ports.A("component", "preprocess"))...)
	}
	if p.clock != nil {
		p.metrics.Record(ctx, ports.MetricPreprocess, p.clock.Now().Sub(start).Seconds(), ports.WithError(err,
			ports.A("cache.hit", strconv.FormatBool(res.Cached)),
			ports.A("spec.size_bucket", ports.SizeBucket(len(segments))))...)
	}
	return res, err
}

func (p *Preprocessor) run(ctx context.Context, doc domain.Document, segments []domain.Segment, progress Progress) (Result, error) {
	if progress == nil {
		progress = func(int, int) {}
	}
	if cached, ok, err := p.cached(ctx, doc); err != nil {
		return Result{}, err
	} else if ok {
		progress(1, 1)
		return cached, nil
	}

	batches := chunk(segments, p.batchSize)
	total := 1 + len(batches)
	var (
		mu   sync.Mutex
		done int
	)
	step := func() {
		mu.Lock()
		done++
		d := done
		mu.Unlock()
		progress(d, total)
	}
	progress(0, total)

	specText := renderSpec(doc.Title, segments)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		summary  summaryOut
		claims   = map[string][]string{}
		refs     []domain.Reference
		firstErr error
		errOnce  sync.Once
		wg       sync.WaitGroup
	)
	fail := func(err error) {
		errOnce.Do(func() {
			firstErr = err
			cancel()
		})
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		s, err := p.summarize(ctx, specText)
		if err != nil {
			fail(fmt.Errorf("summary: %w", err))
			return
		}
		mu.Lock()
		summary = s
		mu.Unlock()
		step()
	}()

	sem := make(chan struct{}, p.concurrency)
	known := make(map[string]bool, len(segments))
	for _, s := range segments {
		known[s.ID] = true
	}
	for i, batch := range batches {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			// select picks at random when both cases are ready, so a batch can
			// get a slot after another one failed: check again before calling.
			if ctx.Err() != nil {
				return
			}
			out, err := p.extract(ctx, specText, batch)
			if err != nil {
				fail(fmt.Errorf("claims batch %d: %w", i+1, err))
				return
			}
			c, r := validateClaims(out, batch, known)
			mu.Lock()
			for id, cl := range c {
				claims[id] = cl
			}
			refs = append(refs, r...)
			mu.Unlock()
			step()
		}()
	}
	wg.Wait()

	if firstErr != nil {
		return Result{}, fmt.Errorf("preprocess: %w", firstErr)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, fmt.Errorf("preprocess: %w", err)
	}

	doc.Summary = summary.Summary
	doc.Glossary = map[string]string{}
	for _, g := range summary.Glossary {
		if t := strings.TrimSpace(g.Term); t != "" {
			doc.Glossary[t] = strings.TrimSpace(g.Definition)
		}
	}
	out := make([]domain.Segment, len(segments))
	for i, s := range segments {
		s.Claims = claims[s.ID]
		out[i] = s
	}
	sortRefs(refs)
	if err := p.store.SaveDocument(ctx, doc, out, refs); err != nil {
		return Result{}, fmt.Errorf("preprocess: save: %w", err)
	}
	return Result{Document: doc, Segments: out, References: refs}, nil
}

func (p *Preprocessor) cached(ctx context.Context, doc domain.Document) (Result, bool, error) {
	stored, err := p.store.GetDocument(ctx, doc.ID)
	if errors.Is(err, ports.ErrNotFound) {
		return Result{}, false, nil
	}
	if err != nil {
		return Result{}, false, fmt.Errorf("preprocess: load cache: %w", err)
	}
	if stored.ContentHash != doc.ContentHash || doc.ContentHash == "" || stored.Summary == "" {
		return Result{}, false, nil
	}
	segs, err := p.store.Segments(ctx, doc.ID)
	if err != nil {
		return Result{}, false, fmt.Errorf("preprocess: load cache: %w", err)
	}
	refs, err := p.store.References(ctx, doc.ID)
	if err != nil {
		return Result{}, false, fmt.Errorf("preprocess: load cache: %w", err)
	}
	return Result{Document: stored, Segments: segs, References: refs, Cached: true}, true, nil
}

// ---------------------------------------------------------------- model calls

type summaryOut struct {
	Summary  string `json:"summary"`
	Glossary []struct {
		Term       string `json:"term"`
		Definition string `json:"definition"`
	} `json:"glossary"`
}

type claimsOut struct {
	Segments []struct {
		ID         string   `json:"id"`
		Claims     []string `json:"claims"`
		References []struct {
			Target string `json:"target"`
			Kind   string `json:"kind"`
		} `json:"references"`
	} `json:"segments"`
}

func (p *Preprocessor) summarize(ctx context.Context, specText string) (summaryOut, error) {
	raw, err := p.llm.Structured(ctx, ports.LLMRequest{
		Model:     p.model,
		MaxTokens: 2000,
		Messages: []ports.Message{
			{Role: ports.RoleSystem, Content: preprocessSystem},
			{Role: ports.RoleSystem, Content: specText},
			{Role: ports.RoleUser, Content: summaryInstruction},
		},
	}, summarySchema)
	if err != nil {
		return summaryOut{}, err
	}
	var out summaryOut
	if err := json.Unmarshal(raw, &out); err != nil {
		return summaryOut{}, fmt.Errorf("decode summary: %w", err)
	}
	return out, nil
}

func (p *Preprocessor) extract(ctx context.Context, specText string, batch []domain.Segment) (claimsOut, error) {
	ids := make([]string, len(batch))
	for i, s := range batch {
		ids[i] = s.ID
	}
	raw, err := p.llm.Structured(ctx, ports.LLMRequest{
		Model:     p.model,
		MaxTokens: 4000,
		Messages: []ports.Message{
			{Role: ports.RoleSystem, Content: preprocessSystem},
			{Role: ports.RoleSystem, Content: specText},
			{Role: ports.RoleUser, Content: claimsInstruction + "\n\nSegments: " + strings.Join(ids, ", ")},
		},
	}, claimsSchema)
	if err != nil {
		return claimsOut{}, err
	}
	var out claimsOut
	if err := json.Unmarshal(raw, &out); err != nil {
		return claimsOut{}, fmt.Errorf("decode claims: %w", err)
	}
	return out, nil
}

// validateClaims keeps only what the batch asked for: claims for its own
// segments, and references from them to segments that exist, of a known
// kind, never to themselves. The model's output is never trusted blindly.
func validateClaims(out claimsOut, batch []domain.Segment, known map[string]bool) (map[string][]string, []domain.Reference) {
	inBatch := make(map[string]bool, len(batch))
	for _, s := range batch {
		inBatch[s.ID] = true
	}
	claims := map[string][]string{}
	var refs []domain.Reference
	seen := map[domain.Reference]bool{}
	for _, s := range out.Segments {
		if !inBatch[s.ID] {
			continue
		}
		for _, c := range s.Claims {
			if c = strings.TrimSpace(c); c != "" {
				claims[s.ID] = append(claims[s.ID], c)
			}
		}
		for _, r := range s.References {
			kind := domain.ReferenceKind(r.Kind)
			if !known[r.Target] || r.Target == s.ID || (kind != domain.RefJustifies && kind != domain.RefDepends && kind != domain.RefContradicts) {
				continue
			}
			ref := domain.Reference{SourceID: s.ID, TargetID: r.Target, Kind: kind}
			if !seen[ref] {
				seen[ref] = true
				refs = append(refs, ref)
			}
		}
	}
	return claims, refs
}

// renderSpec lays the spec out with segment ids so the model can cite them.
// It goes in a system message, which the LLM adapter caches.
func renderSpec(title string, segments []domain.Segment) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<spec title=%q>\n", title)
	for _, s := range segments {
		fmt.Fprintf(&b, "[%s] (%s) %s\n", s.ID, strings.Join(s.SectionPath, " > "), s.Text)
	}
	b.WriteString("</spec>")
	return b.String()
}

func chunk(segs []domain.Segment, n int) [][]domain.Segment {
	var out [][]domain.Segment
	for len(segs) > 0 {
		k := min(n, len(segs))
		out = append(out, segs[:k])
		segs = segs[k:]
	}
	return out
}

func sortRefs(refs []domain.Reference) {
	key := func(r domain.Reference) string { return r.SourceID + "\x00" + r.TargetID + "\x00" + string(r.Kind) }
	for i := 1; i < len(refs); i++ {
		for j := i; j > 0 && key(refs[j]) < key(refs[j-1]); j-- {
			refs[j], refs[j-1] = refs[j-1], refs[j]
		}
	}
}

const preprocessSystem = `You analyze a technical spec so that an assistant can later explain it by voice. The spec follows, one segment per line as "[segment-id] (section path) text". Only use what the spec says; never invent facts. Refer to segments only by the ids shown.`

const summaryInstruction = `Write a summary of the whole spec in about 300 words, in the spec's language, and a glossary of the terms the spec defines or relies on (acronyms included), each with a one-sentence definition taken from the spec when it gives one.`

const claimsInstruction = `For each segment listed below, extract its claims (decisions, requirements, and statements of fact, each as one short sentence) and its references to other segments of the spec: "justifies" when this segment gives the reason for the other, "depends" when it relies on the other, "contradicts" when they disagree. Only list references that are clearly supported by the text.`

var summarySchema = []byte(`{
  "type": "object",
  "properties": {
    "summary": {"type": "string"},
    "glossary": {"type": "array", "items": {
      "type": "object",
      "properties": {"term": {"type": "string"}, "definition": {"type": "string"}},
      "required": ["term", "definition"], "additionalProperties": false
    }}
  },
  "required": ["summary", "glossary"],
  "additionalProperties": false
}`)

var claimsSchema = []byte(`{
  "type": "object",
  "properties": {
    "segments": {"type": "array", "items": {
      "type": "object",
      "properties": {
        "id": {"type": "string"},
        "claims": {"type": "array", "items": {"type": "string"}},
        "references": {"type": "array", "items": {
          "type": "object",
          "properties": {
            "target": {"type": "string"},
            "kind": {"type": "string", "enum": ["justifies", "depends", "contradicts"]}
          },
          "required": ["target", "kind"], "additionalProperties": false
        }}
      },
      "required": ["id", "claims", "references"], "additionalProperties": false
    }}
  },
  "required": ["segments"],
  "additionalProperties": false
}`)
