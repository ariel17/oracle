# Oracle — Inception: conversational voice reader for specs

> Status: draft for discussion · Date: 2026-12-08 · Author: @ariel17
>
> This document is the project's source of requirements. Issues reference its IDs (`FR-xx`, `NFR-xx`). Scope changes are made through PRs against this file.

## 1. Problem

Reading a spec is slow and passive. Decisions show up as statements, and the reasoning is implicit or scattered across other sections. In a PR review this gets worse: the reviewer has to rebuild why each thing was decided, often from the PR discussion.

## 2. Vision

A desktop app that walks through a spec from a GitHub PR by voice, paragraph by paragraph. For each one it explains what it states, how that conclusion is reached, and what it assumes. The user can interrupt at any moment ("why?", "give me an example", "simpler") and the explanation expands on the sentence that was playing.

**Guiding principle: faithfulness over fluency.** Specs often don't say why something was decided. The system always says out loud whether something comes from the spec, is deduced from other sections, or is its own inference.

## 3. Goals and non-goals

### Goals

1. Understand a 10 to 30 page spec without looking at the screen, with headphones.
2. Explain each paragraph in 20 to 45 seconds: what it states, why, and what it assumes.
3. Cut the audio in under 250 ms when the user speaks, and resume from the interrupted sentence.
4. Go deeper by levels: each "why?" goes one level down on the same point; "continue" returns to the walkthrough.
5. Always label the origin of each reason: spec, another section, PR comment, or inference.
6. End with a session summary of questions and notes, ready to paste as a review comment.

### Non-goals

- Editing the spec or posting comments on the PR (the summary is copied by hand).
- Multi-user sessions or team review.
- Writing new specs.
- Working offline: GitHub and the LLM require network access.
- Voice control outside the spec walkthrough (see §4.1).

## 4. User experience

### 4.1 Interaction principle

**Voice controls only the spec walkthrough.** Choosing the project, PR, spec and mode, exporting the summary, or resuming a session is done by hand in the UI.

### 4.2 Session flow

1. **Project.** The app opens on the project picker. A project is a GitHub repo the user adds once (owner/repo and, optionally, the paths where specs live). It preselects the last one used.
2. **PR.** List of the project's open PRs (see §6.2). The user picks one.
3. **Spec.** If the PR changes more than one spec, the user picks one, and also the mode: *full document* or *changes only*.
4. **Walkthrough.** For each paragraph: read or paraphrase it, explain it, and pause for 1.5 s, which is the natural window for questions.
5. **Wrap-up.** When finished or on request, it produces a written summary of key decisions, the user's questions, and notes.

Opening a local Markdown or PDF file is a secondary menu option.

### 4.3 Reading modes

| Mode | What it does | When |
| --- | --- | --- |
| Explain only (default) | Paraphrases and explains without reading the text | Tackles the tedium |
| Read and explain | Reads verbatim, then explains | Short or critical specs |
| Skim | One or two sentences per paragraph, no justification | First pass |
| Changes only | Walks only new or modified paragraphs in the PR | Second review pass |

### 4.4 Voice commands

Understood as natural language. All of them act on the current spec. The MVP voice language is Spanish; the examples below are in English for readability.

| Intent | Examples | What it does |
| --- | --- | --- |
| `why` | "why?", "where does that come from?" | Goes one level deeper on the interrupted sentence |
| `example` | "give me an example" | Gives a concrete case of the current point |
| `simplify` | "simpler", "I didn't get it" | Rephrases with less jargon |
| `alternatives` | "what other options were there?" | Alternatives and why they were discarded, if the spec says |
| `free_question` | any other question about the content | Answers using the spec as context |
| `continue` | "go on", "ok" | Returns to the walkthrough where it stopped |
| `repeat` | "repeat", "what?" | Repeats the last sentence or explanation |
| `navigate` | "go back", "jump to security" | Moves the cursor within the spec |
| `note` | "note that we need to discuss this" | Saves a note attached to the paragraph |
| `pause` | "stop", "wait" | Pauses without losing the position |
| `noise` | "uh-huh", a cough, background talk | Does not interrupt; resumes right away |

### 4.5 Example

