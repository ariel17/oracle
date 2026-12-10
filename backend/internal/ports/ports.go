// Package ports declares the interfaces core uses to reach the outside world.
// Each port has one adapter per implementation under internal/adapters and an
// in-memory fake under internal/ports/fakes.
//
// Contract shared by every port:
//
//   - Every method that does I/O takes a context.Context first. When the
//     context is cancelled, the method stops work promptly and returns an
//     error wrapping ctx.Err(). Nothing keeps running after it returns.
//   - Streaming methods return an iter.Seq2[T, error]. The stream starts when
//     the caller ranges over it, yields values in order, and ends when the
//     source is exhausted, when the caller breaks out of the loop, or after
//     yielding exactly one non-nil error (ctx.Err() on cancellation). After
//     an error, no further values are yielded. A stream is ranged at most once.
//   - Ports never log the content they carry (spec text, transcriptions,
//     prompts); see the security rules in CLAUDE.md.
package ports

import (
	"context"
	"iter"
	"time"

	"github.com/ariel17/oracle/backend/internal/domain"
)

// ---------------------------------------------------------------- speech

// Audio is mono PCM audio.
type Audio struct {
	SampleRate int // Hz, 16000 for STT input
	Samples    []int16
}

// Duration returns the length of the audio.
func (a Audio) Duration() time.Duration {
	if a.SampleRate <= 0 {
		return 0
	}
	return time.Duration(len(a.Samples)) * time.Second / time.Duration(a.SampleRate)
}

// Transcript is the text recognized in an utterance.
type Transcript struct {
	Text     string
	Language string // BCP-47, e.g. "es"
}

// STT transcribes speech to text.
type STT interface {
	// Transcribe recognizes one complete utterance (the VAD already decided
	// the turn ended). language is a BCP-47 hint; empty means auto-detect.
	// Cancelling ctx aborts the transcription.
	Transcribe(ctx context.Context, audio Audio, language string) (Transcript, error)
}

// SpeechChunk is a piece of synthesized speech with the timing of its words.
// Word marks are relative to the start of this chunk's audio.
type SpeechChunk struct {
	Audio Audio
	Words []domain.WordMark
}

// TTS synthesizes speech.
type TTS interface {
	// Synthesize streams speech for text, usually one chunk per sentence.
	// Breaking out of the range or cancelling ctx stops synthesis; once the
	// stream ends, no further chunk is produced.
	Synthesize(ctx context.Context, text string, language string) iter.Seq2[SpeechChunk, error]
}

// ---------------------------------------------------------------- LLM

// Role is the author of a chat message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message is one chat message sent to the LLM.
type Message struct {
	Role    Role
	Content string
}

// LLMRequest is a chat completion request.
type LLMRequest struct {
	Model     string // empty means the adapter's default for the call
	Messages  []Message
	MaxTokens int
}

// LLM generates text, structured output, and embeddings.
type LLM interface {
	// Stream yields the completion as text deltas, in order.
	Stream(ctx context.Context, req LLMRequest) iter.Seq2[string, error]

	// Structured returns a completion constrained to the given JSON schema.
	// The result is valid JSON for that schema or an error, never partial.
	Structured(ctx context.Context, req LLMRequest, schema []byte) ([]byte, error)

	// Embed returns one vector per input text, in the same order. All vectors
	// have the same dimension.
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// ---------------------------------------------------------------- specs

// SpecRef identifies a spec to load: a file in a PR at a commit, or a local file.
type SpecRef struct {
	Source domain.SourceType
	Path   string // repo path for PRs, filesystem path for local files

	// PR specs only.
	Host   string
	Owner  string
	Repo   string
	Number int
	SHA    string // commit to read the file at (head or base)
}

// Spec is the raw content of a spec.
type Spec struct {
	Ref         SpecRef
	Title       string
	Content     []byte
	ContentHash string // hex SHA-256 of Content
}

// SpecSource loads specs.
type SpecSource interface {
	// Fetch returns the spec at ref. A missing spec returns an error wrapping
	// ErrNotFound.
	Fetch(ctx context.Context, ref SpecRef) (Spec, error)
}

// ---------------------------------------------------------------- storage

// ScoredSegment is a segment returned by a similarity search.
type ScoredSegment struct {
	Segment domain.Segment
	Score   float32 // cosine similarity, higher is closer
}

// ExplanationKey identifies a cached explanation.
type ExplanationKey struct {
	SegmentID string
	Level     int
	Mode      domain.ReadingMode
	Profile   string
}

// Store persists Oracle's data on local disk. Lookups of missing records
// return an error wrapping ErrNotFound.
type Store interface {
	SaveProject(ctx context.Context, p domain.Project) error
	ListProjects(ctx context.Context) ([]domain.Project, error) // ordered by Order, then ID
	DeleteProject(ctx context.Context, id string) error

	// SaveDocument stores a document and replaces its segments and references.
	SaveDocument(ctx context.Context, doc domain.Document, segments []domain.Segment, refs []domain.Reference) error
	GetDocument(ctx context.Context, id string) (domain.Document, error)
	Segments(ctx context.Context, documentID string) ([]domain.Segment, error) // ordered by Order
	References(ctx context.Context, documentID string) ([]domain.Reference, error)
	// DeleteDocument removes a document and everything derived from it:
	// segments, references, embeddings, explanations, PR source, sessions and events.
	DeleteDocument(ctx context.Context, id string) error

	SavePRSource(ctx context.Context, src domain.PRSource) error
	GetPRSource(ctx context.Context, documentID string) (domain.PRSource, error)

	// SaveEmbeddings stores one vector per segment id.
	SaveEmbeddings(ctx context.Context, documentID string, vectors map[string][]float32) error
	// SearchSegments returns the k segments of a document closest to query.
	SearchSegments(ctx context.Context, documentID string, query []float32, k int) ([]ScoredSegment, error)

	SaveExplanation(ctx context.Context, key ExplanationKey, e domain.Explanation) error
	GetExplanation(ctx context.Context, key ExplanationKey) (domain.Explanation, error)

	SaveSession(ctx context.Context, s domain.Session) error
	GetSession(ctx context.Context, id string) (domain.Session, error)
	AppendEvent(ctx context.Context, e domain.Event) error
	Events(ctx context.Context, sessionID string) ([]domain.Event, error) // in append order
}

// ---------------------------------------------------------------- time

// Clock tells the time. Core reads time only through it, so tests control it.
type Clock interface {
	Now() time.Time
	// After returns a channel that receives once d has elapsed.
	After(d time.Duration) <-chan time.Time
}

// ---------------------------------------------------------------- secrets

// Secrets stores credentials in the OS keychain (NFR-07). Implementations
// never write them to files, logs, or environment variables, and never pass
// them on a command line. Get returns ErrNotFound when nothing is stored.
type Secrets interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string) error
	Delete(ctx context.Context, key string) error // nil when nothing was stored
}
