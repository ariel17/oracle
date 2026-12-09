package fakes

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ariel17/oracle/backend/internal/domain"
	"github.com/ariel17/oracle/backend/internal/ports"
	"github.com/ariel17/oracle/backend/internal/ports/storetest"
)

func cancelled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// cancelAfter returns a context cancelled after d.
func cancelAfter(t *testing.T, d time.Duration) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

func TestStoreContract(t *testing.T) {
	storetest.Run(t, func(*testing.T) ports.Store { return NewStore() })
}

func TestSTT(t *testing.T) {
	f := NewSTT(ports.Transcript{Text: "por qué", Language: "es"})
	f.Default = ports.Transcript{Text: "ajá"}
	audio := ports.Audio{SampleRate: 16000, Samples: make([]int16, 16000)}

	got, err := f.Transcribe(context.Background(), audio, "es")
	if err != nil || got.Text != "por qué" {
		t.Fatalf("first = %+v, %v", got, err)
	}
	got, err = f.Transcribe(context.Background(), audio, "es")
	if err != nil || got.Text != "ajá" {
		t.Fatalf("after script = %+v, %v; want default", got, err)
	}
	if n := len(f.Calls()); n != 2 || f.Calls()[0].Duration() != time.Second {
		t.Fatalf("calls = %d", n)
	}

	f.Err = errors.New("boom")
	if _, err := f.Transcribe(context.Background(), audio, "es"); err == nil {
		t.Fatal("want injected error")
	}
}

func TestSTTCancellation(t *testing.T) {
	f := NewSTT(ports.Transcript{Text: "x"})
	f.Delay = time.Hour
	start := time.Now()
	_, err := f.Transcribe(cancelAfter(t, 20*time.Millisecond), ports.Audio{}, "es")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("Transcribe did not return promptly on cancellation")
	}
}

func TestTTSChunksAndWordMarks(t *testing.T) {
	f := &TTS{WordDuration: 100 * time.Millisecond, SampleRate: 1000}
	var chunks []ports.SpeechChunk
	for c, err := range f.Synthesize(context.Background(), "Uno dos tres. Cuatro cinco?", "es") {
		if err != nil {
			t.Fatal(err)
		}
		chunks = append(chunks, c)
	}
	if len(chunks) != 2 {
		t.Fatalf("chunks = %d, want 2", len(chunks))
	}
	if len(chunks[0].Words) != 3 || chunks[0].Words[2].Word != "tres." || chunks[0].Words[2].Start != 200*time.Millisecond {
		t.Fatalf("word marks = %+v", chunks[0].Words)
	}
	if got := chunks[0].Audio.Duration(); got != 300*time.Millisecond {
		t.Fatalf("audio duration = %v, want 300ms", got)
	}
}

func TestTTSStopsWhenCallerBreaks(t *testing.T) {
	f := &TTS{}
	for range f.Synthesize(context.Background(), "Uno. Dos. Tres.", "es") {
		break
	}
	if f.Produced() != 1 {
		t.Fatalf("produced %d chunks after break, want 1", f.Produced())
	}
}

func TestTTSCancellation(t *testing.T) {
	f := &TTS{ChunkDelay: 30 * time.Millisecond}
	ctx := cancelAfter(t, 45*time.Millisecond)
	var got int
	var gotErr error
	for _, err := range f.Synthesize(ctx, "Uno. Dos. Tres. Cuatro. Cinco.", "es") {
		if err != nil {
			gotErr = err
			break
		}
		got++
	}
	if !errors.Is(gotErr, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", gotErr)
	}
	if got != 1 || f.Produced() != 1 {
		t.Fatalf("yielded %d / produced %d chunks, want 1: nothing may be produced after cancel", got, f.Produced())
	}
}

func TestTTSInjectedFailure(t *testing.T) {
	f := &TTS{FailAfter: 1}
	var n int
	var gotErr error
	for _, err := range f.Synthesize(context.Background(), "Uno. Dos.", "es") {
		if err != nil {
			gotErr = err
			continue
		}
		n++
	}
	if n != 1 || gotErr == nil {
		t.Fatalf("chunks = %d, err = %v; want 1 chunk then an error", n, gotErr)
	}
}

func TestLLMStream(t *testing.T) {
	f := NewLLM("El spec lo justifica  en la sección 3.")
	var b strings.Builder
	var n int
	for tok, err := range f.Stream(context.Background(), ports.LLMRequest{Model: "m"}) {
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString(tok)
		n++
	}
	if b.String() != "El spec lo justifica  en la sección 3." || n != 8 {
		t.Fatalf("stream = %q in %d tokens", b.String(), n)
	}
	if reqs := f.Requests(); len(reqs) != 1 || reqs[0].Model != "m" {
		t.Fatalf("requests = %+v", reqs)
	}
	for _, err := range f.Stream(context.Background(), ports.LLMRequest{}) {
		if err == nil {
			t.Fatal("want error when no completion is left")
		}
	}
}

