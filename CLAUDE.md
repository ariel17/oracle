# CLAUDE.md

Guide for working on this repo with Claude.

## What it is

Oracle is a desktop app that walks through a spec from a GitHub PR by voice, paragraph by paragraph, explains what it states and why, and can be interrupted ("why?", "give me an example") to go deeper on the sentence that was playing.

## Source of requirements

- `docs/inception.md` is the source of truth for scope. Read it before implementing anything new.
- Requirements have IDs (`FR-xx`, `NFR-xx`). Every issue and PR references the IDs it covers.
- If a task contradicts the inception or needs something it doesn't cover, don't settle it in code: propose the change in a PR against `docs/inception.md` or raise it as a question on the issue.
- Don't add functionality outside the current version. `ROADMAP.md` maps versions (`v0.1.0`, `v0.2.0`, …) to milestones and issues, ordered by dependency.

## Stack

| Layer | Technology |
| --- | --- |
| UI and audio | Electron (renderer): `getUserMedia` with echo cancellation, VAD, playback |
| Backend | Go, child process of Electron |
| STT | whisper.cpp via Go bindings |
| TTS | Local engine, to be decided (must provide per-word timestamps) |
| LLM | Cloud API, behind a port |
| Persistence | SQLite + on-disk vector index |
| IPC | Localhost WebSocket with a per-launch token |

## Planned layout

```
app/        Electron: main, preload, and renderer (UI + audio)
backend/    Go
  cmd/      backend binary
  internal/
    core/      domain and orchestrator (state machine, cursor, depth stack)
    ports/     interfaces: STT, TTS, LLM, SpecSource, Store
    adapters/  whispercpp, llm, github, localfile, sqlite, tts
docs/       inception and decisions
```

Once the scaffolding exists, update this section and add the build, test, and lint commands.

## Architecture rules

- **Hexagonal.** `core` never imports adapters or provider SDKs; it depends only on `ports`. Each provider (whisper.cpp, LLM, GitHub, SQLite, TTS) is an adapter.
- **Fakes for tests.** Every port has an in-memory fake. Orchestrator tests never touch the network, audio, or models.
- **Cancellation.** Every in-flight generation (LLM, TTS) receives a `context.Context`. Barge-in cancels that context; nothing may keep speaking or generating afterwards.
- **Audio cut is local.** VAD and TTS muting live in Electron and don't wait for the backend (NFR-01: ≤ 250 ms p95).
- **Voice controls only the spec walkthrough.** Picking the project, PR, spec, or mode is manual UI; don't add voice intents for it.
- **Faithfulness.** Every reason the system speaks carries an origin (`spec`, `deduction`, `pr`, `inference`). A `spec` or `pr` citation that doesn't verify is downgraded to `inference`. Never relax this rule to make an explanation "sound better".

## Go

- Wrap errors with context (`fmt.Errorf("...: %w", err)`); no `panic` outside `main`.
- Goroutines are always tied to a `context.Context` and have a clear owner responsible for stopping them.
- Table-driven tests; `go test -race` for anything touching the orchestrator.
- No global state; dependencies via constructors.

## Electron

- `contextIsolation` on and `nodeIntegration` off in the renderer; expose only what's needed through `preload`.
- The renderer never talks to GitHub or the LLM: everything goes through the backend.

## Security and privacy

- Never log tokens, spec content, or full transcriptions.
- The GitHub token goes to the OS keychain, never to files or persisted environment variables.
- Read-only GitHub access.

## Language

- Everything in the repo is in English: docs, code, identifiers, logs, commits, issues, and PRs.
- The app's MVP voice language is Spanish (see the inception); that's product content, not repo language.
- Commits use a type prefix (`feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `chore:`).

## Workflow

1. Take an issue; confirm which `FR`/`NFR` it covers.
2. Branch `type/short-description` (for example `feat/barge-in`).
3. PR referencing the issue (`Closes #n`) and the inception IDs.
4. If scope changes, the same PR (or an earlier one) updates `docs/inception.md`.
