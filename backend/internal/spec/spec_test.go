package spec

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ariel17/oracle/backend/internal/domain"
)

func TestSplitSentences(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{name: "simple", in: "One. Two! Three?", want: []string{"One.", "Two!", "Three?"}},
		{name: "english abbreviations", in: "Use a key, e.g. the event id. Then ack.", want: []string{"Use a key, e.g. the event id.", "Then ack."}},
		{name: "etc and vs", in: "Kafka vs. RabbitMQ, etc. are options. Pick one.", want: []string{"Kafka vs. RabbitMQ, etc. are options.", "Pick one."}},
		{name: "decimals and versions", in: "It costs 1.5 GB per day in v2.0. Fine.", want: []string{"It costs 1.5 GB per day in v2.0.", "Fine."}},
		{name: "code span", in: "Call `client.Send()` first. Done.", want: []string{"Call `client.Send()` first.", "Done."}},
		{name: "code span with terminator", in: "Run `go test ./... -run X. Y` now. Ok.", want: []string{"Run `go test ./... -run X. Y` now.", "Ok."}},
		{name: "spanish questions", in: "¿Por qué no? Porque sí. ¡Listo!", want: []string{"¿Por qué no?", "Porque sí.", "¡Listo!"}},
		{name: "spanish abbreviations", in: "Lo pidió el Sr. Pérez, p. ej. en la pág. 3. Después seguimos.", want: []string{"Lo pidió el Sr. Pérez, p. ej. en la pág. 3.", "Después seguimos."}},
		{name: "lowercase after period", in: "See fig. two for details. Next.", want: []string{"See fig. two for details.", "Next."}},
		{name: "initials", in: "Written by J. R. Smith. Reviewed later.", want: []string{"Written by J. R. Smith.", "Reviewed later."}},
		{name: "ellipsis and quotes", in: `He said "wait." Then... nothing. Done?!`, want: []string{`He said "wait."`, "Then... nothing.", "Done?!"}},
		{name: "urls", in: "Docs at example.com/a.b are old. Use the new ones.", want: []string{"Docs at example.com/a.b are old.", "Use the new ones."}},
		{name: "no terminator", in: "A heading-like line", want: []string{"A heading-like line"}},
		{name: "empty", in: "   ", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SplitSentences(tt.in); !slices.Equal(got, tt.want) {
				t.Errorf("SplitSentences(%q)\n got %q\nwant %q", tt.in, got, tt.want)
			}
		})
	}
}

func load(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/payments.md")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseRealWorldSpec(t *testing.T) {
	segs := Parse("doc1", load(t))

	type want struct {
		typ       domain.SegmentType
		path      string
		textHas   string
		sentences int
	}
	wants := []want{
		{domain.SegmentParagraph, "Payments events", "This spec defines how payment events flow", 2},
		{domain.SegmentParagraph, "Payments events > Delivery", "Events are delivered at-least-once.", 3},
		{domain.SegmentList, "Payments events > Delivery", "Producers publish to `payments.v2`.", 4},
		{domain.SegmentTable, "Payments events > Delivery", "| amount | decimal | In minor units |", 1},
		{domain.SegmentCode, "Payments events > Delivery", "if seen(e.ID) { return nil }", 1},
		{domain.SegmentQuote, "Payments events > Delivery", "Exactly-once was discussed and discarded.", 2},
		{domain.SegmentParagraph, "Payments events > Seguridad", "¿Por qué firmamos los eventos?", 3},
		{domain.SegmentParagraph, "Alternate heading", "Plain text under a setext heading.", 1},
		{domain.SegmentList, "Alternate heading", "First step.", 2},
	}
	if len(segs) != len(wants) {
		for _, s := range segs {
			t.Logf("%s %q %q", s.Type, strings.Join(s.SectionPath, " > "), s.Text)
		}
		t.Fatalf("got %d segments, want %d", len(segs), len(wants))
	}
	for i, w := range wants {
		s := segs[i]
		path := strings.Join(s.SectionPath, " > ")
		if s.Type != w.typ || path != w.path || !strings.Contains(s.Text, w.textHas) || len(s.Sentences) != w.sentences {
			t.Errorf("segment %d = %s %q %q (%d sentences: %q)\nwant %s %q containing %q (%d sentences)",
				i, s.Type, path, s.Text, len(s.Sentences), s.Sentences, w.typ, w.path, w.textHas, w.sentences)
		}
		if s.DocumentID != "doc1" || s.Order != i+1 || !strings.HasPrefix(s.ID, "seg-") {
			t.Errorf("segment %d metadata = %+v", i, s)
		}
	}

	// Specific details worth pinning down.
	list := segs[2]
	if list.Sentences[1] != "Consumers ack after commit. If the commit fails, they nack and retry." || list.Sentences[2] != "Retries use exponential backoff." {
		t.Errorf("continuation lines should fold into their item and nested items stay separate: %q", list.Sentences)
	}
	for _, s := range segs {
		if strings.Contains(s.Text, "reviewers") || strings.Contains(s.Text, "status: draft") {
			t.Errorf("comment or front matter leaked into %q", s.Text)
		}
	}
	if strings.Contains(segs[3].Text, "---") {
		t.Errorf("table separator row kept: %q", segs[3].Text)
	}
}

func TestIDsStableWhenOtherSectionsChange(t *testing.T) {
	orig := Parse("d", load(t))
	edited := strings.Replace(string(load(t)), "La firma usa HMAC-SHA256", "La firma usa Ed25519", 1)
	edited = strings.Replace(edited, "It replaces the nightly batch.", "It replaces the nightly batch and the cron.", 1)
	changed := Parse("d", []byte(edited))

	if len(orig) != len(changed) {
		t.Fatalf("segment count changed: %d → %d", len(orig), len(changed))
	}
	for i := range orig {
		touched := i == 0 || i == 6
		same := orig[i].ID == changed[i].ID
		if touched && same {
			t.Errorf("segment %d text changed but id stayed %s", i, orig[i].ID)
		}
		if !touched && !same {
			t.Errorf("segment %d is unchanged but id moved %s → %s", i, orig[i].ID, changed[i].ID)
		}
	}
}

func TestIDsIgnoreWhitespaceAndAreUnique(t *testing.T) {
	a := Parse("d", []byte("# A\n\nSame text.\n\nSame text.\n"))
	b := Parse("d", []byte("# A\n\nSame   text.\n\nSame text.\n"))
	if a[0].ID != b[0].ID {
		t.Errorf("whitespace changed the id: %s vs %s", a[0].ID, b[0].ID)
	}
	if a[0].ID == a[1].ID || a[1].ID != a[0].ID+"-2" {
		t.Errorf("duplicate paragraphs got ids %s and %s", a[0].ID, a[1].ID)
	}
	other := Parse("d", []byte("# B\n\nSame text.\n"))
	if other[0].ID == a[0].ID {
		t.Error("same text under another section should get another id")
	}
}

func TestParseEdgeCases(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want int
	}{
		{name: "empty", in: "", want: 0},
		{name: "only front matter", in: "---\na: b\n---\n", want: 0},
		{name: "unclosed fence takes the rest", in: "```\ncode\nmore", want: 1},
		{name: "heading only", in: "# Title\n", want: 0},
		{name: "crlf line endings", in: "# T\r\n\r\nOne.\r\nTwo.\r\n", want: 1},
		{name: "unclosed front matter is content", in: "---\nnot closed\n", want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Parse("d", []byte(tt.in)); len(got) != tt.want {
				t.Errorf("got %d segments %+v, want %d", len(got), got, tt.want)
			}
		})
	}
}
