package ports

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// Metrics records measurements (inception NFR-09, decision 0004). The
// OpenTelemetry adapter implements it; core never imports OpenTelemetry.
//
// Every name must be in Instruments, and every attribute key must be one the
// instrument declares. Attribute values come from closed sets (states,
// kinds, model ids) and must pass ValidateMeasurement: they never carry spec
// text, transcriptions, repository names or tokens (NFR-06).
//
// Implementations must be safe for concurrent use and must not block.
type Metrics interface {
	// Record adds value to a histogram. Durations are in seconds.
	Record(ctx context.Context, name string, value float64, attrs ...Attr)
	// Add increments a counter.
	Add(ctx context.Context, name string, delta int64, attrs ...Attr)
}

// Attr is one metric attribute.
type Attr struct {
	Key   string
	Value string
}

// A returns an attribute.
func A(key, value string) Attr { return Attr{Key: key, Value: value} }

// NoopMetrics discards every measurement.
type NoopMetrics struct{}

// Record implements Metrics.
func (NoopMetrics) Record(context.Context, string, float64, ...Attr) {}

// Add implements Metrics.
func (NoopMetrics) Add(context.Context, string, int64, ...Attr) {}

// InstrumentKind is the type of an instrument.
type InstrumentKind string

// Instrument kinds.
const (
	Histogram InstrumentKind = "histogram"
	Counter   InstrumentKind = "counter"
)

// Instrument describes one metric.
type Instrument struct {
	Name        string
	Kind        InstrumentKind
	Unit        string // UCUM: "s", "{token}", ...
	Description string
	Attrs       []string // the only attribute keys it accepts
}

// Metric names. Those marked "(app)" need timestamps from Electron and are
// recorded once the app sends them (#29); the rest are recorded now.
const (
	MetricBargeInCut        = "oracle.bargein.cut.duration"        // NFR-01 (app)
	MetricAnswerFirstAudio  = "oracle.answer.first_audio.duration" // NFR-02 (app)
	MetricParagraphGap      = "oracle.paragraph.gap.duration"      // NFR-03 (app)
	MetricSpecReady         = "oracle.spec.ready.duration"         // NFR-04 (app)
	MetricFalseBargeIn      = "oracle.bargein.false"               // NFR-05
	MetricInterruptions     = "oracle.interruptions"               //
	MetricIntents           = "oracle.intents"                     //
	MetricIntentDetections  = "oracle.intent.detections"
	MetricExplainWait       = "oracle.explanation.wait.duration" // backend part of NFR-02/NFR-03
	MetricExplainCache      = "oracle.explanation.cache"         //
	MetricPreprocess        = "oracle.spec.preprocess.duration"  // backend part of NFR-04
	MetricLLMDuration       = "oracle.llm.request.duration"      //
	MetricLLMTokens         = "oracle.llm.tokens"                //
	MetricLLMRetries        = "oracle.llm.retries"               //
	MetricSTTDuration       = "oracle.stt.duration"              // (#21)
	MetricTTSFirstAudio     = "oracle.tts.first_audio.duration"  // (TTS adapter)
	MetricSpeechConversions = "oracle.speech.conversions"
	MetricChangeSummaries   = "oracle.change.summaries"
	MetricGitHubAuth        = "oracle.github.auth"
	MetricGitHubRequest     = "oracle.github.request.duration"
	MetricAudioUtterances   = "oracle.audio.utterances"
	MetricAudioFrame        = "oracle.audio.frame.duration"
	MetricAudioGaps         = "oracle.audio.gaps"
	MetricSpecFetchCache    = "oracle.spec.fetch.cache"
	MetricSessions          = "oracle.sessions"
	MetricManualControls    = "oracle.manual_controls"
	MetricErrors            = "oracle.errors" //
)