func TestLLMStreamCancellation(t *testing.T) {
	f := NewLLM("a b c d e f g h")
	f.TokenDelay = 20 * time.Millisecond
	var toks int
	var gotErr error
	for tok, err := range f.Stream(cancelAfter(t, 50*time.Millisecond), ports.LLMRequest{}) {
		if err != nil {
			gotErr = err
			continue
		}
		_ = tok
		toks++
	}
	if !errors.Is(gotErr, context.DeadlineExceeded) || toks >= 8 {
		t.Fatalf("got %d tokens, err %v; want early stop with deadline exceeded", toks, gotErr)
	}
}

func TestLLMStructuredAndEmbed(t *testing.T) {
	f := NewLLM()
	f.QueueStructured([]byte(`{"claim":"x"}`))
	out, err := f.Structured(context.Background(), ports.LLMRequest{}, []byte(`{}`))
	if err != nil || string(out) != `{"claim":"x"}` {
		t.Fatalf("structured = %s, %v", out, err)
	}
	if _, err := f.Structured(context.Background(), ports.LLMRequest{}, nil); err == nil {
		t.Fatal("want error when nothing is queued")
	}

	vecs, err := f.Embed(context.Background(), []string{"a", "b", "a"})
	if err != nil || len(vecs) != 3 || len(vecs[0]) != 8 {
		t.Fatalf("embed = %v, %v", vecs, err)
	}
	for i := range vecs[0] {
		if vecs[0][i] != vecs[2][i] {
			t.Fatal("embeddings are not deterministic")
		}
	}
	if cosine(vecs[0], vecs[0]) < 0.999 {
		t.Fatal("embeddings are not unit vectors")
	}
}

func TestLLMCancellation(t *testing.T) {
	f := NewLLM()
	f.QueueStructured([]byte(`{}`))
	if _, err := f.Structured(cancelled(), ports.LLMRequest{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Structured err = %v", err)
	}
	if _, err := f.Embed(cancelled(), []string{"a"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Embed err = %v", err)
	}
	f2 := NewLLM("a b")
	for _, err := range f2.Stream(cancelled(), ports.LLMRequest{}) {
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Stream err = %v", err)
		}
	}
}

func TestSpecSource(t *testing.T) {
	f := NewSpecSource()
	ref := ports.SpecRef{Source: domain.SourcePR, Owner: "o", Repo: "r", Number: 3, SHA: "h", Path: "docs/spec.md"}
	added := f.Add(ref, "Spec", "# Spec\n")
	got, err := f.Fetch(context.Background(), ref)
	if err != nil || string(got.Content) != "# Spec\n" || got.ContentHash != added.ContentHash || len(got.ContentHash) != 64 {
		t.Fatalf("fetch = %+v, %v", got, err)
	}
	other := ref
	other.SHA = "base"
	if _, err := f.Fetch(context.Background(), other); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("missing spec err = %v", err)
	}
	if _, err := f.Fetch(cancelled(), ref); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled fetch err = %v", err)
	}
}

func TestClock(t *testing.T) {
	start := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	c := NewClock(start)
	soon := c.After(time.Second)
	later := c.After(time.Minute)
	select {
	case <-c.After(0):
	default:
		t.Fatal("After(0) should fire immediately")
	}

	c.Advance(time.Second)
	select {
	case got := <-soon:
		if !got.Equal(start.Add(time.Second)) {
			t.Fatalf("fired at %v", got)
		}
	default:
		t.Fatal("timer due at 1s did not fire")
	}
	select {
	case <-later:
		t.Fatal("timer due at 1m fired early")
	default:
	}
	c.Advance(time.Minute)
	select {
	case <-later:
	default:
		t.Fatal("timer due at 1m did not fire")
	}
	if !c.Now().Equal(start.Add(61 * time.Second)) {
		t.Fatalf("Now = %v", c.Now())
	}
}

func TestSplitSentences(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"Uno. Dos? Tres!", []string{"Uno.", "Dos?", "Tres!"}},
		{"Sin punto final", []string{"Sin punto final"}},
		{"Versión 1.2 sale hoy. Listo.", []string{"Versión 1.2 sale hoy.", "Listo."}},
		{"  ", nil},
	}
	for _, tt := range tests {
		got := SplitSentences(tt.in)
		if strings.Join(got, "|") != strings.Join(tt.want, "|") {
			t.Errorf("SplitSentences(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
