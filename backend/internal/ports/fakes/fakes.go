// Package fakes provides deterministic in-memory implementations of every
// port, for tests. Each fake can add latency, inject errors, and script its
// outputs, and every one honours context cancellation like a real adapter.
package fakes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"iter"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
)

var (
	_ ports.STT        = (*STT)(nil)
	_ ports.TTS        = (*TTS)(nil)
	_ ports.LLM        = (*LLM)(nil)
	_ ports.SpecSource = (*SpecSource)(nil)
	_ ports.Clock      = (*Clock)(nil)
)

// wait blocks for d or until ctx is done.
func wait(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// ---------------------------------------------------------------- STT

// STT returns scripted transcripts in order; once they run out it returns
// Default. Err, when set, is returned instead of a transcript.
type STT struct {
	Delay   time.Duration
	Err     error
	Default ports.Transcript

	mu          sync.Mutex
	transcripts []ports.Transcript
	calls       []ports.Audio
}

// NewSTT returns a fake that yields the given transcripts in order.
func NewSTT(transcripts ...ports.Transcript) *STT {
	return &STT{transcripts: transcripts}
}

// Transcribe implements ports.STT.
func (f *STT) Transcribe(ctx context.Context, audio ports.Audio, language string) (ports.Transcript, error) {
	f.mu.Lock()
	f.calls = append(f.calls, audio)
	f.mu.Unlock()
	if err := wait(ctx, f.Delay); err != nil {
		return ports.Transcript{}, fmt.Errorf("fake stt: %w", err)
	}
	if f.Err != nil {
		return ports.Transcript{}, f.Err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.transcripts) == 0 {
		return f.Default, nil
	}
	t := f.transcripts[0]
	f.transcripts = f.transcripts[1:]
	return t, nil
}

// Calls returns the audio passed to Transcribe, in order.
func (f *STT) Calls() []ports.Audio {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ports.Audio(nil), f.calls...)
}

// ---------------------------------------------------------------- TTS

// TTS emits one chunk per sentence, with silent audio sized by word count and
// evenly spaced word marks. ChunkDelay is waited before each chunk; if
// FailAfter > 0, the stream yields Err after that many chunks.
type TTS struct {
	ChunkDelay   time.Duration
	WordDuration time.Duration // default 300ms
	SampleRate   int           // default 16000
	FailAfter    int
	Err          error

	mu       sync.Mutex
	produced int
}

// Produced returns how many chunks have been yielded across all streams.
func (f *TTS) Produced() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.produced
}

// Synthesize implements ports.TTS.
func (f *TTS) Synthesize(ctx context.Context, text string, language string) iter.Seq2[ports.SpeechChunk, error] {
	wordDur := f.WordDuration
	if wordDur <= 0 {
		wordDur = 300 * time.Millisecond
	}
	rate := f.SampleRate
	if rate <= 0 {
		rate = 16000
	}
	return func(yield func(ports.SpeechChunk, error) bool) {
		for i, sentence := range SplitSentences(text) {
			if f.FailAfter > 0 && i == f.FailAfter {
				err := f.Err
				if err == nil {
					err = fmt.Errorf("fake tts: injected failure")
				}
				yield(ports.SpeechChunk{}, err)
				return
			}
			if err := wait(ctx, f.ChunkDelay); err != nil {
				yield(ports.SpeechChunk{}, fmt.Errorf("fake tts: %w", err))
				return
			}
			words := strings.Fields(sentence)
			marks := make([]domain.WordMark, len(words))
			for j, w := range words {
				marks[j] = domain.WordMark{Word: w, Start: time.Duration(j) * wordDur, End: time.Duration(j+1) * wordDur}
			}
			samples := make([]int16, int(time.Duration(len(words))*wordDur*time.Duration(rate)/time.Second))
			f.mu.Lock()
			f.produced++
			f.mu.Unlock()
			if !yield(ports.SpeechChunk{Audio: ports.Audio{SampleRate: rate, Samples: samples}, Words: marks}, nil) {
				return
			}
		}
	}
}

// SplitSentences splits text on '.', '?' and '!' followed by a space or the
// end of the text. It is deliberately simple; real segmentation lives in core.
func SplitSentences(text string) []string {
	var out []string
	start := 0
	for i := 0; i < len(text); i++ {
		c := text[i]
		if (c == '.' || c == '?' || c == '!') && (i+1 == len(text) || text[i+1] == ' ') {
			if s := strings.TrimSpace(text[start : i+1]); s != "" {
				out = append(out, s)
			}
			start = i + 1
		}
	}
	if s := strings.TrimSpace(text[start:]); s != "" {
		out = append(out, s)
	}
	return out
}

// ---------------------------------------------------------------- LLM

// LLM returns scripted completions in order. Stream yields each completion
// word by word (keeping spaces) with TokenDelay before every token.
// Structured returns scripted JSON in order. Embed returns deterministic
// unit vectors derived from a hash of each text.
type LLM struct {
	TokenDelay time.Duration
	Delay      time.Duration // before Structured and Embed
	Err        error
	Dim        int // embedding dimension, default 8

	mu         sync.Mutex
	streams    []string
	structured [][]byte
	requests   []ports.LLMRequest
}

// NewLLM returns a fake with scripted stream completions.
func NewLLM(completions ...string) *LLM {
	return &LLM{streams: completions}
}

