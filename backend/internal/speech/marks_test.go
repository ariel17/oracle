package speech

import (
	"math"
	"testing"
)

// voiced returns rate*ms/1000 samples: silence, then a tone, then silence.
func voiced(rate, leadMs, voiceMs, tailMs int) []int16 {
	n := func(ms int) int { return rate * ms / 1000 }
	pcm := make([]int16, n(leadMs)+n(voiceMs)+n(tailMs))
	for i := n(leadMs); i < n(leadMs)+n(voiceMs); i++ {
		pcm[i] = int16(8000 * math.Sin(2*math.Pi*200*float64(i)/float64(rate)))
	}
	return pcm
}

func TestSyllables(t *testing.T) {
	for w, want := range map[string]int{
		"Los": 1, "webhooks": 3, // English "oo" read as a Spanish hiatus: close enough
		"reintentan": 3, "poeta": 3, "leer": 2, "río": 2, "ciudad": 2, "cinco": 2, "exponencial": 4,
		"HMAC": 1, "5": 1, "¿Por": 1, "qué?": 1, "cola.": 2, "ley": 1,
	} {
		if got := syllables(w); got != want {
			t.Errorf("syllables(%q) = %d, want %d", w, got, want)
		}
	}
}

func TestMarksSpreadOverVoicedAudio(t *testing.T) {
	rate := 22050
	pcm := voiced(rate, 200, 2000, 300)
	marks := Marks("Los webhooks se reintentan cinco veces.", pcm, rate)
	if len(marks) != 6 {
		t.Fatalf("marks = %+v", marks)
	}
	if marks[0].StartMs < 190 || marks[0].StartMs > 210 {
		t.Errorf("first word at %d ms, want ~200 (after the leading silence)", marks[0].StartMs)
	}
	for i := 1; i < len(marks); i++ {
		if marks[i].StartMs <= marks[i-1].StartMs {
			t.Errorf("marks not increasing: %+v", marks)
		}
	}
	// "reintentan" has 3 of the 12 syllables: it takes the longest slot.
	slot := func(i int) int { return marks[i+1].StartMs - marks[i].StartMs }
	if slot(3) <= slot(0) || slot(3) <= slot(2) {
		t.Errorf("long word got a short slot: %+v", marks)
	}
	last := marks[5].StartMs
	if last > 2200 {
		t.Errorf("last word starts at %d ms, after the voiced audio ends", last)
	}
}

func TestMarksCommaPause(t *testing.T) {
	rate := 16000
	pcm := voiced(rate, 0, 2000, 0)
	with := Marks("Uno, dos tres", pcm, rate)
	without := Marks("Uno dos tres", pcm, rate)
	if with[1].StartMs <= without[1].StartMs {
		t.Errorf("comma pause not accounted: %+v vs %+v", with, without)
	}
}

func TestMarksEdgeCases(t *testing.T) {
	if Marks("", voiced(16000, 0, 100, 0), 16000) != nil {
		t.Error("empty sentence")
	}
	if Marks("hola", nil, 0) != nil {
		t.Error("zero rate")
	}
	silent := make([]int16, 16000)
	m := Marks("hola mundo", silent, 16000)
	if len(m) != 2 || m[0].StartMs != 0 || m[1].StartMs != 500 {
		t.Errorf("all-silent audio spreads over the whole clip: %+v", m)
	}
}

func TestWordAt(t *testing.T) {
	marks := []WordMark{{"a", 0}, {"b", 300}, {"c", 700}}
	for ms, want := range map[int]int{0: 0, 299: 0, 300: 1, 699: 1, 700: 2, 5000: 2, -5: 0} {
		if got := WordAt(marks, ms); got != want {
			t.Errorf("WordAt(%d) = %d, want %d", ms, got, want)
		}
	}
}
