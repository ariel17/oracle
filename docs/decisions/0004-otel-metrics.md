# 0004: Metrics with OpenTelemetry, export off by default

- Status: accepted
- Date: 2026-12-09
- Requirements: NFR-01..NFR-05, NFR-06, NFR-09 (new)

## Context

The NFRs are latency targets that must be measured (#29). The maintainer asked for application metrics with OpenTelemetry, so they can also be watched in standard tooling and not only in a local report.

## Decision

- `core` records measurements through a `ports.Metrics` port (histograms and counters with a fixed set of attribute keys). It never imports OpenTelemetry.
- `adapters/otelmetrics` implements the port with the OpenTelemetry Go SDK. An OTLP exporter is created only when `OTEL_EXPORTER_OTLP_ENDPOINT` (or `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT`) is set; otherwise the SDK runs with no exporter.
- Electron sends its timestamps (voice onset, TTS mute, first audio) to the backend over IPC; only the backend exports, so there is one meter provider and one place enforcing the attribute allowlist.
- The local p50/p95 report (#29) reads `Event` rows, not the exporter, so it works with no collector.

## Instruments

The catalog in `backend/internal/ports/metrics.go` (`ports.Instruments`) is the source of truth: name, kind, unit, description, and the only attribute keys each metric accepts. `ports.ValidateMeasurement` rejects names outside it, undeclared keys, and values that aren't short identifiers (lowercase letters, digits, `. _ : -`, at most 64 characters), so free text can't reach an exporter. The fake used in every test records violations, and tests fail on any.

Recorded now:

| Metric | Where | Covers |
| --- | --- | --- |
| `oracle.llm.request.duration`, `oracle.llm.tokens`, `oracle.llm.retries` | Anthropic adapter | cost, latency, rate limits, cache use |
| `oracle.spec.preprocess.duration` | preprocessor | backend part of NFR-04 |
| `oracle.explanation.wait.duration` | orchestrator | backend part of NFR-02 and NFR-03 |
| `oracle.explanation.cache` | explanation engine | cache hit rate |
| `oracle.intent.detections` | intent detector | fast-path vs model vs fallback |
| `oracle.intents`, `oracle.interruptions` | orchestrator | how the walkthrough is used |
| `oracle.bargein.false` | orchestrator | NFR-05 |
| `oracle.errors` | every component | failures by component |

Declared for later, once Electron sends its timestamps (#29) or the adapters exist: `oracle.bargein.cut.duration` (NFR-01), `oracle.answer.first_audio.duration` (NFR-02), `oracle.paragraph.gap.duration` (NFR-03), `oracle.spec.ready.duration` (NFR-04), `oracle.stt.duration` (#21), `oracle.tts.first_audio.duration`.

The OpenTelemetry adapter (`adapters/otelmetrics`) needs the OpenTelemetry Go SDK, which can't be downloaded in the current development environment; until it lands, the backend uses `ports.NoopMetrics`.

## Consequences

- No data leaves the machine unless the user points the exporter at a collector.
- An attribute allowlist test in the adapter fails if any attribute key outside this table is recorded.
- Adds the OpenTelemetry Go SDK as a backend dependency.