// QueueStructured appends scripted JSON results for Structured.
func (f *LLM) QueueStructured(results ...[]byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.structured = append(f.structured, results...)
}

// Requests returns every request received by Stream and Structured, in order.
func (f *LLM) Requests() []ports.LLMRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ports.LLMRequest(nil), f.requests...)
}

func (f *LLM) record(req ports.LLMRequest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, req)
}

// Stream implements ports.LLM.
func (f *LLM) Stream(ctx context.Context, req ports.LLMRequest) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		f.record(req)
		if f.Err != nil {
			yield("", f.Err)
			return
		}
		f.mu.Lock()
		if len(f.streams) == 0 {
			f.mu.Unlock()
			yield("", fmt.Errorf("fake llm: no scripted completion left"))
			return
		}
		completion := f.streams[0]
		f.streams = f.streams[1:]
		f.mu.Unlock()

		for _, tok := range tokens(completion) {
			if err := wait(ctx, f.TokenDelay); err != nil {
				yield("", fmt.Errorf("fake llm: %w", err))
				return
			}
			if !yield(tok, nil) {
				return
			}
		}
	}
}

// tokens splits s into words, keeping each word's leading space.
func tokens(s string) []string {
	var out []string
	start := 0
	for i := 1; i < len(s); i++ {
		if s[i] == ' ' && s[i-1] != ' ' {
			out = append(out, s[start:i])
			start = i
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// Structured implements ports.LLM.
func (f *LLM) Structured(ctx context.Context, req ports.LLMRequest, schema []byte) ([]byte, error) {
	f.record(req)
	if err := wait(ctx, f.Delay); err != nil {
		return nil, fmt.Errorf("fake llm: %w", err)
	}
	if f.Err != nil {
		return nil, f.Err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.structured) == 0 {
		return nil, fmt.Errorf("fake llm: no scripted structured result left")
	}
	out := f.structured[0]
	f.structured = f.structured[1:]
	return out, nil
}

// Embed implements ports.LLM.
func (f *LLM) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if err := wait(ctx, f.Delay); err != nil {
		return nil, fmt.Errorf("fake llm: %w", err)
	}
	if f.Err != nil {
		return nil, f.Err
	}
	dim := f.Dim
	if dim <= 0 {
		dim = 8
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = HashVector(t, dim)
	}
	return out, nil
}

// HashVector returns a deterministic unit vector for text.
func HashVector(text string, dim int) []float32 {
	v := make([]float32, dim)
	var norm float64
	for i := range v {
		h := sha256.Sum256([]byte(fmt.Sprintf("%d:%s", i, text)))
		x := float64(int(h[0])-128) / 128
		v[i] = float32(x)
		norm += x * x
	}
	if norm == 0 {
		v[0], norm = 1, 1
	}
	n := float32(math.Sqrt(norm))
	for i := range v {
		v[i] /= n
	}
	return v
}

// ---------------------------------------------------------------- specs

// SpecSource serves specs from memory.
type SpecSource struct {
	Delay time.Duration

	mu    sync.Mutex
	specs map[string]ports.Spec
}

// NewSpecSource returns an empty fake spec source.
func NewSpecSource() *SpecSource { return &SpecSource{specs: map[string]ports.Spec{}} }

func specKey(r ports.SpecRef) string {
	return strings.Join([]string{string(r.Source), r.Host, r.Owner, r.Repo, fmt.Sprint(r.Number), r.SHA, r.Path}, "|")
}

// Add registers content for ref and returns the stored spec.
func (f *SpecSource) Add(ref ports.SpecRef, title string, content string) ports.Spec {
	sum := sha256.Sum256([]byte(content))
	s := ports.Spec{Ref: ref, Title: title, Content: []byte(content), ContentHash: hex.EncodeToString(sum[:])}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.specs[specKey(ref)] = s
	return s
}

// Fetch implements ports.SpecSource.
func (f *SpecSource) Fetch(ctx context.Context, ref ports.SpecRef) (ports.Spec, error) {
	if err := wait(ctx, f.Delay); err != nil {
		return ports.Spec{}, fmt.Errorf("fake spec source: %w", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.specs[specKey(ref)]
	if !ok {
		return ports.Spec{}, fmt.Errorf("spec %s: %w", ref.Path, ports.ErrNotFound)
	}
	return s, nil
}

// ---------------------------------------------------------------- clock

// Clock is a manual clock: time moves only when Advance is called.
type Clock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []waiter
}

type waiter struct {
	at time.Time
	ch chan time.Time
}

// NewClock returns a clock set to start.
func NewClock(start time.Time) *Clock { return &Clock{now: start} }

// Now implements ports.Clock.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// After implements ports.Clock. The channel is buffered, so firing never blocks.
func (c *Clock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	at := c.now.Add(d)
	if d <= 0 {
		ch <- c.now
		return ch
	}
	c.waiters = append(c.waiters, waiter{at: at, ch: ch})
	return ch
}

// Advance moves the clock forward and fires every timer that became due.
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	kept := c.waiters[:0]
	for _, w := range c.waiters {
		if !w.at.After(c.now) {
			w.ch <- c.now
			continue
		}
		kept = append(kept, w)
	}
	c.waiters = kept
}
