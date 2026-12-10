package core

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/ariel17/oracle/backend/internal/ports"
)

// IntentModel is the default model for intent detection (decision 0002).
const IntentModel = "claude-haiku-5-5"

// IntentDetector turns a transcribed utterance into an Intent (FR-05).
// Common short utterances are matched locally; the rest go to a small model
// with schema-constrained output. It never fails: anything it can't classify
// becomes a free question, and an empty or filler utterance becomes noise.
type IntentDetector struct {
	llm     ports.LLM
	model   string
	metrics ports.Metrics
}

// NewIntentDetector returns a detector. An empty model means IntentModel;
// metrics may be nil.
func NewIntentDetector(llm ports.LLM, metrics ports.Metrics, model string) *IntentDetector {
	if model == "" {
		model = IntentModel
	}
	if metrics == nil {
		metrics = ports.NoopMetrics{}
	}
	return &IntentDetector{llm: llm, model: model, metrics: metrics}
}

// Detection is the result of Detect.
type Detection struct {
	Intent   Intent
	FastPath bool  // matched locally, without a model call
	Err      error // the model call failed; Intent is the fallback
}

// Detect classifies an utterance. Voice only controls the walkthrough
// (inception §4.1), so there are no intents for projects, PRs, or modes.
func (d *IntentDetector) Detect(ctx context.Context, utterance string) Detection {
	det := d.detect(ctx, utterance)
	path := "model"
	switch {
	case det.FastPath:
		path = "fast"
	case det.Err != nil:
		path = "fallback"
	}
	d.metrics.Add(ctx, ports.MetricIntentDetections, 1,
		ports.A("intent.kind", string(det.Intent.Kind)), ports.A("intent.path", path))
	return det
}

