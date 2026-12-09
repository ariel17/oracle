// Package spec turns a spec's Markdown into the reading units the
// walkthrough uses: segments within a section tree, each split into
// sentences (FR-02).
package spec

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"github.com/ariel17/oracle/backend/internal/domain"
)

var (
	headingRe   = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	fenceRe     = regexp.MustCompile("^\\s{0,3}(```+|~~~+)")
	listItemRe  = regexp.MustCompile(`^\s{0,3}([-*+]|\d{1,9}[.)])\s+`)
	tableRowRe  = regexp.MustCompile(`^\s{0,3}\|`)
	tableSepRe  = regexp.MustCompile(`^\s{0,3}\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)*\|?\s*$`)
	quoteRe     = regexp.MustCompile(`^\s{0,3}>\s?`)
	thematicRe  = regexp.MustCompile(`^\s{0,3}([-*_])(\s*[-*_]){2,}\s*$`)
	setextH1Re  = regexp.MustCompile(`^\s{0,3}=+\s*$`)
	htmlCommRe  = regexp.MustCompile(`(?s)<!--.*?-->`)
	listMarkRe  = regexp.MustCompile(`^\s*([-*+]|\d{1,9}[.)])\s+`)
	inlineMarks = strings.NewReplacer("**", "", "__", "")
)

// Parse segments a Markdown document. Segment ids depend only on the section
// path and the segment's own text, so editing one section leaves the ids of
// the others unchanged.
func Parse(documentID string, markdown []byte) []domain.Segment {
	text := strings.ReplaceAll(string(markdown), "\r\n", "\n")
	text = htmlCommRe.ReplaceAllString(text, "")
	lines := stripFrontMatter(strings.Split(text, "\n"))

	p := parser{docID: documentID, ids: map[string]int{}}
	for i := 0; i < len(lines); {
		i = p.block(lines, i)
	}
	return p.segments
}

type parser struct {
	docID    string
	path     []string // current section path
	levels   []int    // heading level of each path entry
	segments []domain.Segment
	ids      map[string]int
}

func stripFrontMatter(lines []string) []string {
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return lines
	}
	for i := 1; i < len(lines); i++ {
		if t := strings.TrimSpace(lines[i]); t == "---" || t == "..." {
			return lines[i+1:]
		}
	}
	return lines
}

// block consumes one block starting at lines[i] and returns the next index.
func (p *parser) block(lines []string, i int) int {
	line := lines[i]
	switch {
	case strings.TrimSpace(line) == "":
		return i + 1
	case headingRe.MatchString(line):
		m := headingRe.FindStringSubmatch(line)
		p.heading(len(m[1]), m[2])
		return i + 1
	case i+1 < len(lines) && strings.TrimSpace(line) != "" && !listItemRe.MatchString(line) && setextH1Re.MatchString(lines[i+1]):
		p.heading(1, strings.TrimSpace(line))
		return i + 2
	case fenceRe.MatchString(line):
		return p.fenced(lines, i)
	case thematicRe.MatchString(line):
		return i + 1
	case tableRowRe.MatchString(line):
		return p.collect(lines, i, domain.SegmentTable, func(l string) bool { return tableRowRe.MatchString(l) })
	case quoteRe.MatchString(line):
		return p.collect(lines, i, domain.SegmentQuote, func(l string) bool { return quoteRe.MatchString(l) })
	case listItemRe.MatchString(line):
		return p.list(lines, i)
	default:
		return p.paragraph(lines, i)
	}
}

func (p *parser) heading(level int, title string) {
	for len(p.levels) > 0 && p.levels[len(p.levels)-1] >= level {
		p.levels = p.levels[:len(p.levels)-1]
		p.path = p.path[:len(p.path)-1]
	}
	p.levels = append(p.levels, level)
	p.path = append(p.path, cleanInline(title))
}

func (p *parser) fenced(lines []string, i int) int {
	fence := fenceRe.FindStringSubmatch(lines[i])[1]
	var body []string
	j := i + 1
	for ; j < len(lines); j++ {
		if strings.HasPrefix(strings.TrimSpace(lines[j]), fence[:3]) && strings.Trim(strings.TrimSpace(lines[j]), string(fence[0])) == "" {
			j++
			break
		}
		body = append(body, lines[j])
	}
	p.add(domain.SegmentCode, strings.Join(body, "\n"), nil)
	return j
}

