// Package domain holds Oracle's data model (inception §10). It is plain data
// with small validation helpers and imports only the standard library, so
// both ports and core can depend on it without a cycle.
package domain

import (
	"fmt"
	"time"
)

// Project is a GitHub repository the user added once.
type Project struct {
	ID        string
	Host      string // "github.com" or a GitHub Enterprise Server host
	Owner     string
	Repo      string
	SpecPaths []string // optional path prefixes where specs live; empty means any
	Order     int
}

// FullName returns "owner/repo".
func (p Project) FullName() string { return p.Owner + "/" + p.Repo }

// SourceType says where a document came from.
type SourceType string

const (
	SourceFile SourceType = "file"
	SourcePR   SourceType = "pr"
)

// Valid reports whether t is a known source type.
func (t SourceType) Valid() bool { return t == SourceFile || t == SourcePR }

// Document is a spec opened in Oracle.
type Document struct {
	ID          string
	Title       string
	Source      SourceType
	ContentHash string
	Summary     string
	Glossary    map[string]string // term → definition
}

// PRSource links a document to the pull request it came from.
type PRSource struct {
	DocumentID  string
	ProjectID   string
	Number      int
	Path        string
	BaseSHA     string
	HeadSHA     string
	Title       string
	Description string
}

// SegmentType is the kind of reading unit.
type SegmentType string

const (
	SegmentParagraph SegmentType = "paragraph"
	SegmentList      SegmentType = "list"
	SegmentTable     SegmentType = "table"
	SegmentCode      SegmentType = "code"
	SegmentQuote     SegmentType = "quote"
)

// ChangeStatus classifies a segment against the PR base (changes-only mode).
type ChangeStatus string

const (
	ChangeUnchanged ChangeStatus = "unchanged"
	ChangeNew       ChangeStatus = "new"
	ChangeModified  ChangeStatus = "modified"
)

// Segment is the walkthrough's reading unit.
type Segment struct {
	ID          string
	DocumentID  string
	SectionPath []string
	Order       int
	Type        SegmentType
	Text        string
	Sentences   []string
	Change      ChangeStatus
	Claims      []string
}

// ReferenceKind is the type of an edge in the reference graph.
type ReferenceKind string

const (
	RefJustifies   ReferenceKind = "justifies"
	RefDepends     ReferenceKind = "depends"
	RefContradicts ReferenceKind = "contradicts"
)

// Reference is an edge between two segments.
type Reference struct {
	SourceID string
	TargetID string
	Kind     ReferenceKind
}

// Origin is where a reason comes from. Every spoken reason carries one.
type Origin string

const (
	OriginSpec      Origin = "spec"
	OriginDeduction Origin = "deduction"
	OriginPR        Origin = "pr"
	OriginInference Origin = "inference"
)

// Valid reports whether o is a known origin.
func (o Origin) Valid() bool {
	switch o {
	case OriginSpec, OriginDeduction, OriginPR, OriginInference:
		return true
	}
	return false
}

// NeedsCitation reports whether a reason with this origin must point to
// something that exists (a segment or a PR comment).
func (o Origin) NeedsCitation() bool { return o == OriginSpec || o == OriginPR }

// Reason is one justification inside an explanation.
type Reason struct {
	Text   string
	Origin Origin
	Ref    string // segment id or PR comment id when Origin needs a citation
}

// Confidence is the model's stated confidence in an explanation.
type Confidence string

const (
	ConfidenceLow    Confidence = "low"
	ConfidenceMedium Confidence = "medium"
	ConfidenceHigh   Confidence = "high"
)

// ReadingMode is how the walkthrough treats each paragraph (inception §4.3).
type ReadingMode string

const (
	ModeExplainOnly    ReadingMode = "explain-only"
	ModeReadAndExplain ReadingMode = "read-and-explain"
	ModeSkim           ReadingMode = "skim"
	ModeChangesOnly    ReadingMode = "changes-only"
)

// Valid reports whether m is a known reading mode.
func (m ReadingMode) Valid() bool {
	switch m {
	case ModeExplainOnly, ModeReadAndExplain, ModeSkim, ModeChangesOnly:
		return true
	}
	return false
}

// MaxDepth is the deepest explanation level (inception §9.4).
const MaxDepth = 3

// WordMark places one spoken word in time, relative to the start of its audio.
type WordMark struct {
	Word  string
	Start time.Duration
	End   time.Duration
}

// Explanation is the structured explanation of a segment at a depth level.
type Explanation struct {
	SegmentID    string
	Level        int
	Mode         ReadingMode
	Profile      string
	Claim        string
	Reasons      []Reason
	Assumptions  []string
	Alternatives []string
	Confidence   Confidence
	Spoken       string
}

// Validate checks the invariants every explanation must hold before it is spoken.
func (e Explanation) Validate() error {
	if e.SegmentID == "" {
		return fmt.Errorf("explanation without segment id")
	}
	if e.Level < 0 || e.Level > MaxDepth {
		return fmt.Errorf("explanation level %d out of range 0..%d", e.Level, MaxDepth)
	}
	for i, r := range e.Reasons {
		if !r.Origin.Valid() {
			return fmt.Errorf("reason %d: unknown origin %q", i, r.Origin)
		}
		if r.Origin.NeedsCitation() && r.Ref == "" {
			return fmt.Errorf("reason %d: origin %q without a reference", i, r.Origin)
		}
	}
	return nil
}

// Cursor is a position in a document: segment, sentence and word.
type Cursor struct {
	SegmentID string
	Sentence  int
	Word      int
}

// Session is one walkthrough of a document.
type Session struct {
	ID         string
	DocumentID string
	Cursor     Cursor
	DepthStack []Cursor // anchors of the "why?" levels currently open
	Mode       ReadingMode
	SeenSHA    string
}

// EventKind is the type of a session event.
type EventKind string

const (
	EventTransition   EventKind = "transition"
	EventInterruption EventKind = "interruption"
	EventIntent       EventKind = "intent"
	EventNavigation   EventKind = "navigation"
	EventNote         EventKind = "note"
)

// Event is one entry of a session's log, used for the summary and metrics.
// Transcriptions are kept only for notes and questions, never logged.
type Event struct {
	SessionID     string
	At            time.Time
	Kind          EventKind
	Detail        string
	Transcription string
	Anchor        Cursor
	Latencies     map[string]time.Duration
}