> **System:** This paragraph decides that events are processed with at-least-once delivery and idempotent consumers. The spec justifies it in section 3: losing a payment is worse than processing it tw…
>
> **User:** Why not exactly-once?
>
> **System:** The spec doesn't discuss it. A likely reason is that exactly-once across services requires distributed transactions or a broker that guarantees it, which adds latency and coupling. Shall I continue with the paragraph?
>
> **User:** Go on.
>
> **System:** …processing it twice, as long as the consumer detects duplicates by event id.

## 5. Functional requirements

| ID | Requirement | Phase |
| --- | --- | --- |
| FR-01 | Ingest specs from a GitHub PR and from local Markdown and PDF files | MVP |
| FR-02 | Segment into sections and paragraphs; treat tables, lists and code blocks as units | MVP |
| FR-03 | Read or paraphrase each paragraph and explain it according to the selected mode | MVP |
| FR-04 | Detect the user's voice while the system speaks and cut the audio (barge-in) | MVP |
| FR-05 | Classify what the user said into an intent; ignore noise and filler words | MVP |
| FR-06 | Anchor each question to the sentence being spoken at the moment of interruption | MVP |
| FR-07 | Go deeper by levels with a stack: each "why?" pushes, "continue" clears the stack and resumes | MVP |
| FR-08 | Label each reason with its origin: spec (with section), cross-section deduction, PR comment, or inference | MVP |
| FR-09 | Navigate by voice within the spec: previous, next, go to section, repeat | MVP |
| FR-10 | Convert non-speakable content: describe tables, summarize code, expand acronyms on first use | MVP |
| FR-11 | Authenticate with GitHub (device flow or token) and access private repos | MVP |
| FR-12 | Configure projects (repos) and list their open PRs, flagging those that touch specs and those requesting the user's review | MVP |
| FR-13 | List the specs a PR changes and let the user pick one | MVP |
| FR-14 | Changes-only mode: walk new or modified paragraphs between base and head | MVP |
| FR-15 | Pre-generate the next paragraph's explanation while the current one plays | Phase 2 |
| FR-16 | Save voice notes attached to the paragraph | Phase 2 |
| FR-17 | Export a session summary ready to paste as a review comment | Phase 2 |
| FR-18 | Resume a session on another day; if the PR changed, offer to walk only what's new | Phase 2 |
| FR-19 | Use PR review comments as evidence for the "why" | Phase 2 |
| FR-20 | Keyboard shortcuts for everything outside the walkthrough | Phase 2 |
| FR-21 | Adapt the technical level to the user ("I'm a backend dev, don't explain what a queue is") | Phase 2 |
| FR-22 | Query other sources (ADRs, tickets, repo code) to justify with real evidence | Phase 3 |
| FR-23 | Flag gaps: unjustified decisions, contradictions between sections | Phase 3 |

## 6. GitHub integration

### 6.1 What it reads

| Data | Purpose | API |
| --- | --- | --- |
| Open PRs of the project, with files and requested reviews | PR list | GraphQL `repository.pullRequests(states: OPEN)` with `files` and `reviewRequests` |
| Files changed in the PR | Detect specs (`.md`, `.mdx`, `.adoc`, `.rst`, configurable paths) | `GET /repos/{owner}/{repo}/pulls/{n}/files` |
| Content at the head SHA | Text to walk through | `GET /repos/{owner}/{repo}/contents/{path}?ref={head_sha}` |
| Content at the base SHA | Changes-only mode | Same endpoint with `ref={base_sha}` |
| PR title and description | Context for explanations | `GET /repos/{owner}/{repo}/pulls/{n}` |
| Review and conversation comments | Evidence for the "why" (phase 2) | `GET .../pulls/{n}/comments`, `GET .../issues/{n}/comments` |

### 6.2 Open PR list

Each row shows number, title, author, last update, whether it's a draft, whether it requests the user's review, the specs it touches (with lines added and removed) and, if a session exists, the progress and whether the PR changed since. By default it shows only PRs that touch specs, with those requesting the user's review on top. Filters: all, my review only, by label. Refreshes on open, manually, or every 5 minutes while the window is visible. Operated with mouse and keyboard.

### 6.3 Changes-only mode

