package spec

import (
	"strings"
	"testing"

	"github.com/ariel17/oracle/backend/internal/domain"
)

const baseSpec = `# Webhooks

## Entrega

Los webhooks se reintentan cinco veces con backoff exponencial.

Cada entrega lleva un identificador único para deduplicar.

## Seguridad

Cada entrega se firma con HMAC usando una clave por cliente.

Las claves se rotan cada noventa días.
`

func statuses(r DiffResult) map[string]domain.ChangeStatus {
	out := map[string]domain.ChangeStatus{}
	for _, s := range r.Segments {
		out[s.Text] = s.Change
	}
	return out
}

func TestDiffRevisions(t *testing.T) {
	tests := []struct {
		name        string
		head        string
		want        map[string]domain.ChangeStatus // by head text; others unchanged
		wantRemoved int
	}{
		{
			name: "identical",
			head: baseSpec,
		},
		{
			name: "paragraph moved without edits",
			head: strings.Replace(strings.Replace(baseSpec,
				"Las claves se rotan cada noventa días.\n", "", 1),
				"## Entrega\n", "## Entrega\n\nLas claves se rotan cada noventa días.\n", 1),
		},
		{
			name: "one-word edit",
			head: strings.Replace(baseSpec, "cinco veces", "siete veces", 1),
			want: map[string]domain.ChangeStatus{"Los webhooks se reintentan siete veces con backoff exponencial.": domain.ChangeModified},
		},
		{
			name: "new paragraph",
			head: baseSpec + "\nLos eventos se retienen treinta días para auditoría.\n",
			want: map[string]domain.ChangeStatus{"Los eventos se retienen treinta días para auditoría.": domain.ChangeNew},
		},
		{
			name:        "paragraph removed",
			head:        strings.Replace(baseSpec, "Cada entrega lleva un identificador único para deduplicar.\n", "", 1),
			wantRemoved: 1,
		},
		{
			name:        "paragraph rewritten from scratch is new, and the old one removed",
			head:        strings.Replace(baseSpec, "Las claves se rotan cada noventa días.", "Usamos mTLS entre servicios internos.", 1),
			want:        map[string]domain.ChangeStatus{"Usamos mTLS entre servicios internos.": domain.ChangeNew},
			wantRemoved: 1,
		},
		{
			name: "edited and moved to another section",
			head: strings.Replace(strings.Replace(baseSpec,
				"Las claves se rotan cada noventa días.\n", "", 1),
				"## Entrega\n", "## Entrega\n\nLas claves se rotan cada treinta días.\n", 1),
			want: map[string]domain.ChangeStatus{"Las claves se rotan cada treinta días.": domain.ChangeModified},
		},
	}
	base := Parse("doc", []byte(baseSpec))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := Diff(base, Parse("doc", []byte(tt.head)))
			got := statuses(r)
			for text, st := range got {
				want, ok := tt.want[text]
				if !ok {
					want = domain.ChangeUnchanged
				}
				if st != want {
					t.Errorf("%q: %s, want %s", text, st, want)
				}
			}
			for text := range tt.want {
				if _, ok := got[text]; !ok {
					t.Errorf("head segment %q not found", text)
				}
			}
			if len(r.Removed) != tt.wantRemoved {
				t.Errorf("removed = %d, want %d", len(r.Removed), tt.wantRemoved)
			}
			for _, s := range r.Segments {
				_, hasPrev := r.Previous[s.ID]
				if hasPrev != (s.Change == domain.ChangeModified) {
					t.Errorf("%q: previous text present = %v for %s", s.Text, hasPrev, s.Change)
				}
			}
		})
	}
}

func TestDiffKeepsHeadOrderAndDuplicates(t *testing.T) {
	base := []domain.Segment{{ID: "a", Text: "Igual."}, {ID: "b", Text: "Igual."}}
	head := []domain.Segment{{ID: "a", Text: "Igual."}, {ID: "b", Text: "Igual."}, {ID: "c", Text: "Igual."}}
	r := Diff(base, head)
	want := []domain.ChangeStatus{domain.ChangeUnchanged, domain.ChangeUnchanged, domain.ChangeNew}
	for i, s := range r.Segments {
		if s.ID != head[i].ID || s.Change != want[i] {
			t.Errorf("segment %d = %s %s, want %s %s", i, s.ID, s.Change, head[i].ID, want[i])
		}
	}
}

func TestDiffMatchesOnlySameType(t *testing.T) {
	base := []domain.Segment{{ID: "t", Type: domain.SegmentTable, Text: "a b c d"}}
	head := []domain.Segment{{ID: "p", Type: domain.SegmentParagraph, Text: "a b c d e"}}
	if r := Diff(base, head); r.Segments[0].Change != domain.ChangeNew || len(r.Removed) != 1 {
		t.Errorf("a paragraph matched a table: %+v", r)
	}
}
