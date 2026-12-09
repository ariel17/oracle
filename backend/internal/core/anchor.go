package core

import (
	"strings"
	"unicode"

	"github.com/ariel17/oracle/backend/internal/domain"
)

// Anchoring rules (inception §8.2, #26):
//
//  1. The anchor is the sentence that was playing when the user cut in.
//  2. If the cut came within the first anchorGraceWords words of a sentence,
//     the user was reacting to the previous one, so that is the anchor.
//  3. If the question names a concept that the anchor sentence doesn't
//     mention, the concept is searched in the current segment and the
//     anchorLookback segments before it, and the best match becomes the anchor.

const (
	anchorGraceWords = 3
	anchorLookback   = 3
)

// cutAnchor applies rules 1 and 2 to the playback position at the cut.
func cutAnchor(pos domain.Cursor) int {
	if pos.Word < anchorGraceWords && pos.Sentence > 0 {
		return pos.Sentence - 1
	}
	return pos.Sentence
}

// anchor is a sentence a question refers to.
type anchor struct {
	cursor domain.Cursor
	text   string
}

// conceptAnchor applies rule 3. current is the rule 1–2 anchor; segs and
// segIndex locate the walkthrough. It returns current when the question
// names no concept, when current already mentions it, or when nothing in
// the lookback window matches better.
func conceptAnchor(question string, current anchor, segs []domain.Segment, segIndex int) anchor {
	terms := conceptTerms(question)
	if len(terms) == 0 {
		return current
	}
	best, bestScore := current, score(terms, current.text)
	if bestScore == len(terms) {
		return current // the anchor sentence already covers every concept
	}
	// Walk back from the current segment so that, on a tie, the closest wins.
	for i := segIndex; i >= 0 && i >= segIndex-anchorLookback; i-- {
		for j, s := range sentencesOf(segs[i]) {
			if sc := score(terms, s); sc > bestScore {
				best = anchor{cursor: domain.Cursor{SegmentID: segs[i].ID, Sentence: j}, text: s}
				bestScore = sc
			}
		}
	}
	return best
}

// score counts how many terms appear in text, matching word stems so that
// "brokers" finds "broker" and "idempotencia" finds "idempotente".
func score(terms []string, text string) int {
	words := words(text)
	n := 0
	for _, t := range terms {
		for _, w := range words {
			if sameStem(t, w) {
				n++
				break
			}
		}
	}
	return n
}

func sameStem(a, b string) bool {
	k := max(4, min(len(a), len(b))-2)
	if len(a) < k || len(b) < k {
		return a == b
	}
	return a[:k] == b[:k]
}

// conceptTerms extracts the content words of a question: four letters or
// more and not a stop word, in Spanish or English.
func conceptTerms(question string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range words(question) {
		if len([]rune(w)) < 4 || stopWords[w] || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	return out
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_'
	})
}

// stopWords holds frequent words that never name a concept in a question.
var stopWords = map[string]bool{
	// Spanish
	"porque": true, "para": true, "esto": true, "esta": true, "este": true, "eso": true, "esos": true,
	"como": true, "cómo": true, "cuál": true, "cual": true, "cuáles": true, "dónde": true, "donde": true,
	"cuándo": true, "cuando": true, "sobre": true, "entre": true, "pero": true, "también": true,
	"tiene": true, "tienen": true, "hace": true, "hacen": true, "puede": true, "pueden": true,
	"significa": true, "quiere": true, "decir": true, "dame": true, "ejemplo": true, "explicá": true,
	"explica": true, "explicame": true, "explicáme": true, "acá": true, "aquí": true, "eso?": true,
	"usar": true, "usan": true, "usa": true, "otra": true, "otro": true, "otras": true, "otros": true,
	"opciones": true, "había": true, "habia": true, "sería": true, "seria": true, "entonces": true,
	"simple": true, "simplificá": true, "repetí": true, "seguí": true, "mismo": true, "misma": true,
	// English
	"what": true, "when": true, "where": true, "which": true, "does": true, "this": true, "that": true,
	"these": true, "those": true, "with": true, "from": true, "about": true, "mean": true, "means": true,
	"give": true, "example": true, "explain": true, "there": true, "their": true, "they": true,
	"have": true, "would": true, "could": true, "should": true, "other": true, "options": true,
	"instead": true, "here": true, "just": true, "like": true, "simpler": true, "again": true,
}