Compares base and head at paragraph level, not line level. Walks only new or modified paragraphs and, for each modified one, first says what changed. Unchanged paragraphs remain as context.

### 6.4 Review comments as evidence (phase 2)

Comments anchored to spec lines are mapped to segments. If they discuss a decision, the reason is cited with origin `pr`: "in the review someone asked why not Kafka, and the author replied that…".

### 6.5 Authentication

- GitHub OAuth device flow (no backend server needed) or a fine-grained token with read access to *Contents* and *Pull requests*.
- If `gh` is authenticated, offer to reuse that session.
- Token stored in the OS keychain.
- GitHub Enterprise Server with configurable base URL.

## 7. Architecture

### 7.1 Decisions

| Decision | Choice | Why |
| --- | --- | --- |
| Platform | Local desktop app | Barge-in doesn't depend on the network; internal specs stay on disk; no server to operate |
| Shell and audio | Electron | Ships Chromium with the same echo cancellation on every OS. System webviews (Tauri, Wails) have known bugs with simultaneous mic capture and playback |
| Backend | Go, as a child process of Electron | The orchestrator is all concurrency: several streams and constant cancellations |
| STT | whisper.cpp via Go bindings | Local, no external service |
| TTS | Piper voices through sherpa-onnx, from Go ([decision 0005](decisions/0005-tts.md)) | Synthesized one sentence at a time: sentence boundaries exact, word positions estimated within each sentence |
| LLM | Claude via the Anthropic Messages API, behind a port ([decision 0002](decisions/0002-models.md)) | Reasoning quality, structured outputs, prompt caching; provider stays swappable |
| Pipeline | Cascaded (STT → LLM → TTS), not speech-to-speech | Exact reading, per-word anchoring, and verifying each reason's origin before speaking |
| Persistence | SQLite + on-disk vector index | Local, no infrastructure |

### 7.2 Components

```mermaid
flowchart LR
  subgraph Electron["Electron: audio and UI"]
    MIC["Mic + AEC"] --> VAD["Local VAD<br/>cuts audio < 250 ms"]
    VAD --> PLAY["Player<br/>reports position"]
  end
  subgraph Go["Go backend"]
    ORQ["Orchestrator<br/>state machine<br/>cursor + depth stack<br/>prefetch"]
    STT["STT<br/>whisper.cpp"]
    INT["Intent detector"]
    EXP["Explanation engine"]
    TTS["Local TTS"]
    PRE["Preprocessing<br/>segments, glossary,<br/>summary, graph"]
    DB[("SQLite<br/>+ vector index")]
  end
  LLM(["LLM API"])
  GH(["GitHub API"])
  Electron <-- "stdin/stdout frames<br/>PCM + events" --> ORQ
  ORQ --> STT & INT & EXP & TTS
  INT & EXP & PRE --> LLM
  GH --> PRE --> DB
  ORQ --> DB
```

| Component | Responsibility | Runs in |
| --- | --- | --- |
| Audio and UI | Capture with `getUserMedia` and echo cancellation, VAD, playback, per-word position, screens | Electron (renderer) |
| Orchestrator | State machine, cursor, depth stack, prefetch, cancellation | Go backend |
| STT | Transcription at end of turn | whisper.cpp from Go |
| Intent detector | Classify the transcription | Small LLM via API |
| Explanation engine | Explanation JSON and conversion to spoken text | LLM via API |
| TTS | Sentence-by-sentence voice with word positions | Piper via sherpa-onnx, from Go |
| Preprocessing | Segment, extract, glossary, summary, graph | Goroutine in the backend |
| Store | Documents, cache, sessions, events | SQLite + vector index |

### 7.3 Backend details

- Electron starts the Go binary on launch; they talk over the child process's stdin/stdout with length-prefixed frames, with no listening port ([decision 0003](decisions/0003-stdio-ipc.md), [`docs/ipc.md`](ipc.md)).
- The microphone is processed in Chromium. Only 16 kHz PCM audio reaches the backend, and only while there is voice. TTS comes back one sentence at a time, with estimated word positions.
- Every in-flight generation (LLM or TTS) runs with its own `context.Context`; barge-in cancels it.
- Hexagonal architecture: the orchestrator at the core, with ports for STT, TTS, LLM, spec source and storage, and one adapter per implementation (whisper.cpp, LLM provider, GitHub, local file, SQLite). Fakes for tests.

