package fakes

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
)

var _ ports.Store = (*Store)(nil)

// Store is an in-memory ports.Store. It copies slices and maps on the way in
// and out, so callers can't mutate stored state by accident.
type Store struct {
	mu           sync.Mutex
	projects     map[string]domain.Project
	documents    map[string]domain.Document
	segments     map[string][]domain.Segment
	references   map[string][]domain.Reference
	prSources    map[string]domain.PRSource
	embeddings   map[string]map[string][]float32
	explanations map[ports.ExplanationKey]domain.Explanation
	sessions     map[string]domain.Session
	events       map[string][]domain.Event
}

// NewStore returns an empty in-memory store.
func NewStore() *Store {
	return &Store{
		projects:     map[string]domain.Project{},
		documents:    map[string]domain.Document{},
		segments:     map[string][]domain.Segment{},
		references:   map[string][]domain.Reference{},
		prSources:    map[string]domain.PRSource{},
		embeddings:   map[string]map[string][]float32{},
		explanations: map[ports.ExplanationKey]domain.Explanation{},
		sessions:     map[string]domain.Session{},
		events:       map[string][]domain.Event{},
	}
}

func (s *Store) lock(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("fake store: %w", err)
	}
	s.mu.Lock()
	return nil
}

func notFound(kind, id string) error { return fmt.Errorf("%s %q: %w", kind, id, ports.ErrNotFound) }

// SaveProject implements ports.Store.
func (s *Store) SaveProject(ctx context.Context, p domain.Project) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.mu.Unlock()
	p.SpecPaths = slices.Clone(p.SpecPaths)
	s.projects[p.ID] = p
	return nil
}

// ListProjects implements ports.Store.
func (s *Store) ListProjects(ctx context.Context) ([]domain.Project, error) {
	if err := s.lock(ctx); err != nil {
		return nil, err
	}
	defer s.mu.Unlock()
	out := make([]domain.Project, 0, len(s.projects))
	for _, p := range s.projects {
		p.SpecPaths = slices.Clone(p.SpecPaths)
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// DeleteProject implements ports.Store.
func (s *Store) DeleteProject(ctx context.Context, id string) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.mu.Unlock()
	if _, ok := s.projects[id]; !ok {
		return notFound("project", id)
	}
	delete(s.projects, id)
	return nil
}

func cloneSegment(seg domain.Segment) domain.Segment {
	seg.SectionPath = slices.Clone(seg.SectionPath)
	seg.Sentences = slices.Clone(seg.Sentences)
	seg.Claims = slices.Clone(seg.Claims)
	return seg
}

func cloneDocument(d domain.Document) domain.Document {
	if d.Glossary != nil {
		g := make(map[string]string, len(d.Glossary))
		for k, v := range d.Glossary {
			g[k] = v
		}
		d.Glossary = g
	}
	return d
}

// SaveDocument implements ports.Store.
func (s *Store) SaveDocument(ctx context.Context, doc domain.Document, segments []domain.Segment, refs []domain.Reference) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.mu.Unlock()
	segs := make([]domain.Segment, len(segments))
	for i, seg := range segments {
		seg.DocumentID = doc.ID
		segs[i] = cloneSegment(seg)
	}
	sort.SliceStable(segs, func(i, j int) bool { return segs[i].Order < segs[j].Order })
	s.documents[doc.ID] = cloneDocument(doc)
	s.segments[doc.ID] = segs
	s.references[doc.ID] = slices.Clone(refs)
	return nil
}

// GetDocument implements ports.Store.
func (s *Store) GetDocument(ctx context.Context, id string) (domain.Document, error) {
	if err := s.lock(ctx); err != nil {
		return domain.Document{}, err
	}
	defer s.mu.Unlock()
	d, ok := s.documents[id]
	if !ok {
		return domain.Document{}, notFound("document", id)
	}
	return cloneDocument(d), nil
}

// Segments implements ports.Store.
func (s *Store) Segments(ctx context.Context, documentID string) ([]domain.Segment, error) {
	if err := s.lock(ctx); err != nil {
		return nil, err
	}
	defer s.mu.Unlock()
	if _, ok := s.documents[documentID]; !ok {
		return nil, notFound("document", documentID)
	}
	out := make([]domain.Segment, len(s.segments[documentID]))
	for i, seg := range s.segments[documentID] {
		out[i] = cloneSegment(seg)
	}
	return out, nil
}

// References implements ports.Store.
func (s *Store) References(ctx context.Context, documentID string) ([]domain.Reference, error) {
	if err := s.lock(ctx); err != nil {
		return nil, err
	}
	defer s.mu.Unlock()
	if _, ok := s.documents[documentID]; !ok {
		return nil, notFound("document", documentID)
	}
	return slices.Clone(s.references[documentID]), nil
}

// DeleteDocument implements ports.Store.
func (s *Store) DeleteDocument(ctx context.Context, id string) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.mu.Unlock()
	if _, ok := s.documents[id]; !ok {
		return notFound("document", id)
	}
	segIDs := map[string]bool{}
	for _, seg := range s.segments[id] {
		segIDs[seg.ID] = true
	}
	for k := range s.explanations {
		if segIDs[k.SegmentID] {
			delete(s.explanations, k)
		}
	}
	for sid, sess := range s.sessions {
		if sess.DocumentID == id {
			delete(s.sessions, sid)
			delete(s.events, sid)
		}
	}
	delete(s.documents, id)
	delete(s.segments, id)
	delete(s.references, id)
	delete(s.prSources, id)
	delete(s.embeddings, id)
	return nil
}

