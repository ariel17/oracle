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
- Table-driven tests; `go test -race` for anything touching the orchestrator (see Testing).
- No global state; dependencies via constructors.

## Electron

- `contextIsolation` on and `nodeIntegration` off in the renderer; expose only what's needed through `preload`.
- The renderer never talks to GitHub or the LLM: everything goes through the backend.

## Testing

Every change ships with tests at the levels that apply. A PR without them is not done.

| Level | When it's required | What it covers | Tools |
| --- | --- | --- | --- |
| Unit | Always, for every change | One package or module in isolation; ports replaced by fakes | Go: `testing`, table-driven, `-race`. TypeScript: Vitest |
| Integration | When a change crosses module boundaries or touches an adapter | Behavior across modules with real local dependencies | Go tests under the `integration` build tag; Vitest for renderer ↔ preload |
| End-to-end | When a change affects a user-facing flow | The packaged app driven like a user | Playwright for Electron |

### Unit

- Next to the code: `*_test.go`, `*.test.ts`.
- No network, disk, audio devices, or models. Use the in-memory fakes for every port.
- Fast: the whole unit suite of each side runs in seconds.
- `internal/core` keeps at least 80% line coverage; elsewhere, coverage is a signal, not a goal.

### Integration

Covers the seams between modules. Examples:

- Orchestrator + SQLite store on a temp file.
- Electron ↔ backend over the real localhost WebSocket, including the per-launch token.
- whisper.cpp adapter with a small model and recorded WAV fixtures in Spanish.
- GitHub adapter against recorded HTTP fixtures (`httptest`), never the live API.
- LLM adapter against recorded responses, including streaming and cancellation.
- Barge-in path: a cancelled context stops LLM and TTS output with no stray chunks.

Live tests against real GitHub or the real LLM provider sit behind a separate `live` build tag, need explicit env vars, and never run in CI by default.

### End-to-end

Covers the flows in the inception (§4.2): project → PR → spec → walkthrough → interruption → resume, plus changes-only mode.

- Playwright drives the packaged Electron app.
- External services (GitHub, LLM) are replaced by recorded fixtures; the local pipeline (backend, store, whisper.cpp, TTS) is real.
- Voice input comes from WAV fixtures through Chromium's fake audio capture (`--use-fake-device-for-media-stream`, `--use-file-for-fake-audio-capture`).
- Assert on state transitions, captions, and origins shown in the UI; check latency NFRs with a tolerance and report the numbers.

### Fixtures

- Under `testdata/` on each side: sample specs, PR payloads, LLM responses, WAV files.
- Never real private specs, tokens, or recordings of real people other than the maintainer.

### Rules

- A bug fix starts with a failing test that reproduces it.
- Never skip, disable, or loosen a test to get green; fix the cause or open an issue and say so in the PR.
- CI runs unit and integration tests on every PR, and end-to-end tests on PRs that touch `app/` or a user-facing flow, plus nightly on `main`.
- Once the scaffolding exists, the commands are `make test`, `make test-integration`, and `make test-e2e` (update this line if they change).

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
3. Write the tests the change needs (see Testing): unit always, integration and end-to-end when they apply.
4. PR referencing the issue (`Closes #n`) and the inception IDs, saying which test levels it adds.
5. If scope changes, the same PR (or an earlier one) updates `docs/inception.md`.