## 8. Interruption model

Any user voice cuts the audio and moves the session to *Listening*; only then does the system decide whether it was a question, a command, or noise.

```mermaid
stateDiagram-v2
  state Walkthrough {
    Reading --> Explaining: done
    Explaining --> Window: done
    Window --> Reading: 1.5 s without voice / next paragraph
  }
  Walkthrough --> Listening: voice detected
  Listening --> Walkthrough: noise / resume
  Listening --> Answering: question
  Answering --> Listening: voice
  Answering --> Walkthrough: continue / resume
  Listening --> Paused: pause
  Paused --> Listening: voice
```

*Navigate* leaves *Listening* and enters *Reading* on another paragraph.

### 8.1 Barge-in sequence

1. **0 ms.** The VAD detects voice longer than 120 ms (filters clicks and bumps).
2. **< 50 ms.** Electron mutes TTS and sends the orchestrator the position: segment, sentence, and word.
3. **In parallel.** The orchestrator cancels the in-flight generation and TTS and stores the anchor.
4. **End of turn.** whisper.cpp transcribes and the intent detector classifies.
5. **Decision.** `noise` resumes from the start of the cut sentence; a question moves to *Answering*.

### 8.2 Anchoring

The anchor is the sentence that was playing when cut. If it was cut within its first 3 words, the anchor is the previous sentence. If the question names a concept, it is searched in the current paragraph and the 3 previous ones.

### 8.3 Depth stack

Each "why?" on the same anchor pushes a level, up to 3. A question about something else replaces the stack. "Continue" clears the stack and resumes from the start of the cut sentence.

## 9. Explanation generation

### 9.1 Preprocessing (once per spec)

1. Segment into a section → paragraph tree with stable ids.
2. Extract per paragraph: claims, decisions, requirements, and defined terms.
3. Global glossary and document summary (~300 words).
4. Reference graph: which paragraphs justify, contradict, or depend on which.
5. ~~Paragraph embeddings for free questions.~~ Deferred: for the MVP the whole spec goes into the model's context, cached with prompt caching ([decision 0002](decisions/0002-models.md)). Embeddings come back if specs outgrow the context window.

### 9.2 Context per explanation

The whole spec (cached across calls), current paragraph, section path, summary, graph neighbors, glossary entries, PR title and description, what was already explained in the session, and the user profile.

### 9.3 Structured output

```json
{
  "claim": "Events are delivered at-least-once",
  "reasons": [
    {"text": "Losing a payment is worse than duplicating it", "origin": "spec", "ref": "§3.2"},
    {"text": "Exactly-once requires costly coordination", "origin": "inference"}
  ],
  "assumptions": ["Consumers can be idempotent"],
  "alternatives": [],
  "confidence": "medium"
}
```

A second step turns it into text for the ear: sentences under 20 words, no lists or parentheses, with the origin spoken out loud.

### 9.4 Depth levels

| Level | What it answers |
| --- | --- |
| 0 | What the paragraph says and its main reason |
| 1 | Chain of reasoning and assumptions |
| 2 | Alternatives and the cost of each |
| 3 | First principles of the domain |

### 9.5 Faithfulness rules

- A reason with origin `spec` or `pr` must cite something that exists; if the citation doesn't verify, it is downgraded to `inference`.
- If the spec doesn't justify something, say so before inferring.
- Never attribute to the author an intention they didn't write.
- With low confidence, say so and offer to keep it as a note.

## 10. Data model

| Entity | Key fields | Notes |
| --- | --- | --- |
| Project | id, host, owner, repo, spec paths, order | Basis for the PR list |
| Document | id, title, source type (file, PR), content hash, summary, glossary | The hash invalidates the cache |
| PRSource | document_id, project_id, number, path, base SHA, head SHA, title, description | GitHub specs |
| PRComment | prsource_id, author, body, line, segment_id, thread, date | Phase 2 |
| Segment | id, document_id, section path, order, type, text, change status, claims, embedding | Reading unit |
| Reference | source_id, target_id, type (justifies, depends, contradicts) | Graph |
| Explanation | segment_id, level, mode, profile, json, spoken text, word timestamps | Cache |
| Session | id, document_id, cursor, depth stack, mode, seen SHA, status | Resume and detect changes |
| Event | session_id, timestamp, type, transcription, anchor, latencies | Summary and metrics |