// SavePRSource implements ports.Store.
func (s *Store) SavePRSource(ctx context.Context, src domain.PRSource) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.mu.Unlock()
	s.prSources[src.DocumentID] = src
	return nil
}

// GetPRSource implements ports.Store.
func (s *Store) GetPRSource(ctx context.Context, documentID string) (domain.PRSource, error) {
	if err := s.lock(ctx); err != nil {
		return domain.PRSource{}, err
	}
	defer s.mu.Unlock()
	src, ok := s.prSources[documentID]
	if !ok {
		return domain.PRSource{}, notFound("pr source", documentID)
	}
	return src, nil
}

// SaveEmbeddings implements ports.Store.
func (s *Store) SaveEmbeddings(ctx context.Context, documentID string, vectors map[string][]float32) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.mu.Unlock()
	if _, ok := s.documents[documentID]; !ok {
		return notFound("document", documentID)
	}
	m := s.embeddings[documentID]
	if m == nil {
		m = map[string][]float32{}
		s.embeddings[documentID] = m
	}
	for id, v := range vectors {
		m[id] = slices.Clone(v)
	}
	return nil
}

func cosine(a, b []float32) float32 {
	if len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return float32(dot / (math.Sqrt(na) * math.Sqrt(nb)))
}

// SearchSegments implements ports.Store with brute-force cosine similarity.
func (s *Store) SearchSegments(ctx context.Context, documentID string, query []float32, k int) ([]ports.ScoredSegment, error) {
	if err := s.lock(ctx); err != nil {
		return nil, err
	}
	defer s.mu.Unlock()
	if _, ok := s.documents[documentID]; !ok {
		return nil, notFound("document", documentID)
	}
	var out []ports.ScoredSegment
	for _, seg := range s.segments[documentID] {
		v, ok := s.embeddings[documentID][seg.ID]
		if !ok {
			continue
		}
		out = append(out, ports.ScoredSegment{Segment: cloneSegment(seg), Score: cosine(query, v)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if k >= 0 && len(out) > k {
		out = out[:k]
	}
	return out, nil
}

// SaveExplanation implements ports.Store.
func (s *Store) SaveExplanation(ctx context.Context, key ports.ExplanationKey, e domain.Explanation) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.mu.Unlock()
	e.Reasons = slices.Clone(e.Reasons)
	e.Assumptions = slices.Clone(e.Assumptions)
	e.Alternatives = slices.Clone(e.Alternatives)
	s.explanations[key] = e
	return nil
}

// GetExplanation implements ports.Store.
func (s *Store) GetExplanation(ctx context.Context, key ports.ExplanationKey) (domain.Explanation, error) {
	if err := s.lock(ctx); err != nil {
		return domain.Explanation{}, err
	}
	defer s.mu.Unlock()
	e, ok := s.explanations[key]
	if !ok {
		return domain.Explanation{}, notFound("explanation", fmt.Sprintf("%+v", key))
	}
	e.Reasons = slices.Clone(e.Reasons)
	e.Assumptions = slices.Clone(e.Assumptions)
	e.Alternatives = slices.Clone(e.Alternatives)
	return e, nil
}

// SaveSession implements ports.Store.
func (s *Store) SaveSession(ctx context.Context, sess domain.Session) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.mu.Unlock()
	sess.DepthStack = slices.Clone(sess.DepthStack)
	s.sessions[sess.ID] = sess
	return nil
}

// GetSession implements ports.Store.
func (s *Store) GetSession(ctx context.Context, id string) (domain.Session, error) {
	if err := s.lock(ctx); err != nil {
		return domain.Session{}, err
	}
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok {
		return domain.Session{}, notFound("session", id)
	}
	sess.DepthStack = slices.Clone(sess.DepthStack)
	return sess, nil
}

// AppendEvent implements ports.Store.
func (s *Store) AppendEvent(ctx context.Context, e domain.Event) error {
	if err := s.lock(ctx); err != nil {
		return err
	}
	defer s.mu.Unlock()
	if _, ok := s.sessions[e.SessionID]; !ok {
		return notFound("session", e.SessionID)
	}
	if e.Latencies != nil {
		l := make(map[string]time.Duration, len(e.Latencies))
		for k, v := range e.Latencies {
			l[k] = v
		}
		e.Latencies = l
	}
	s.events[e.SessionID] = append(s.events[e.SessionID], e)
	return nil
}

// Events implements ports.Store.
func (s *Store) Events(ctx context.Context, sessionID string) ([]domain.Event, error) {
	if err := s.lock(ctx); err != nil {
		return nil, err
	}
	defer s.mu.Unlock()
	if _, ok := s.sessions[sessionID]; !ok {
		return nil, notFound("session", sessionID)
	}
	return slices.Clone(s.events[sessionID]), nil
}