func (d *IntentDetector) detect(ctx context.Context, utterance string) Detection {
	norm := normalizeUtterance(utterance)
	if norm == "" {
		return Detection{Intent: Intent{Kind: IntentNoise}, FastPath: true}
	}
	if in, ok := fastPath(norm); ok {
		return Detection{Intent: in, FastPath: true}
	}

	fallback := Intent{Kind: IntentQuestion, Text: strings.TrimSpace(utterance)}
	out, err := d.llm.Structured(ctx, ports.LLMRequest{
		Model:     d.model,
		MaxTokens: 100,
		Messages: []ports.Message{
			{Role: ports.RoleSystem, Content: intentPrompt},
			{Role: ports.RoleUser, Content: utterance},
		},
	}, intentSchema)
	if err != nil {
		return Detection{Intent: fallback, Err: err}
	}
	var r struct {
		Intent string `json:"intent"`
		Target string `json:"target"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return Detection{Intent: fallback, Err: err}
	}
	return Detection{Intent: toIntent(r.Intent, r.Target, utterance)}
}

// toIntent validates the model's answer. Questions and notes keep the
// user's own words, never the model's rewording.
func toIntent(kind, target, utterance string) Intent {
	text := strings.TrimSpace(utterance)
	switch k := IntentKind(kind); k {
	case IntentWhy, IntentExample, IntentSimplify, IntentAlternatives, IntentQuestion, IntentNote:
		return Intent{Kind: k, Text: text}
	case IntentContinue, IntentRepeat, IntentPause, IntentNoise:
		return Intent{Kind: k}
	case IntentNavigate:
		t := strings.TrimSpace(target)
		if t == "" {
			return Intent{Kind: IntentQuestion, Text: text}
		}
		if lt := strings.ToLower(t); lt == TargetPrevious || lt == TargetNext {
			t = lt
		}
		return Intent{Kind: IntentNavigate, Target: t}
	default:
		return Intent{Kind: IntentQuestion, Text: text}
	}
}

// fastPath matches whole utterances that are unambiguous on their own.
func fastPath(norm string) (Intent, bool) {
	if k, ok := fastPhrases[norm]; ok {
		return Intent{Kind: k}, true
	}
	if t, ok := fastNavigation[norm]; ok {
		return Intent{Kind: IntentNavigate, Target: t}, true
	}
	if k, ok := fastQuestions[norm]; ok {
		return Intent{Kind: k, Text: norm}, true
	}
	return Intent{}, false
}

var fastPhrases = map[string]IntentKind{
	// continue
	"ok": IntentContinue, "okey": IntentContinue, "dale": IntentContinue, "segui": IntentContinue,
	"sigue": IntentContinue, "seguir": IntentContinue, "continua": IntentContinue, "continuar": IntentContinue,
	"listo": IntentContinue, "bueno": IntentContinue, "perfecto": IntentContinue, "si": IntentContinue,
	"si dale": IntentContinue, "ok segui": IntentContinue, "dale segui": IntentContinue, "entendido": IntentContinue,
	"go on": IntentContinue, "continue": IntentContinue, "okay": IntentContinue,
	// noise: fillers and acknowledgements that don't ask for anything
	"aja": IntentNoise, "aha": IntentNoise, "mhm": IntentNoise, "mm": IntentNoise, "mmm": IntentNoise,
	"hmm": IntentNoise, "eh": IntentNoise, "ehh": IntentNoise, "uh": IntentNoise, "um": IntentNoise,
	"este": IntentNoise, "a ver": IntentNoise, "claro": IntentNoise, "ya": IntentNoise, "uh-huh": IntentNoise,
	// repeat
	"repeti": IntentRepeat, "repite": IntentRepeat, "repetir": IntentRepeat, "otra vez": IntentRepeat,
	"como": IntentRepeat, "perdon": IntentRepeat, "que": IntentRepeat, "no te escuche": IntentRepeat,
	"de nuevo": IntentRepeat, "repeat": IntentRepeat, "what": IntentRepeat, "sorry": IntentRepeat,
	// pause
	"para": IntentPause, "espera": IntentPause, "pausa": IntentPause, "frena": IntentPause,
	"un momento": IntentPause, "stop": IntentPause, "wait": IntentPause, "pause": IntentPause,
}

var fastNavigation = map[string]string{
	"anterior": TargetPrevious, "volve": TargetPrevious, "volve al anterior": TargetPrevious,
	"el anterior": TargetPrevious, "atras": TargetPrevious, "previous": TargetPrevious, "go back": TargetPrevious,
	"siguiente": TargetNext, "el siguiente": TargetNext, "salta": TargetNext, "saltealo": TargetNext,
	"next": TargetNext, "skip": TargetNext, "pasa al siguiente": TargetNext,
}

var fastQuestions = map[string]IntentKind{
	"por que": IntentWhy, "porque": IntentWhy, "y por que": IntentWhy, "why": IntentWhy,
	"de donde sale eso": IntentWhy, "por que eso": IntentWhy,
	"un ejemplo": IntentExample, "dame un ejemplo": IntentExample, "por ejemplo": IntentExample,
	"example": IntentExample, "give me an example": IntentExample,
	"mas simple": IntentSimplify, "no entendi": IntentSimplify, "no entiendo": IntentSimplify,
	"mas facil": IntentSimplify, "simpler": IntentSimplify, "i dont get it": IntentSimplify,
	"que otras opciones habia": IntentAlternatives, "alternativas": IntentAlternatives,
	"que alternativas habia": IntentAlternatives,
}

// normalizeUtterance lowercases, strips accents and punctuation (¿?¡!.,…),
// and collapses whitespace, so "¿Por qué?" and "por que" match.
func normalizeUtterance(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		r = stripAccent(r)
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-':
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		case r == '\'':
			// "don't" → "dont"
		default:
			space = true
		}
	}
	return b.String()
}

func stripAccent(r rune) rune {
	switch r {
	case 'á', 'à', 'ä':
		return 'a'
	case 'é', 'è', 'ë':
		return 'e'
	case 'í', 'ì', 'ï':
		return 'i'
	case 'ó', 'ò', 'ö':
		return 'o'
	case 'ú', 'ù', 'ü':
		return 'u'
	}
	return r
}

var intentSchema = []byte(`{
  "type": "object",
  "properties": {
    "intent": {"type": "string", "enum": ["why", "example", "simplify", "alternatives", "free_question", "continue", "repeat", "navigate", "note", "pause", "noise"]},
    "target": {"type": "string", "description": "navigate only: previous, next, or the section name the user said; empty otherwise"}
  },
  "required": ["intent", "target"],
  "additionalProperties": false
}`)

const intentPrompt = `You classify what a listener said while a voice assistant was walking them through a technical spec, paragraph by paragraph. The listener interrupted the assistant. The utterance is usually in Spanish (often Rioplatense), sometimes English.

Intents:
- why: asks for the reason behind what was just said ("¿por qué hacen eso?", "¿y eso de dónde sale?").
- example: asks for a concrete example.
- simplify: didn't understand, asks for a simpler explanation.
- alternatives: asks what other options there were or why others were discarded.
- free_question: any other question about the content, including questions about a specific concept ("¿qué es un broker?", "¿por qué Kafka y no RabbitMQ?" is why, but "¿cómo se configura la retención?" is free_question).
- continue: tells the assistant to go on.
- repeat: asks to hear the last part again.
- navigate: asks to go to the previous or next paragraph, or to a named section. Put "previous", "next", or the section name in target.
- note: asks to write down or remember something ("anotá que...", "acordate de...").
- pause: asks to stop or wait.
- noise: not addressed to the assistant: fillers, coughs, talking to someone else, background speech.

The assistant can only control the walkthrough of the current spec. If the listener asks for something else (open another PR, change project), classify it as free_question.`
