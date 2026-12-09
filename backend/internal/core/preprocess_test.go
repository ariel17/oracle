package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/fakes"
)

// specLLM answers preprocessing calls from their content: it summarizes,
// or it reads the segment ids the batch asks for and returns a claim and a
// reference for each. That keeps answers correct whatever order parallel
// batches run in.
type specLLM struct {
	delay     time.Duration
	failOn    string // a segment id whose batch fails
	extraRefs bool   // add references the validator must drop

	calls     atomic.Int32
	failed    atomic.Bool  // set once failOn has been hit
	liveAfter atomic.Int32 // calls started with a live context after the failure
	inFlight  atomic.Int32
	peak      atomic.Int32
	mu        sync.Mutex
	reqs      []ports.LLMRequest
}

func (f *specLLM) Stream(context.Context, ports.LLMRequest) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) { yield("", errors.New("not used")) }
}

func (f *specLLM) Embed(context.Context, []string) ([][]float32, error) {
	return nil, errors.New("not used")
}

func (f *specLLM) Structured(ctx context.Context, req ports.LLMRequest, schema []byte) ([]byte, error) {
	f.calls.Add(1)
	if f.failed.Load() && ctx.Err() == nil {
		f.liveAfter.Add(1)
	}
	n := f.inFlight.Add(1)
	defer f.inFlight.Add(-1)
	for {
		p := f.peak.Load()
		if n <= p || f.peak.CompareAndSwap(p, n) {
			break
		}
	}
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()

	select {
	case <-time.After(f.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	user := req.Messages[len(req.Messages)-1].Content
	if !strings.Contains(user, "Segments: ") {
		return []byte(`{"summary":"Payments flow through events.","glossary":[{"term":"DLQ","definition":"dead letter queue"},{"term":" ","definition":"blank terms are dropped"}]}`), nil
	}
	ids := strings.Split(user[strings.Index(user, "Segments: ")+len("Segments: "):], ", ")
	var out claimsOut
	for _, id := range ids {
		if id == f.failOn {
			f.failed.Store(true)
			return nil, errors.New("model error")
		}
		s := struct {
			ID         string   `json:"id"`
			Claims     []string `json:"claims"`
			References []struct {
				Target string `json:"target"`
				Kind   string `json:"kind"`
			} `json:"references"`
		}{ID: id, Claims: []string{"claim of " + id, "  "}}
		if id != "s0" {
			s.References = append(s.References, struct {
				Target string `json:"target"`
				Kind   string `json:"kind"`
			}{Target: "s0", Kind: "depends"})
		}
		if f.extraRefs {
			s.References = append(s.References,
				struct {
					Target string `json:"target"`
					Kind   string `json:"kind"`
				}{Target: "nope", Kind: "depends"},
				struct {
					Target string `json:"target"`
					Kind   string `json:"kind"`
				}{Target: id, Kind: "justifies"},
				struct {
					Target string `json:"target"`
					Kind   string `json:"kind"`
				}{Target: "s0", Kind: "loves"},
			)
		}
		out.Segments = append(out.Segments, s)
	}
	if f.extraRefs {
		out.Segments = append(out.Segments, out.Segments[0])
		out.Segments[len(out.Segments)-1].ID = "not-in-batch"
	}
	return json.Marshal(out)
}

func testSegments(n int) []domain.Segment {
	segs := make([]domain.Segment, n)
	for i := range segs {
		segs[i] = domain.Segment{ID: fmt.Sprintf("s%d", i), Order: i + 1, SectionPath: []string{"Design"}, Text: fmt.Sprintf("Paragraph %d.", i)}
	}
	return segs
}

func TestPreprocessRun(t *testing.T) {
	llm := &specLLM{}
	store := fakes.NewStore()
	p := NewPreprocessor(llm, store, PreprocessOptions{BatchSize: 4, Concurrency: 3})
	doc := domain.Document{ID: "d1", Title: "Payments", ContentHash: "h1"}
	segs := testSegments(10) // 3 batches: 4 + 4 + 2

	var progress []string
	var pmu sync.Mutex
	res, err := p.Run(context.Background(), doc, segs, func(done, total int) {
		pmu.Lock()
		progress = append(progress, fmt.Sprintf("%d/%d", done, total))
		pmu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Cached || res.Document.Summary != "Payments flow through events." || res.Document.Glossary["DLQ"] != "dead letter queue" || len(res.Document.Glossary) != 1 {
		t.Fatalf("document = %+v", res.Document)
	}
	for _, s := range res.Segments {
		if len(s.Claims) != 1 || s.Claims[0] != "claim of "+s.ID {
			t.Errorf("segment %s claims = %q", s.ID, s.Claims)
		}
	}
	if len(res.References) != 9 || res.References[0] != (domain.Reference{SourceID: "s1", TargetID: "s0", Kind: domain.RefDepends}) {
		t.Fatalf("references = %+v", res.References)
	}
	if got := llm.calls.Load(); got != 4 {
		t.Fatalf("model calls = %d, want 1 summary + 3 batches", got)
	}
	if progress[0] != "0/4" || progress[len(progress)-1] != "4/4" || len(progress) != 5 {
		t.Fatalf("progress = %v", progress)
	}

	// Saved for the walkthrough and the next run.
	saved, err := store.Segments(context.Background(), "d1")
	if err != nil || saved[3].Claims[0] != "claim of s3" {
		t.Fatalf("saved segments = %+v, %v", saved, err)
	}

	// Every call puts the whole spec in a cached system message.
	req := llm.reqs[0]
	if len(req.Messages) != 3 || req.Messages[1].Role != ports.RoleSystem || !strings.Contains(req.Messages[1].Content, "[s9] (Design) Paragraph 9.") || req.Model != PreprocessModel {
		t.Fatalf("request = %+v", req)
	}
}

func TestPreprocessUsesCacheForUnchangedSpec(t *testing.T) {
	llm := &specLLM{}
	store := fakes.NewStore()
	p := NewPreprocessor(llm, store, PreprocessOptions{})
	doc := domain.Document{ID: "d1", ContentHash: "h1"}
	if _, err := p.Run(context.Background(), doc, testSegments(3), nil); err != nil {
		t.Fatal(err)
	}
	calls := llm.calls.Load()

	res, err := p.Run(context.Background(), doc, testSegments(3), nil)
	if err != nil || !res.Cached || len(res.Segments) != 3 || res.Segments[2].Claims[0] != "claim of s2" {
		t.Fatalf("second run = %+v, %v", res, err)
	}
	if llm.calls.Load() != calls {
		t.Fatal("an unchanged spec called the model again")
	}

	doc.ContentHash = "h2"
	if res, err := p.Run(context.Background(), doc, testSegments(3), nil); err != nil || res.Cached {
		t.Fatalf("a changed spec must be preprocessed again: %+v, %v", res, err)
	}
}

func TestPreprocessDropsInvalidModelOutput(t *testing.T) {
	llm := &specLLM{extraRefs: true}
	res, err := NewPreprocessor(llm, fakes.NewStore(), PreprocessOptions{BatchSize: 2}).Run(context.Background(), domain.Document{ID: "d", ContentHash: "h"}, testSegments(3), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res.References {
		if r.TargetID == "nope" || r.TargetID == r.SourceID || r.Kind == "loves" || r.SourceID == "not-in-batch" {
			t.Errorf("invalid reference kept: %+v", r)
		}
	}
	if len(res.References) != 2 {
		t.Errorf("references = %+v, want s1→s0 and s2→s0", res.References)
	}
}

func TestPreprocessRunsBatchesInParallel(t *testing.T) {
	llm := &specLLM{delay: 30 * time.Millisecond}
	start := time.Now()
	_, err := NewPreprocessor(llm, fakes.NewStore(), PreprocessOptions{BatchSize: 10, Concurrency: 4}).
		Run(context.Background(), domain.Document{ID: "d", ContentHash: "h"}, testSegments(150), nil)
	if err != nil {
		t.Fatal(err)
	}
	// 15 batches at 4 at a time plus the summary in parallel: ~4 rounds, not 16.
	if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
		t.Errorf("150 segments took %v; batches don't seem to run in parallel", elapsed)
	}
	if peak := llm.peak.Load(); peak > 5 {
		t.Errorf("peak concurrent calls = %d, want at most 4 batches + the summary", peak)
	}
}

func TestPreprocessFailureCancelsTheRest(t *testing.T) {
	llm := &specLLM{delay: 20 * time.Millisecond, failOn: "s0"}
	store := fakes.NewStore()
	_, err := NewPreprocessor(llm, store, PreprocessOptions{BatchSize: 1, Concurrency: 1}).
		Run(context.Background(), domain.Document{ID: "d", ContentHash: "h"}, testSegments(20), nil)
	if err == nil || !strings.Contains(err.Error(), "claims batch 1") {
		t.Fatalf("err = %v", err)
	}
	if n := llm.liveAfter.Load(); n > 0 {
		t.Errorf("%d calls started with a live context after the failure; the run should cancel them", n)
	}
	if _, err := store.GetDocument(context.Background(), "d"); !errors.Is(err, ports.ErrNotFound) {
		t.Error("a failed run must not save anything")
	}
}

func TestPreprocessCancellation(t *testing.T) {
	llm := &specLLM{delay: time.Hour}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := NewPreprocessor(llm, fakes.NewStore(), PreprocessOptions{BatchSize: 1}).
			Run(ctx, domain.Document{ID: "d", ContentHash: "h"}, testSegments(8), nil)
		done <- err
	}()
	for llm.inFlight.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if n := llm.inFlight.Load(); n != 0 {
		t.Fatalf("%d model calls still in flight after Run returned", n)
	}
}

func TestPreprocessSummaryFailure(t *testing.T) {
	llm := fakes.NewLLM()
	llm.Err = errors.New("down")
	_, err := NewPreprocessor(llm, fakes.NewStore(), PreprocessOptions{}).Run(context.Background(), domain.Document{ID: "d", ContentHash: "h"}, testSegments(1), nil)
	if err == nil {
		t.Fatal("want an error")
	}
}
