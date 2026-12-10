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
| TTS | Piper voices through sherpa-onnx (decision 0005); one sentence per call, word positions estimated |
| LLM | Cloud API, behind a port |
| Persistence | SQLite + on-disk vector index |
| IPC | Length-prefixed frames over the backend's stdin/stdout ([`docs/ipc.md`](docs/ipc.md)) |

## Layout

```
app/                 Electron (TypeScript)
  src/main/          main process: window, backend lifecycle, IPC handlers
  src/preload/       the only API the renderer gets (window.oracle)
  src/renderer/      UI (plain script, no Node access)
  src/shared/        types shared by main, preload and renderer
  e2e/               Playwright end-to-end tests
backend/             Go
  cmd/oracle-backend/  backend binary
  internal/
    domain/          data model (inception §10); standard library only
    core/            orchestrator (state machine, cursor, depth stack); depends on domain and ports
    spec/            Markdown → segments and sentences (FR-02), base/head diff (FR-14)
    speech/          engine-agnostic speech helpers: estimated word marks (decision 0005)
    session/         one walkthrough for the app: loads a spec, wires core to ports, IPC session messages
    ports/           interfaces: STT, TTS, LLM, SpecSource, Store, Clock, Metrics, Secrets
      fakes/         in-memory fake for every port, for tests
      storetest/     contract suite every Store implementation must pass
    adapters/        one package per implementation (stdioipc, anthropic, replay, localfile, github, keychain, sysclock; whispercpp, sqlite, tts to come)
docs/                inception and decisions
```

Electron and the backend talk over the backend's stdin/stdout with length-prefixed frames (`adapters/stdioipc`, `app/src/main/protocol.ts`, [`docs/ipc.md`](docs/ipc.md)). stdout carries frames only; the backend logs to stderr and exits when its stdin closes.

## Commands

Requires Go (version in `backend/go.mod`) and Node 22.

| Command | What it does |
| --- | --- |
| `make deps` | Install app dependencies (`npm ci`) |
| `make build` | Build the backend binary into `backend/bin/` and the app into `app/dist/` |
| `make dev` | Build and open the app |
| `make lint` | `gofmt`, `go vet`, ESLint, type checks, and `go mod tidy` drift |
| `make coverage` | Fails if `internal/core` drops below 80% line coverage |
| `make staticcheck` | `staticcheck` on the backend (bugs `go vet` misses) |
| `make vulncheck` | `govulncheck`: known vulnerabilities reachable from the backend's code |
| `make test` | Unit tests: Go with `-race`, and Vitest |
| `make test-integration` | Go integration tests (`integration` build tag) |
| `make test-e2e` | Playwright end-to-end tests against the built app (uses `xvfb-run` on Linux without a display) |

## Architecture rules

- **Hexagonal.** `core` never imports adapters or provider SDKs; it depends only on `domain` and `ports`. `ports` depends only on `domain`. Each provider (whisper.cpp, LLM, GitHub, SQLite, TTS) is an adapter. Import tests in each package enforce this.
- **Streaming ports** return `iter.Seq2[T, error]`: the stream ends on exhaustion, when the caller breaks, or after one error (`ctx.Err()` on cancellation). See the package doc in `ports`.
- **Fakes for tests.** Every port has an in-memory fake. Orchestrator tests never touch the network, audio, or models.
- **Cancellation.** Every in-flight generation (LLM, TTS) receives a `context.Context`. Barge-in cancels that context; nothing may keep speaking or generating afterwards.
- **Audio cut is local.** VAD and TTS muting live in Electron and don't wait for the backend (NFR-01: ≤ 250 ms p95).
- **Voice controls only the spec walkthrough.** Picking the project, PR, spec, or mode is manual UI; don't add voice intents for it.
- **Metrics.** Every new feature records its metrics through `ports.Metrics` (decision 0004): latency of anything on a user-facing path, counts of outcomes, and errors by component. Add each new metric to the catalog in `ports/metrics.go` first; attribute values are short identifiers from closed sets, never spec text, transcriptions, repo names or tokens. Tests use `fakes.Metrics` and fail on catalog violations. `core` never imports OpenTelemetry.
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
- Electron ↔ backend over the real stdio pipes: framing, latency, and audio throughput.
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
- The `lint` job also runs `make coverage`, `make staticcheck`, and `make vulncheck`, so they're part of the required `lint` check.
- CI (`.github/workflows/ci.yml`) runs lint, unit, integration, and end-to-end tests on every PR, on macOS and Linux, plus on every push to `main` and nightly. All of them are required checks: a PR merges only when every one is green.
- Don't add path filters to required jobs: a skipped required check blocks the merge.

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
4. PR referencing the issue (`Closes #n`) and the inception IDs, saying which test levels it adds. Set the PR's milestone to the version it ships in.
5. Add a line to `CHANGELOG.md` under **Unreleased** (Added, Changed, Fixed, Removed, Security, Documentation) in the same PR, with the issue and PR numbers.
6. If scope changes, the same PR (or an earlier one) updates `docs/inception.md`.

## Releases

Each version is a milestone. When every issue in it is closed: move **Unreleased** in `CHANGELOG.md` to `## [X.Y.Z] - YYYY-MM-DD`, tag that commit `vX.Y.Z`, publish a GitHub release with the same notes, close the milestone, and update `ROADMAP.md`. `main.version` in the backend and `version` in `app/package.json` match the tag.
