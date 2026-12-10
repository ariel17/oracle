package spec

import (
	"strings"
	"unicode"

	"github.com/ariel17/oracle/backend/internal/domain"
)

// DiffResult is the paragraph-level diff between two revisions of a spec
// (FR-14, inception §6.3).
type DiffResult struct {
	// Segments are the head segments in reading order, each with its Change
	// set to new, modified, or unchanged.
	Segments []domain.Segment
	// Previous maps a modified head segment's id to the base text it
	// replaced.
	Previous map[string]string
	// Removed are base segments with no counterpart in head.
	Removed []domain.Segment
}

// similarEnough is the minimum word similarity for a head segment to count
// as an edit of a base segment rather than a new one.
const similarEnough = 0.5

// Diff aligns head against base. A segment whose text is unchanged is
// unchanged wherever it moved. The rest are paired greedily with the most
// similar unmatched base segment of the same type, preferring the same
// section; a pair at or above similarEnough is modified, anything else new.
func Diff(base, head []domain.Segment) DiffResult {
	res := DiffResult{Previous: map[string]string{}}
	unmatched := map[int]bool{}
	byText := map[string][]int{}
	for i, s := range base {
		unmatched[i] = true
		k := textKey(s.Text)
		byText[k] = append(byText[k], i)
	}

	// Pass 1: exact text matches, moved or not.
	exact := make([]bool, len(head))
	for i, s := range head {
		k := textKey(s.Text)
		if idx := byText[k]; len(idx) > 0 {
			delete(unmatched, idx[0])
			byText[k] = idx[1:]
			exact[i] = true
		}
	}

	// Pass 2: best similar match for the rest.
	for i, s := range head {
		s.Change = domain.ChangeUnchanged
		if !exact[i] {
			s.Change = domain.ChangeNew
			best, bestScore := -1, 0.0
			for j := range base {
				if !unmatched[j] || base[j].Type != s.Type {
					continue
				}
				score := similarity(base[j].Text, s.Text)
				if sameSection(base[j], s) {
					score += 0.05 // tie-break toward the same section
				}
				if score > bestScore {
					best, bestScore = j, score
				}
			}
			if best >= 0 && bestScore >= similarEnough {
				delete(unmatched, best)
				s.Change = domain.ChangeModified
				res.Previous[s.ID] = base[best].Text
			}
		}
		res.Segments = append(res.Segments, s)
	}

	for i, s := range base {
		if unmatched[i] {
			res.Removed = append(res.Removed, s)
		}
	}
	return res
}

func textKey(s string) string { return strings.Join(strings.Fields(s), " ") }

func sameSection(a, b domain.Segment) bool {
	return strings.Join(a.SectionPath, "\x00") == strings.Join(b.SectionPath, "\x00")
}

// similarity is the Dice coefficient over word multisets, case- and
// punctuation-insensitive.
func similarity(a, b string) float64 {
	wa, wb := words(a), words(b)
	if len(wa) == 0 && len(wb) == 0 {
		return 1
	}
	counts := map[string]int{}
	for _, w := range wa {
		counts[w]++
	}
	common := 0
	for _, w := range wb {
		if counts[w] > 0 {
			counts[w]--
			common++
		}
	}
	return 2 * float64(common) / float64(len(wa)+len(wb))
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}
