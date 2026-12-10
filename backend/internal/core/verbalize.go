package core

import (
	"context"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"unicode"

	"github.com/ariel17/oracle/backend/internal/ports"
)

// Verbalizer turns written text into text a speech engine can say (FR-10):
// acronyms are expanded the first time they are spoken in a session, URLs
// and file paths are reduced to their meaningful part, and symbols become
// words or disappear. One Verbalizer lives for one session.
type Verbalizer struct {
	metrics   ports.Metrics
	acronyms  map[string]string // acronym → short expansion
	acronymRE *regexp.Regexp    // nil when there are none

	mu   sync.Mutex
	seen map[string]bool
}

// NewVerbalizer builds a verbalizer from the document's glossary (term →
// definition). Only acronym-like terms with a short definition are
// expanded. metrics may be nil.
func NewVerbalizer(glossary map[string]string, metrics ports.Metrics) *Verbalizer {
	if metrics == nil {
		metrics = ports.NoopMetrics{}
	}
	v := &Verbalizer{metrics: metrics, acronyms: map[string]string{}, seen: map[string]bool{}}
	var terms []string
	for term, def := range glossary {
		term = strings.TrimSpace(term)
		if !acronymTerm.MatchString(term) {
			continue
		}
		if exp := shortExpansion(def); exp != "" {
			v.acronyms[term] = exp
			terms = append(terms, regexp.QuoteMeta(term))
		}
	}
	if len(terms) > 0 {
		v.acronymRE = regexp.MustCompile(`\b(` + strings.Join(terms, "|") + `)\b`)
	}
	return v
}

var acronymTerm = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,7}s?$`)

// shortExpansion keeps the first clause of a definition, if it is short
// enough to say inline.
func shortExpansion(def string) string {
	def = strings.TrimSpace(def)
	if i := strings.IndexAny(def, ".;:("); i >= 0 {
		def = def[:i]
	}
	def = strings.TrimSpace(strings.TrimRight(def, ","))
	if def == "" || len(strings.Fields(def)) > 10 {
		return ""
	}
	return lowerFirst(def)
}

// Sentences verbalizes each sentence, keeping their number and order so
// playback positions still map to the original sentences.
func (v *Verbalizer) Sentences(ctx context.Context, sentences []string) []string {
	out := make([]string, len(sentences))
	for i, s := range sentences {
		out[i] = v.Sentence(ctx, s)
	}
	return out
}

// Sentence verbalizes one sentence.
func (v *Verbalizer) Sentence(ctx context.Context, s string) string {
	count := func(kind string, n int) {
		if n > 0 {
			v.metrics.Add(ctx, ports.MetricSpeechConversions, int64(n), ports.A("conversion.kind", kind))
		}
	}

	n := 0
	s = urlRE.ReplaceAllStringFunc(s, func(m string) string {
		n++
		trimmed := strings.TrimRight(m, ".,;:")
		return speakURL(trimmed) + m[len(trimmed):] // keep the sentence's own punctuation
	})
	count("url", n)

	n = 0
	s = pathRE.ReplaceAllStringFunc(s, func(m string) string { n++; return "el archivo " + path.Base(m) })
	count("path", n)

	before := s
	s = speakSymbols(s)
	if s != before {
		count("symbols", 1)
	}

	if v.acronymRE != nil {
		n = 0
		v.mu.Lock()
		s = v.acronymRE.ReplaceAllStringFunc(s, func(m string) string {
			if v.seen[m] {
				return m
			}
			v.seen[m] = true
			n++
			return m + ", " + v.acronyms[m] + ","
		})
		v.mu.Unlock()
		count("acronym", n)
		s = tidySpeech(s)
	}
	return s
}

var (
	urlRE  = regexp.MustCompile(`\bhttps?://[^\s)\]>"']+`)
	pathRE = regexp.MustCompile(`(?:\.{0,2}/)?(?:[\w.-]+/)+[\w-]+\.[A-Za-z0-9]{1,6}\b`)
)

// speakURL says where a link points: its host, and the last meaningful path
// segment when there is one.
func speakURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "un enlace"
	}
	host := strings.TrimPrefix(u.Hostname(), "www.")
	last := path.Base(strings.TrimRight(u.Path, "/"))
	if last == "." || last == "/" || last == "" {
		return "un enlace a " + host
	}
	last = strings.TrimSuffix(last, path.Ext(last))
	last = strings.NewReplacer("-", " ", "_", " ").Replace(last)
	return "un enlace a " + host + ", sobre " + last
}

var symbolWords = strings.NewReplacer(
	"->", " a ", "=>", " a ", "<-", " desde ",
	"!=", " distinto de ", "==", " igual a ", ">=", " mayor o igual que ", "<=", " menor o igual que ",
	"&&", " y ", "||", " o ", "&", " y ", "%", " por ciento",
	"{", " ", "}", " ", "[", " ", "]", " ", "|", ", ", "`", "", "*", "", "#", "", "~", "", "^", "", "$", "",
	"<", " ", ">", " ", "\\", " ", "/", " ",
)

var (
	loneEquals  = regexp.MustCompile(`\s=\s`)
	snakeCase   = regexp.MustCompile(`([\p{L}\d])_([\p{L}\d])`)
	strayUnders = regexp.MustCompile(`_+`)
)

func speakSymbols(s string) string {
	s = loneEquals.ReplaceAllString(s, " igual a ")
	for snakeCase.MatchString(s) {
		s = snakeCase.ReplaceAllString(s, "$1 $2")
	}
	s = strayUnders.ReplaceAllString(s, " ")
	s = symbolWords.Replace(s)
	s = strings.ReplaceAll(s, "=", " igual a ")
	return tidySpeech(s)
}

// tidySpeech collapses spaces and stray commas left by replacements.
func tidySpeech(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, " ,", ",")
	s = strings.ReplaceAll(s, " .", ".")
	s = strings.ReplaceAll(s, ",.", ".")
	for strings.Contains(s, ",,") {
		s = strings.ReplaceAll(s, ",,", ",")
	}
	s = strings.TrimFunc(s, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	return s
}

// VerbalizingSpeaker verbalizes every sentence before handing it to the
// speaker it wraps. It is the single choke point for FR-10: readings,
// explanations and answers all pass through it.
type VerbalizingSpeaker struct {
	Speaker    Speaker
	Verbalizer *Verbalizer
}

var _ Speaker = VerbalizingSpeaker{}

// Speak implements Speaker.
func (s VerbalizingSpeaker) Speak(ctx context.Context, sentences []Spoken) error {
	texts := s.Verbalizer.Sentences(ctx, Texts(sentences))
	out := make([]Spoken, len(sentences))
	for i, x := range sentences {
		out[i] = Spoken{Text: texts[i], Origin: x.Origin}
	}
	return s.Speaker.Speak(ctx, out)
}
