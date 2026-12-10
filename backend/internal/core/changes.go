package core

import "strings"

// maxLocalChange is the most words a change can touch, on either side, to be
// summarized locally instead of by the model.
const maxLocalChange = 4

// ChangeSummary describes a small edit in one spoken sentence (Spanish, the
// MVP's voice language): «Antes decía "cinco"; ahora dice "siete".» It
// reports false when the edit is too large or scattered to say that way;
// the explainer summarizes those.
func ChangeSummary(before, after string) (string, bool) {
	a, b := strings.Fields(before), strings.Fields(after)
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	oldPart := a[pre : len(a)-suf]
	newPart := b[pre : len(b)-suf]
	if len(oldPart) == 0 && len(newPart) == 0 {
		return "", false
	}
	if len(oldPart) > maxLocalChange || len(newPart) > maxLocalChange {
		return "", false
	}
	quote := func(ws []string) string { return strings.Trim(strings.Join(ws, " "), ".,;:") }
	switch {
	case len(oldPart) == 0:
		return "Se agregó «" + quote(newPart) + "».", true
	case len(newPart) == 0:
		return "Se quitó «" + quote(oldPart) + "».", true
	default:
		return "Antes decía «" + quote(oldPart) + "»; ahora dice «" + quote(newPart) + "».", true
	}
}
