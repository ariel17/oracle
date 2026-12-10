package spec

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// abbreviations that end with a period but don't end a sentence, in Spanish
// and English, lowercased and without the final period.
var abbreviations = map[string]bool{
	"e.g": true, "i.e": true, "etc": true, "vs": true, "approx": true, "cf": true,
	"mr": true, "mrs": true, "ms": true, "dr": true, "prof": true, "inc": true, "ltd": true, "no": true,
	"fig": true, "eq": true, "sec": true, "ch": true, "vol": true, "p": true, "pp": true,
	"sr": true, "sra": true, "srta": true, "dra": true, "ej": true, "p. ej": true, "aprox": true,
	"pág": true, "págs": true, "núm": true, "cap": true, "art": true, "ud": true, "uds": true, "vs.": true,
}

// SplitSentences splits text into sentences on '.', '?', '!' and '…'.
// It does not split inside code spans (`a.b()`), on decimals (1.5, v2.0),
// on known abbreviations (e.g., etc., Sr.), or on a period followed by a
// lowercase letter. Spanish opening marks (¿ ¡) start a new sentence.
func SplitSentences(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var out []string
	start := 0
	inCode := false
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == '`' {
			inCode = !inCode
		}
		end := i + size
		if !inCode && isTerminal(r) {
			// Swallow repeated terminators and closing quotes/brackets: "?!", "...", `."`.
			for end < len(text) {
				r2, s2 := utf8.DecodeRuneInString(text[end:])
				if !isTerminal(r2) && !strings.ContainsRune(`"')]»”’`, r2) {
					break
				}
				end += s2
			}
			if boundary(text, start, i, r, end) {
				if s := strings.TrimSpace(text[start:end]); s != "" {
					out = append(out, s)
				}
				start = end
			}
		}
		i = end
	}
	if s := strings.TrimSpace(text[start:]); s != "" {
		out = append(out, s)
	}
	return out
}

func isTerminal(r rune) bool { return r == '.' || r == '?' || r == '!' || r == '…' }

// boundary decides whether the terminator at text[i] (ending at end) closes a sentence.
func boundary(text string, start, i int, r rune, end int) bool {
	if end >= len(text) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(text[end:])
	if !unicode.IsSpace(next) {
		return false // "1.5", "v2.0", "example.com", "a.b"
	}
	if r != '.' {
		return true
	}
	// Look at the word before the period.
	word := lastWord(text[start:i])
	if abbreviations[strings.ToLower(word)] {
		return false
	}
	if utf8.RuneCountInString(word) == 1 && unicode.IsUpper([]rune(word)[0]) {
		return false // initials: "J. R. R. Tolkien"
	}
	// A period followed by a lowercase word doesn't end a sentence.
	rest := strings.TrimLeftFunc(text[end:], unicode.IsSpace)
	if rest == "" {
		return true
	}
	first, _ := utf8.DecodeRuneInString(rest)
	return !unicode.IsLower(first)
}

func lastWord(s string) string {
	s = strings.TrimRight(s, " ")
	if i := strings.LastIndexAny(s, " \t\n(«“\"'"); i >= 0 {
		return s[i+1:]
	}
	return s
}