// Instruments is the catalog of every metric the backend records. Adding a
// metric means adding it here; tests fail on names or keys missing from it.
func Instruments() []Instrument {
	return []Instrument{
		{MetricBargeInCut, Histogram, "s", "User voice onset to system audio cut (NFR-01).", nil},
		{MetricAnswerFirstAudio, Histogram, "s", "End of question to first audio of the answer (NFR-02).", []string{"request.kind"}},
		{MetricParagraphGap, Histogram, "s", "End of a paragraph to start of the next (NFR-03).", []string{"prefetch.hit"}},
		{MetricSpecReady, Histogram, "s", "Spec selected to ready to start (NFR-04).", []string{"spec.size_bucket"}},
		{MetricFalseBargeIn, Counter, "{interruption}", "Interruptions classified as noise (NFR-05).", nil},
		{MetricInterruptions, Counter, "{interruption}", "Voice interruptions, by the state they cut.", []string{"state"}},
		{MetricIntents, Counter, "{intent}", "Intents handled by the orchestrator.", []string{"intent.kind"}},
		{MetricIntentDetections, Counter, "{detection}", "Utterances classified, by result and path (fast, model, fallback).", []string{"intent.kind", "intent.path"}},
		{MetricExplainWait, Histogram, "s", "Explanation requested to sentences ready to speak.", []string{"request.kind", "error.type"}},
		{MetricExplainCache, Counter, "{lookup}", "Explanation cache lookups.", []string{"cache.hit"}},
		{MetricPreprocess, Histogram, "s", "Spec preprocessing (summary, glossary, claims).", []string{"cache.hit", "spec.size_bucket", "error.type"}},
		{MetricLLMDuration, Histogram, "s", "LLM request duration, retries included.", []string{"llm.model", "llm.operation", "error.type"}},
		{MetricLLMTokens, Counter, "{token}", "LLM tokens by type.", []string{"llm.model", "llm.token.type"}},
		{MetricLLMRetries, Counter, "{retry}", "LLM requests retried.", []string{"llm.model", "error.type"}},
		{MetricSTTDuration, Histogram, "s", "Speech-to-text duration per utterance.", []string{"error.type"}},
		{MetricTTSFirstAudio, Histogram, "s", "Text-to-speech request to first audio chunk.", []string{"error.type"}},
		{MetricSpeechConversions, Counter, "{conversion}", "Text rewritten for speech: acronyms, URLs, paths, symbols (FR-10).", []string{"conversion.kind"}},
		{MetricChangeSummaries, Counter, "{summary}", "Changes-only mode: how a modified segment's change was summarized (local, model, none).", []string{"summary.source"}},
		{MetricGitHubAuth, Counter, "{attempt}", "GitHub sign-in and token checks, by method and result.", []string{"auth.method", "auth.result"}},
		{MetricGitHubRequest, Histogram, "s", "GitHub API request duration.", []string{"github.operation", "error.type"}},
		{MetricAudioUtterances, Counter, "{utterance}", "Voice utterances streamed by the app (one per VAD onset).", nil},
		{MetricAudioFrame, Histogram, "s", "Duration of each PCM frame received; the sum is the audio sent while voice was active.", nil},
		{MetricAudioGaps, Counter, "{frame}", "Audio frames lost between the app and the backend (sequence gaps).", nil},
		{MetricSpecFetchCache, Counter, "{lookup}", "Spec file reads served from the cache of content by commit.", []string{"cache.hit"}},
		{MetricSessions, Counter, "{session}", "Walkthroughs started, by reading mode.", []string{"mode"}},
		{MetricManualControls, Counter, "{control}", "Manual controls used in the session screen (#28).", []string{"action"}},
		{MetricErrors, Counter, "{error}", "Errors by component.", []string{"component", "error.type"}},
	}
}

// LookupInstrument returns the instrument named name.
func LookupInstrument(name string) (Instrument, bool) {
	for _, in := range Instruments() {
		if in.Name == name {
			return in, true
		}
	}
	return Instrument{}, false
}

// ValidateMeasurement checks a measurement against the catalog: a known
// instrument of the given kind, declared keys, and short identifier-like
// values (lowercase letters, digits, and . _ : -), which keeps free text out.
func ValidateMeasurement(name string, kind InstrumentKind, attrs []Attr) error {
	in, ok := LookupInstrument(name)
	if !ok {
		return fmt.Errorf("metric %q is not in the catalog", name)
	}
	if in.Kind != kind {
		return fmt.Errorf("metric %q is a %s, recorded as a %s", name, in.Kind, kind)
	}
	for _, a := range attrs {
		if !slices.Contains(in.Attrs, a.Key) {
			return fmt.Errorf("metric %q: attribute %q not declared", name, a.Key)
		}
		if !validAttrValue(a.Value) {
			return fmt.Errorf("metric %q: attribute %q has a value that isn't a short identifier", name, a.Key)
		}
	}
	return nil
}

func validAttrValue(v string) bool {
	if v == "" || len(v) > 64 {
		return false
	}
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == ':', r == '-':
		default:
			return false
		}
	}
	return true
}

// ErrorType returns the error.type attribute for err: "" for nil,
// "canceled" or "deadline_exceeded" for context errors, "error" otherwise.
// Adapters may use finer values (rate_limited, overloaded, ...).
func ErrorType(err error) string {
	switch {
	case err == nil:
		return ""
	case isContextErr(err, context.Canceled):
		return "canceled"
	case isContextErr(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	default:
		return "error"
	}
}

// SizeBucket returns the spec.size_bucket attribute for a spec of n segments.
func SizeBucket(n int) string {
	switch {
	case n <= 10:
		return "le10"
	case n <= 50:
		return "le50"
	case n <= 200:
		return "le200"
	default:
		return "gt200"
	}
}

// WithError appends error.type to attrs when err is not nil.
func WithError(err error, attrs ...Attr) []Attr {
	if t := ErrorType(err); t != "" {
		return append(attrs, A("error.type", t))
	}
	return attrs
}

func isContextErr(err, target error) bool { return errors.Is(err, target) }
