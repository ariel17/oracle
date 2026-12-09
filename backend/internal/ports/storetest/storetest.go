// Package storetest is the contract every ports.Store implementation must
// pass. The in-memory fake runs it in unit tests; the SQLite adapter (#8)
// runs the same suite in its integration tests.
package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
)

// Run executes the contract against stores made by newStore. Each subtest
// gets a fresh, empty store.
func Run(t *testing.T, newStore func(t *testing.T) ports.Store) {
	t.Helper()
	tests := []struct {
		name string
		fn   func(t *testing.T, s ports.Store)
	}{
		{"projects", testProjects},
		{"documents and segments", testDocuments},
		{"missing records", testNotFound},
		{"pr source", testPRSource},
		{"similarity search", testSearch},
		{"explanation cache", testExplanations},
		{"sessions and events", testSessions},
		{"delete document cascades", testDeleteCascade},
		{"returned data is a copy", testCopies},
		{"cancelled context", testCancelled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { tt.fn(t, newStore(t)) })
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantNotFound(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("got %v, want an error wrapping ports.ErrNotFound", err)
	}
}

var ctx = context.Background()

func sampleDoc() (domain.Document, []domain.Segment, []domain.Reference) {
	doc := domain.Document{ID: "doc1", Title: "Payments", Source: domain.SourcePR, ContentHash: "abc", Summary: "sum", Glossary: map[string]string{"AEC": "acoustic echo cancellation"}}
	segs := []domain.Segment{
		{ID: "s2", Order: 2, Type: domain.SegmentParagraph, Text: "Second.", Sentences: []string{"Second."}, SectionPath: []string{"Design"}, Change: domain.ChangeNew},
		{ID: "s1", Order: 1, Type: domain.SegmentParagraph, Text: "First.", Sentences: []string{"First."}, SectionPath: []string{"Intro"}, Claims: []string{"c1"}},
	}
	refs := []domain.Reference{{SourceID: "s1", TargetID: "s2", Kind: domain.RefJustifies}}
	return doc, segs, refs
}

func testProjects(t *testing.T, s ports.Store) {
	must(t, s.SaveProject(ctx, domain.Project{ID: "b", Owner: "o", Repo: "b", Order: 1}))
	must(t, s.SaveProject(ctx, domain.Project{ID: "a", Owner: "o", Repo: "a", Order: 1, SpecPaths: []string{"docs/"}}))
	must(t, s.SaveProject(ctx, domain.Project{ID: "c", Owner: "o", Repo: "c", Order: 0}))
	got, err := s.ListProjects(ctx)
	must(t, err)
	if len(got) != 3 || got[0].ID != "c" || got[1].ID != "a" || got[2].ID != "b" {
		t.Fatalf("projects = %+v, want order c, a, b (by Order, then ID)", got)
	}
	if len(got[1].SpecPaths) != 1 || got[1].SpecPaths[0] != "docs/" {
		t.Fatalf("spec paths = %v", got[1].SpecPaths)
	}
	must(t, s.SaveProject(ctx, domain.Project{ID: "a", Owner: "o", Repo: "renamed", Order: 5}))
	must(t, s.DeleteProject(ctx, "b"))
	got, err = s.ListProjects(ctx)
	must(t, err)
	if len(got) != 2 || got[1].Repo != "renamed" {
		t.Fatalf("after update and delete = %+v", got)
	}
	wantNotFound(t, s.DeleteProject(ctx, "b"))
}

func testDocuments(t *testing.T, s ports.Store) {
	doc, segs, refs := sampleDoc()
	must(t, s.SaveDocument(ctx, doc, segs, refs))

	gotDoc, err := s.GetDocument(ctx, "doc1")
	must(t, err)
	if gotDoc.Title != "Payments" || gotDoc.Glossary["AEC"] == "" {
		t.Fatalf("document = %+v", gotDoc)
	}
	gotSegs, err := s.Segments(ctx, "doc1")
	must(t, err)
	if len(gotSegs) != 2 || gotSegs[0].ID != "s1" || gotSegs[1].ID != "s2" {
		t.Fatalf("segments not ordered by Order: %+v", gotSegs)
	}
	if gotSegs[0].DocumentID != "doc1" || gotSegs[1].Change != domain.ChangeNew || gotSegs[0].Claims[0] != "c1" {
		t.Fatalf("segment fields not kept: %+v", gotSegs)
	}
	gotRefs, err := s.References(ctx, "doc1")
	must(t, err)
	if len(gotRefs) != 1 || gotRefs[0].Kind != domain.RefJustifies {
		t.Fatalf("references = %+v", gotRefs)
	}

	// Saving again replaces segments and references.
	must(t, s.SaveDocument(ctx, doc, segs[:1], nil))
	gotSegs, err = s.Segments(ctx, "doc1")
	must(t, err)
	gotRefs, err = s.References(ctx, "doc1")
	must(t, err)
	if len(gotSegs) != 1 || len(gotRefs) != 0 {
		t.Fatalf("resave did not replace: %d segments, %d refs", len(gotSegs), len(gotRefs))
	}
}

func testNotFound(t *testing.T, s ports.Store) {
	_, err := s.GetDocument(ctx, "nope")
	wantNotFound(t, err)
	_, err = s.Segments(ctx, "nope")
	wantNotFound(t, err)
	_, err = s.GetPRSource(ctx, "nope")
	wantNotFound(t, err)
	_, err = s.GetExplanation(ctx, ports.ExplanationKey{SegmentID: "nope"})
	wantNotFound(t, err)
	_, err = s.GetSession(ctx, "nope")
	wantNotFound(t, err)
	wantNotFound(t, s.AppendEvent(ctx, domain.Event{SessionID: "nope"}))
	wantNotFound(t, s.DeleteDocument(ctx, "nope"))
}

func testPRSource(t *testing.T, s ports.Store) {
	doc, segs, refs := sampleDoc()
	must(t, s.SaveDocument(ctx, doc, segs, refs))
	src := domain.PRSource{DocumentID: "doc1", ProjectID: "p", Number: 12, Path: "docs/spec.md", BaseSHA: "b", HeadSHA: "h"}
	must(t, s.SavePRSource(ctx, src))
	got, err := s.GetPRSource(ctx, "doc1")
	must(t, err)
	if got != src {
		t.Fatalf("pr source = %+v, want %+v", got, src)
	}
}

func testSearch(t *testing.T, s ports.Store) {
	doc, segs, refs := sampleDoc()
	must(t, s.SaveDocument(ctx, doc, segs, refs))
	must(t, s.SaveEmbeddings(ctx, "doc1", map[string][]float32{"s1": {1, 0}, "s2": {0, 1}}))
	got, err := s.SearchSegments(ctx, "doc1", []float32{0.1, 0.9}, 1)
	must(t, err)
	if len(got) != 1 || got[0].Segment.ID != "s2" {
		t.Fatalf("top-1 = %+v, want s2", got)
	}
	got, err = s.SearchSegments(ctx, "doc1", []float32{1, 0}, 5)
	must(t, err)
	if len(got) != 2 || got[0].Segment.ID != "s1" || got[0].Score < got[1].Score {
		t.Fatalf("top-5 = %+v, want s1 first", got)
	}
}

func testExplanations(t *testing.T, s ports.Store) {
	key := ports.ExplanationKey{SegmentID: "s1", Level: 1, Mode: domain.ModeExplainOnly, Profile: "backend"}
	e := domain.Explanation{SegmentID: "s1", Level: 1, Claim: "c", Reasons: []domain.Reason{{Text: "r", Origin: domain.OriginSpec, Ref: "s2"}}, Spoken: "spoken"}
	must(t, s.SaveExplanation(ctx, key, e))
	got, err := s.GetExplanation(ctx, key)
	must(t, err)
	if got.Spoken != "spoken" || len(got.Reasons) != 1 || got.Reasons[0].Ref != "s2" {
		t.Fatalf("explanation = %+v", got)
	}
	other := key
	other.Level = 2
	_, err = s.GetExplanation(ctx, other)
	wantNotFound(t, err)
}

func testSessions(t *testing.T, s ports.Store) {
	sess := domain.Session{ID: "ses1", DocumentID: "doc1", Mode: domain.ModeSkim, Cursor: domain.Cursor{SegmentID: "s1", Sentence: 2, Word: 3}, DepthStack: []domain.Cursor{{SegmentID: "s1"}}}
	must(t, s.SaveSession(ctx, sess))
	got, err := s.GetSession(ctx, "ses1")
	must(t, err)
	if got.Cursor != sess.Cursor || len(got.DepthStack) != 1 || got.Mode != domain.ModeSkim {
		t.Fatalf("session = %+v", got)
	}
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	must(t, s.AppendEvent(ctx, domain.Event{SessionID: "ses1", At: at, Kind: domain.EventInterruption, Latencies: map[string]time.Duration{"mute": 120 * time.Millisecond}}))
	must(t, s.AppendEvent(ctx, domain.Event{SessionID: "ses1", At: at.Add(time.Second), Kind: domain.EventIntent, Detail: "why"}))
	events, err := s.Events(ctx, "ses1")
	must(t, err)
	if len(events) != 2 || events[0].Kind != domain.EventInterruption || events[1].Detail != "why" || events[0].Latencies["mute"] != 120*time.Millisecond {
		t.Fatalf("events = %+v", events)
	}
	if !events[0].At.Equal(at) {
		t.Fatalf("event time = %v, want %v", events[0].At, at)
	}
}

func testDeleteCascade(t *testing.T, s ports.Store) {
	doc, segs, refs := sampleDoc()
	must(t, s.SaveDocument(ctx, doc, segs, refs))
	must(t, s.SavePRSource(ctx, domain.PRSource{DocumentID: "doc1", Number: 1}))
	must(t, s.SaveEmbeddings(ctx, "doc1", map[string][]float32{"s1": {1}}))
	key := ports.ExplanationKey{SegmentID: "s1"}
	must(t, s.SaveExplanation(ctx, key, domain.Explanation{SegmentID: "s1"}))
	must(t, s.SaveSession(ctx, domain.Session{ID: "ses1", DocumentID: "doc1"}))
	must(t, s.AppendEvent(ctx, domain.Event{SessionID: "ses1", Kind: domain.EventNote}))
	// Unrelated data must survive.
	must(t, s.SaveSession(ctx, domain.Session{ID: "other", DocumentID: "doc2"}))

	must(t, s.DeleteDocument(ctx, "doc1"))

	_, err := s.GetDocument(ctx, "doc1")
	wantNotFound(t, err)
	_, err = s.GetPRSource(ctx, "doc1")
	wantNotFound(t, err)
	_, err = s.GetExplanation(ctx, key)
	wantNotFound(t, err)
	_, err = s.GetSession(ctx, "ses1")
	wantNotFound(t, err)
	_, err = s.Events(ctx, "ses1")
	wantNotFound(t, err)
	_, err = s.SearchSegments(ctx, "doc1", []float32{1}, 1)
	wantNotFound(t, err)
	if _, err := s.GetSession(ctx, "other"); err != nil {
		t.Fatalf("unrelated session deleted: %v", err)
	}
}

func testCopies(t *testing.T, s ports.Store) {
	doc, segs, refs := sampleDoc()
	must(t, s.SaveDocument(ctx, doc, segs, refs))
	segs[0].Sentences[0] = "mutated"
	doc.Glossary["AEC"] = "mutated"
	got, err := s.Segments(ctx, "doc1")
	must(t, err)
	got[0].Claims[0] = "mutated"
	again, err := s.Segments(ctx, "doc1")
	must(t, err)
	gotDoc, err := s.GetDocument(ctx, "doc1")
	must(t, err)
	if again[0].Claims[0] != "c1" || again[1].Sentences[0] != "Second." || gotDoc.Glossary["AEC"] == "mutated" {
		t.Fatal("store shares memory with its callers")
	}
}

func testCancelled(t *testing.T, s ports.Store) {
	c, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.SaveProject(c, domain.Project{ID: "x"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("SaveProject with cancelled ctx = %v, want context.Canceled", err)
	}
	if _, err := s.ListProjects(c); !errors.Is(err, context.Canceled) {
		t.Fatalf("ListProjects with cancelled ctx = %v, want context.Canceled", err)
	}
}
