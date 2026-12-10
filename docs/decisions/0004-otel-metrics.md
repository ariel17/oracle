# 0004: Metrics with OpenTelemetry, export off by default

- Status: proposed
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

| Name | Type | Unit | Attributes |
| --- | --- | --- | --- |
| `oracle.bargein.cut.duration` (NFR-01) | histogram | s | — |
| `oracle.answer.first_audio.duration` (NFR-02) | histogram | s | `request.kind` |
| `oracle.paragraph.gap.duration` (NFR-03) | histogram | s | `prefetch.hit` |
| `oracle.spec.ready.duration` (NFR-04) | histogram | s | `spec.size_bucket` |
| `oracle.bargein.false` (NFR-05) | counter | {interruption} | — |
| `oracle.llm.request.duration` | histogram | s | `llm.model`, `llm.operation`, `error.type` |
| `oracle.llm.tokens` | counter | {token} | `llm.model`, `llm.token.type` (input, output, cache_read, cache_write) |
| `oracle.stt.duration`, `oracle.tts.first_audio.duration` | histogram | s | — |
| `oracle.explanation.cache` | counter | {lookup} | `cache.hit` |
| `oracle.errors` | counter | {error} | `component`, `error.type` |

## Consequences

- No data leaves the machine unless the user points the exporter at a collector.
- An attribute allowlist test in the adapter fails if any attribute key outside this table is recorded.
- Adds the OpenTelemetry Go SDK as a backend dependency.