// collect gathers consecutive lines matching keep into one segment.
func (p *parser) collect(lines []string, i int, typ domain.SegmentType, keep func(string) bool) int {
	var body []string
	j := i
	for ; j < len(lines) && keep(lines[j]); j++ {
		body = append(body, lines[j])
	}
	switch typ {
	case domain.SegmentTable:
		var rows []string
		for _, r := range body {
			if !tableSepRe.MatchString(r) {
				rows = append(rows, strings.TrimSpace(r))
			}
		}
		p.add(typ, strings.Join(rows, "\n"), []string{strings.Join(rows, "\n")})
	case domain.SegmentQuote:
		var text []string
		for _, l := range body {
			text = append(text, quoteRe.ReplaceAllString(l, ""))
		}
		joined := joinLines(text)
		p.add(typ, joined, SplitSentences(joined))
	}
	return j
}

// list gathers a list, nested items and continuation lines included, until a
// blank line followed by something that isn't part of the list.
func (p *parser) list(lines []string, i int) int {
	var items []string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			items = append(items, joinLines(cur))
			cur = nil
		}
	}
	j := i
	for ; j < len(lines); j++ {
		l := lines[j]
		if strings.TrimSpace(l) == "" {
			if j+1 < len(lines) && (listItemRe.MatchString(lines[j+1]) || strings.HasPrefix(lines[j+1], "  ")) && strings.TrimSpace(lines[j+1]) != "" {
				continue
			}
			break
		}
		if listMarkRe.MatchString(l) {
			flush()
			cur = append(cur, listMarkRe.ReplaceAllString(l, ""))
			continue
		}
		if headingRe.MatchString(l) || fenceRe.MatchString(l) || tableRowRe.MatchString(l) {
			break
		}
		cur = append(cur, strings.TrimSpace(l))
	}
	flush()
	cleaned := make([]string, len(items))
	for k, it := range items {
		cleaned[k] = cleanInline(it)
	}
	p.add(domain.SegmentList, strings.Join(cleaned, "\n"), cleaned)
	return j
}

func (p *parser) paragraph(lines []string, i int) int {
	var body []string
	j := i
	for ; j < len(lines); j++ {
		l := lines[j]
		if strings.TrimSpace(l) == "" || headingRe.MatchString(l) || fenceRe.MatchString(l) || tableRowRe.MatchString(l) || quoteRe.MatchString(l) {
			break
		}
		if j > i && listItemRe.MatchString(l) {
			break
		}
		if j+1 < len(lines) && setextH1Re.MatchString(lines[j+1]) && j > i {
			break
		}
		body = append(body, l)
	}
	text := cleanInline(joinLines(body))
	p.add(domain.SegmentParagraph, text, SplitSentences(text))
	return j
}

func joinLines(ls []string) string {
	parts := make([]string, 0, len(ls))
	for _, l := range ls {
		if t := strings.TrimSpace(l); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " ")
}

// cleanInline removes emphasis markers and turns links into their text.
var linkRe = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)

func cleanInline(s string) string {
	s = linkRe.ReplaceAllString(s, "$1")
	return strings.TrimSpace(inlineMarks.Replace(s))
}

func (p *parser) add(typ domain.SegmentType, text string, sentences []string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if sentences == nil {
		sentences = []string{text}
	}
	p.segments = append(p.segments, domain.Segment{
		ID:          p.id(text),
		DocumentID:  p.docID,
		SectionPath: append([]string(nil), p.path...),
		Order:       len(p.segments) + 1,
		Type:        typ,
		Text:        text,
		Sentences:   sentences,
	})
}

// id derives a stable id from the section path and the text. Identical
// segments in the same section get -2, -3… in document order.
func (p *parser) id(text string) string {
	sum := sha256.Sum256([]byte(strings.Join(p.path, "\x1f") + "\x00" + normalize(text)))
	base := "seg-" + hex.EncodeToString(sum[:])[:12]
	p.ids[base]++
	if n := p.ids[base]; n > 1 {
		return fmt.Sprintf("%s-%d", base, n)
	}
	return base
}

func normalize(s string) string { return strings.Join(strings.Fields(s), " ") }
