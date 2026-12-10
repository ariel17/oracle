// Package speech holds engine-agnostic helpers for spoken output. TTS engines
// don't report word timings (decision 0005), so Marks estimates them for a
// synthesized sentence: sentence boundaries are exact because Oracle
// synthesizes one sentence per call, and words are placed by their share of
// the sentence's syllables over the voiced part of the audio.
package speech

import (
	"math"
	"strings"
	"unicode"
)

// WordMark is where a word starts in a sentence's audio.
type WordMark struct {
	Word    string `json:"word"`
	StartMs int    `json:"startMs"`
}

// silenceDb is the level below which leading and trailing audio counts as
// silence.
const silenceDb = -45.0

// Marks estimates the start of each word of sentence in pcm (16-bit mono at
// rate Hz).
func Marks(sentence string, pcm []int16, rate int) []WordMark {
	words := strings.Fields(sentence)
	if len(words) == 0 || rate <= 0 {
		return nil
	}
	start, end := voicedSpan(pcm, rate)
	if end <= start {
		start, end = 0, len(pcm)
	}
	weights := make([]float64, len(words))
	total := 0.0
	for i, w := range words {
		weights[i] = float64(syllables(w)) + pauseWeight(w)
		total += weights[i]
	}
	span := float64(end - start)
	marks := make([]WordMark, len(words))
	acc := 0.0
	for i, w := range words {
		at := float64(start) + span*acc/total
		marks[i] = WordMark{Word: w, StartMs: int(math.Round(at * 1000 / float64(rate)))}
		acc += weights[i]
	}
	return marks
}

// WordAt returns the index of the word playing at ms, given marks.
func WordAt(marks []WordMark, ms int) int {
	idx := 0
	for i, m := range marks {
		if m.StartMs <= ms {
			idx = i
		}
	}
	return idx
}

// syllables counts vowel groups, the usual approximation for Spanish, with
// two strong vowels in a row (poeta, leer) split as a hiatus. Prefix hiatus
// like re-in is missed; the estimate only needs to be close. A word with no
// vowels counts as one.
func syllables(word string) int {
	n, prev := 0, rune(0)
	for _, r := range strings.ToLower(word) {
		switch {
		case !isVowel(r):
			prev = 0
			continue
		case prev == 0, isStrong(r) && isStrong(prev):
			n++
		}
		prev = r
	}
	return max(n, 1)
}

func isStrong(r rune) bool {
	switch r {
	case 'a', 'e', 'o', 'á', 'é', 'ó', 'í', 'ú':
		return true
	}
	return false
}

func isVowel(r rune) bool {
	switch unicode.ToLower(r) {
	case 'a', 'e', 'i', 'o', 'u', 'á', 'é', 'í', 'ó', 'ú', 'ü', 'y':
		return true
	}
	return false
}

// pauseWeight adds the short pause speech engines put after commas and
// sentence-internal punctuation, in syllables.
func pauseWeight(word string) float64 {
	switch {
	case strings.HasSuffix(word, ","), strings.HasSuffix(word, ";"), strings.HasSuffix(word, ":"):
		return 1.5
	default:
		return 0
	}
}

// voicedSpan returns the first and last sample above silenceDb, scanning in
// 10 ms windows.
func voicedSpan(pcm []int16, rate int) (int, int) {
	win := max(rate/100, 1)
	loud := func(i int) bool {
		end := min(i+win, len(pcm))
		var sum float64
		for _, s := range pcm[i:end] {
			v := float64(s) / 32768
			sum += v * v
		}
		if end == i {
			return false
		}
		return 10*math.Log10(sum/float64(end-i)+1e-12) > silenceDb
	}
	start := -1
	for i := 0; i < len(pcm); i += win {
		if loud(i) {
			start = i
			break
		}
	}
	if start < 0 {
		return 0, 0
	}
	end := len(pcm)
	for i := (len(pcm) - 1) / win * win; i >= start; i -= win {
		if loud(i) {
			end = min(i+win, len(pcm))
			break
		}
	}
	return start, end
}
