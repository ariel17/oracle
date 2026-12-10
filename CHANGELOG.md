# Changelog

All notable changes to Oracle are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

Each version is a GitHub milestone (see [`ROADMAP.md`](ROADMAP.md)). Work lands under **Unreleased** with the version it belongs to; when the milestone closes, that section becomes the release, the commit is tagged `vX.Y.Z`, and a GitHub release is published with the same notes.

## [Unreleased]

Toward [v0.1.0 — MVP](https://github.com/ariel17/oracle/milestone/1).

### Added

- Session screen: open a local Markdown spec and walk it with an outline (current paragraph highlighted, progress), the orchestrator state, live captions with an origin chip per sentence (spec, deduction, PR, inference), buttons and keys for pause/continue (Space), previous/next (←/→), repeat (R) and end (Esc), and a mode switch that restarts at the current paragraph. The backend runs sessions over IPC; captions are paced at speaking speed until TTS (#23). Claude is used when `ANTHROPIC_API_KEY` is set, recorded responses when `ORACLE_LLM_FIXTURES` is (#28, #PR).
- Speech playback and local barge-in: sentences scheduled back to back on the capture's `AudioContext` (so AEC hears them), the current sentence and word from estimated word marks, and an immediate cut on voice onset that drops late chunks of the cancelled generation and reports the position and latency to the backend (NFR-01 metric). Word marks are estimated per sentence from syllables over the voiced audio (`internal/speech`, decision 0005). A synthetic test voice stands in until the TTS adapter (#23, #27, #66).
- Microphone capture: echo-cancelled input (`echoCancellation`, `noiseSuppression`, `autoGainControl`) through an AudioWorklet, resampled to 16 kHz mono, with a local voice gate (adaptive energy detector, 120 ms minimum voice, 300 ms pre-roll, 600 ms hangover). Audio goes to the backend only while voice is active, one stream per utterance, and is never written to disk. Backend metrics for utterances, audio sent, and lost frames (#20, #64).
- GitHub PR and spec sources: open PRs per project in one GraphQL query per 50 PRs, with the spec files each touches, review requests, drafts and labels, filtered and ordered (review requested first, then newest); a PR's title, description, base and head SHAs; its changed spec files (added, modified, renamed, removed); file content at a commit, falling back to the blob API for files over 1 MB and cached by commit; rate limits reported with their reset time (#11, #12, #63).
- GitHub sign-in: device flow through a read-only GitHub App, a pasted fine-grained token, or the GitHub CLI's token; tokens are validated, stored only in the OS keychain (`security` on macOS, `secret-tool` on Linux, always over stdin), redacted when printed, and a revoked token leads back to sign-in. GitHub Enterprise Server supported (#9, #62).
- Changes-only mode: a paragraph-level diff between base and head marks each segment new, modified, or unchanged (moved paragraphs stay unchanged); a modified paragraph is announced with what changed ("Antes decía «tres»; ahora dice «cinco».") before it is explained (#19, #61).
- Speakable output (FR-10): tables and code are described, never read; acronyms from the glossary are expanded the first time they're said in a session; URLs and file paths are reduced to their meaningful part; symbols become words or disappear. One `VerbalizingSpeaker` sits in front of every spoken sentence (#18, #60).
- Backend metrics through a `ports.Metrics` catalog: LLM latency, tokens and retries; preprocessing time; explanation wait and cache hits; intents, interruptions and false barge-ins (NFR-05); errors by component. Attribute values are validated so no spec text can leak; OpenTelemetry export is pending the SDK (NFR-09, decision 0004, #58).
- Explanation engine: structured explanations with every reason's origin verified in code (a `spec` or `pr` citation that doesn't resolve becomes `inference`), spoken as short sentences that say where each reason comes from, depth levels 0–2, and a per-(segment, level, mode) cache (#17, #57).
- Intent detector: a local fast path for common short utterances and a small model with schema-constrained output for the rest, falling back to a free question (#24, #54).
- Questions are anchored to the sentence that was playing, or to the concept they name (#53).
- Spec preprocessing: summary, glossary, claims, and reference graph, batched in parallel and cached by content hash (#15, #56).
- Markdown segmentation into sections, segments, and sentences (#14, #48).
- Local Markdown files as a spec source (#13, #52).
- LLM adapter for the Anthropic Messages API: streaming, structured output, prompt caching, retries with backoff (#51).
- Framed IPC over the backend's stdin/stdout (#6, #50).
- Session orchestrator: state machine, cursor, and depth stack for the walkthrough (#46).
- Domain model, ports, and in-memory fakes for every port (#7, #45).
- Electron app and Go backend scaffold, with CI on macOS and Linux (#5, #43).
- CI quality gates: coverage of `internal/core` ≥ 80%, staticcheck, govulncheck, and `go mod tidy` drift (#47).

### Changed

- Spoken sentences carry the origin of what they state through the explainer and the speaker, and the explanation cache keeps it (#28, #PR).
- Electron and the backend talk over the child process's pipes instead of a localhost WebSocket; NFR-07 updated (decision 0003, #50).

### Fixed

- CI runs on `main` are no longer cancelled by the next merge; only superseded pull-request runs are (#59).
- staticcheck SA4006 in orchestrator navigation (#55).

### Documentation

- Decision 0005: local TTS with Piper through sherpa-onnx, `es_MX-claude-high` by default, word positions estimated per sentence; `scripts/tts-bench` measures the candidates (#22, #65).
- Inception (scope and requirements), CLAUDE.md, versioned roadmap, and testing strategy (#1, #2, #41, #42).
- How to register the GitHub App for the device flow (`docs/github-auth.md`, #62).
- NFR-09 observability added to the inception (#58).
- Decisions: macOS and Linux for the MVP (0001, #44); Claude as the LLM with no embeddings and Whisper `small` (0002, #49); OpenTelemetry metrics with export off by default (0004, #58).

[Unreleased]: https://github.com/ariel17/oracle/commits/main
