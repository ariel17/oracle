package core

import (
	"slices"
	"testing"

	"github.com/ariel17/oracle/backend/internal/domain"
)

func TestCutAnchor(t *testing.T) {
	tests := []struct {
		name string
		pos  domain.Cursor
		want int
	}{
		{name: "mid sentence", pos: domain.Cursor{Sentence: 2, Word: 5}, want: 2},
		{name: "first words go to previous sentence", pos: domain.Cursor{Sentence: 2, Word: 2}, want: 1},
		{name: "third word stays", pos: domain.Cursor{Sentence: 2, Word: 3}, want: 2},
		{name: "first sentence has no previous", pos: domain.Cursor{Sentence: 0, Word: 0}, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cutAnchor(tt.pos); got != tt.want {
				t.Errorf("cutAnchor(%+v) = %d, want %d", tt.pos, got, tt.want)
			}
		})
	}
}

func TestConceptTerms(t *testing.T) {
	tests := []struct {
		q    string
		want []string
	}{
		{q: "¿Por qué Kafka?", want: []string{"kafka"}},
		{q: "¿Qué es la idempotencia acá?", want: []string{"idempotencia"}},
		{q: "Why not exactly-once delivery?", want: []string{"exactly-once", "delivery"}},
		{q: "¿por qué?", want: nil},
		{q: "dame un ejemplo", want: nil},
		{q: "what does this mean", want: nil},
	}
	for _, tt := range tests {
		if got := conceptTerms(tt.q); !slices.Equal(got, tt.want) {
			t.Errorf("conceptTerms(%q) = %q, want %q", tt.q, got, tt.want)
		}
	}
}

func TestConceptAnchor(t *testing.T) {
	segs := []domain.Segment{
		{ID: "s0", Sentences: []string{"Old context about billing."}},
		{ID: "s1", Sentences: []string{"Events go through Kafka.", "Retention is seven days."}},
		{ID: "s2", Sentences: []string{"Consumers are idempotent.", "They store the event id."}},
		{ID: "s3", Sentences: []string{"The broker partitions by account.", "Ordering holds per account."}},
		{ID: "s4", Sentences: []string{"Dead letters go to a separate queue.", "An operator reviews them daily."}},
	}
	current := anchor{cursor: domain.Cursor{SegmentID: "s4", Sentence: 1}, text: "An operator reviews them daily."}

	tests := []struct {
		name     string
		question string
		segIndex int
		want     domain.Cursor
	}{
		{name: "no concept keeps the cut anchor", question: "¿Por qué?", segIndex: 4, want: current.cursor},
		{name: "concept in the cut sentence keeps it", question: "¿Por qué un operator?", segIndex: 4, want: current.cursor},
		{name: "concept in an earlier segment", question: "¿Por qué idempotentes?", segIndex: 4, want: domain.Cursor{SegmentID: "s2", Sentence: 0}},
		{name: "stem match across plural", question: "why brokers?", segIndex: 4, want: domain.Cursor{SegmentID: "s3", Sentence: 0}},
		{name: "concept in the current segment", question: "¿Qué son las dead letters?", segIndex: 4, want: domain.Cursor{SegmentID: "s4", Sentence: 0}},
		{name: "beyond the lookback window is ignored", question: "¿Por qué billing?", segIndex: 4, want: current.cursor},
		{name: "unknown concept keeps the cut anchor", question: "¿Y Postgres?", segIndex: 4, want: current.cursor},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := conceptAnchor(tt.question, current, segs, tt.segIndex)
			if got.cursor != tt.want {
				t.Errorf("anchor = %+v (%q), want %+v", got.cursor, got.text, tt.want)
			}
		})
	}
}

// TestQuestionAnchoringInSession runs the rules through the orchestrator.
func TestQuestionAnchoringInSession(t *testing.T) {
	segs := []domain.Segment{
		{ID: "s1", Sentences: []string{"Events go through Kafka."}},
		{ID: "s2", Sentences: []string{"Consumers are idempotent.", "They ack after commit."}},
	}
	h := start(t, Config{Segments: segs, Mode: domain.ModeReadAndExplain}, &speaker{}, &explainer{})
	h.waitState(StateWindow, "s1")
	h.clock.Advance(1500 * 1e6)
	h.sp.mu.Lock()
	h.sp.block = true
	h.sp.mu.Unlock()
	h.waitState(StateReading, "s2")
	h.waitSpeaking(h.calls())

	// Cut at the second word of the second sentence: the anchor is the first.
	h.voice(domain.Cursor{SegmentID: "s2", Sentence: 1, Word: 1})
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentWhy, Text: "¿por qué?"})
	h.waitState(StateAnswering, "")
	h.waitSpeaking(h.calls())
	last := h.ex.requests()[len(h.ex.requests())-1]
	if last.AnchorText != "Consumers are idempotent." {
		t.Fatalf("anchor text = %q, want the previous sentence", last.AnchorText)
	}

	// A question naming Kafka anchors back to the first segment.
	h.voice(domain.Cursor{})
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentQuestion, Text: "¿Y por qué Kafka?"})
	h.waitState(StateAnswering, "")
	h.waitSpeaking(h.calls())
	last = h.ex.requests()[len(h.ex.requests())-1]
	if last.Anchor.SegmentID != "s1" || last.AnchorText != "Events go through Kafka." {
		t.Fatalf("anchor = %+v %q, want s1's Kafka sentence", last.Anchor, last.AnchorText)
	}
}

// TestResumeAfterResumeUsesAbsolutePositions is the regression test for
// positions being relative to the resumed playback.
func TestResumeAfterResumeUsesAbsolutePositions(t *testing.T) {
	h := start(t, Config{Mode: domain.ModeReadAndExplain}, &speaker{block: true}, &explainer{})
	h.waitState(StateReading, "s1")
	h.waitSpeaking(1)

	h.voice(domain.Cursor{SegmentID: "s1", Sentence: 1, Word: 5}) // cut in "One b."
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentNoise})
	h.waitState(StateReading, "s1")
	h.waitSpeaking(2) // now playing ["One b.", "One c."]

	h.voice(domain.Cursor{SegmentID: "s1", Sentence: 1, Word: 5}) // second of these: "One c."
	h.waitState(StateListening, "")
	h.intent(Intent{Kind: IntentNoise})
	h.waitState(StateReading, "s1")
	h.waitSpeaking(3)
	if got := h.sp.last(); !slices.Equal(got, []string{"One c."}) {
		t.Fatalf("second resume played %q, want [One c.]", got)
	}
}