## 11. Non-functional requirements

| ID | Metric | p50 | p95 |
| --- | --- | --- | --- |
| NFR-01 | User voice → system audio cut | 150 ms | 250 ms |
| NFR-02 | End of question → first audio of the answer | 1.2 s | 2.5 s |
| NFR-03 | End of a paragraph → start of the next (with prefetch) | 0.3 s | 0.8 s |
| NFR-04 | 30-page spec → ready to start | 20 s | 60 s |
| NFR-05 | False interruptions from noise or echo | < 1 per 30 min | |

- **NFR-06 Privacy:** spec, index and sessions on local disk, with the option to delete them. Only the text the LLM needs goes to the cloud, with a provider that doesn't train on the data. Audio is not stored.
- **NFR-07 Security:** read-only GitHub access; token in the OS keychain; IPC over the child process's pipes, with no listening port.
- **NFR-09 Observability:** the backend instruments its metrics with OpenTelemetry: the NFR-01..NFR-05 latencies as histograms, plus LLM calls (count, latency, input/output/cached tokens), STT and TTS latency, cache hits, and errors by component. Export is off by default; it turns on with the standard `OTEL_EXPORTER_OTLP_*` environment variables (OTLP to a collector the user runs). Metric names and attributes carry no spec text, transcriptions, repo names or tokens (NFR-06). The local p50/p95 report (#29) reads the same measurements and needs no collector.
- **NFR-08 Platform:** the MVP targets macOS and Linux (see [`docs/decisions/0001-mvp-os.md`](decisions/0001-mvp-os.md)); Windows comes in phase 2.

## 12. Risks

| Risk | Impact | Mitigation |
| --- | --- | --- |
| The LLM invents reasons and presents them as the spec's | High | Structured output with origin, citation verification, saying "the spec doesn't justify this" |
| False barge-in from noise, echo, or an "uh-huh" | Medium | AEC, minimum voice duration, `noise` intent that resumes silently |
| Question anchored to the wrong sentence | Medium | Anchoring rules and concept search in recent paragraphs |
| Explanations as long as the spec itself | High | 45 s limit per paragraph, skim mode, measure drop-off |
| High latency on questions | Medium | Level-1 prefetch, streaming, bridge phrase if it takes over 1 s |
| LLM cost per session | Low to medium | Cache per document and level; small model for intents |

## 13. Open questions

- [ ] Default mode: read or explain only? Proposal: *explain only*; validate with 3 real specs.
- [x] Which local TTS engine? Piper (`es_MX-claude-high` by default, `es_AR-daniela-high` when fast enough) through sherpa-onnx; word positions estimated per sentence ([decision 0005](decisions/0005-tts.md)).
- [x] Which Whisper model size and which LLM provider? Claude for the LLM; Whisper `small` (multilingual, quantized) as the starting model, measured in #21 ([decision 0002](decisions/0002-models.md)).
- [x] Which operating system does the MVP start with? macOS and Linux ([decision 0001](decisions/0001-mvp-os.md)).
- [ ] Is a wake word needed, or is talking over the system enough?
- [ ] Languages: MVP voice in Spanish; English specs explained in Spanish seems the most common case.

## 14. Phased plan

1. **MVP (personal use).** Electron + Go backend, whisper.cpp, LLM via API. Projects, open PR list, specs of a PR, and changes-only mode. Barge-in, intents `why`, `continue`, `repeat`, `navigate`, `simplify`, levels 0 to 2, origin of each reason. No session persistence. **Exit criterion:** walk through 3 real specs over 15 pages and prefer it to reading them.
2. **Phase 2.** Review comments as evidence, keyboard shortcuts, prefetch, notes, exportable summary, session resume, technical profile, Windows support.
3. **Phase 3.** ADRs, tickets and repo code as evidence; detection of gaps and contradictions.
