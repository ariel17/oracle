# 0002: LLM provider and Whisper model size

- Status: accepted (taken without a meeting; revisit freely)
- Date: 2026-12-09
- Issue: #4
- Requirements: NFR-02, NFR-06

## Context

The LLM is a cloud API behind a port, and STT is whisper.cpp running locally (inception §7.1). The LLM has to stream text, return output that matches a JSON schema (inception §9.3), and work well in Spanish. The inception also planned paragraph embeddings for free questions.

## Decision

### LLM: Claude through the Anthropic Messages API

| Use | Default model | Why |
| --- | --- | --- |
| Explanations and answers | `claude-sonnet-5-5` | Quality of reasoning in Spanish and English at reasonable latency |
| Preprocessing (claims, glossary, summary, graph) | `claude-sonnet-5-5` | Same document understanding, runs once per spec |
| Intent detection | `claude-haiku-5-5` | Small and fast, for the < 200 ms target |

- Structured output uses the API's JSON outputs (`output_config.format` with `type: "json_schema"`), which constrain decoding so the response always matches the schema ([docs](https://platform.claude.com/docs/en/build-with-claude/structured-outputs)).
- Prompt caching keeps the whole spec in context across calls without paying for it every time.
- Model names are configuration, not code. The `ports.LLM` interface keeps the provider swappable.
- The API key lives in the OS keychain, like the GitHub token.

### No embeddings in the MVP

Anthropic doesn't offer an embeddings model ([docs](https://platform.claude.com/docs/en/build-with-claude/embeddings)), so embeddings would mean a second provider and a second API key. A 30-page spec fits comfortably in the context window, so for free questions the model gets the whole spec, cached. `ports.LLM.Embed` and `Store.SearchSegments` stay in place for when specs outgrow the context; the likely provider then is Voyage AI.

### Whisper: start with `small`, multilingual, quantized

Spanish needs a multilingual model, which rules out the English-only `.en` variants. `small` is the usual balance between accuracy and speed for short utterances; `base` is the fallback if #21's measurement on the MVP machines misses the 500 ms target for a 3 s utterance.

## Alternatives considered

- **OpenAI**: one provider for generation and embeddings, also with schema-constrained output. Not chosen because embeddings aren't needed for the MVP and the remaining criteria are close; the port keeps this option open.
- **A local LLM**: rejected earlier in the inception for reasoning quality; still possible behind the port.

## Consequences

- #15 implements the LLM adapter against the Messages API: streaming, JSON outputs, prompt caching, cancellation.
- #16 (preprocessing) no longer computes embeddings.
- #17 (explanations) sends the whole spec as a cached prefix.
- #21 measures `small` against the latency target and records the result here.
- NFR-06 holds: only text the model needs leaves the machine, and the API doesn't train on it by default.
