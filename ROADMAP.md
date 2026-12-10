# Roadmap

Oracle's roadmap by version. Scope and requirements live in [`docs/inception.md`](docs/inception.md); each version maps to a GitHub milestone, and each row to an issue. What each version shipped is in [`CHANGELOG.md`](CHANGELOG.md).

Within a version, issues are grouped in stages by dependency: everything in a stage depends only on earlier stages, so issues in the same stage can be worked in parallel. Dates are not set yet.

| Version | Milestone | Theme | Issues |
| --- | --- | --- | --- |
| v0.1.0 | [v0.1.0 — MVP](https://github.com/ariel17/oracle/milestone/1) | Personal-use MVP: walk a spec from a GitHub PR by voice, interrupt it, and get faithful explanations. | 28 |
| v0.2.0 | [v0.2.0 — Phase 2](https://github.com/ariel17/oracle/milestone/2) | Review workflow: PR comments as evidence, prefetch, notes, exportable summary, session resume, shortcuts, all operating systems. | 8 |
| v0.3.0 | [v0.3.0 — Phase 3](https://github.com/ariel17/oracle/milestone/3) | Evidence beyond the spec: ADRs, tickets and repo code, plus gap and contradiction detection. | 2 |

## v0.1.0 — MVP

Personal-use MVP: walk a spec from a GitHub PR by voice, interrupt it, and get faithful explanations.

**Done when:** Walk through 3 real specs over 15 pages and prefer it to reading them; NFR-01..NFR-05 met or gaps documented (#30).

| Stage | Issue | Area | Type | Requirements | Depends on |
| --- | --- | --- | --- | --- | --- |
| 1 | #3 Decision: target operating system for the MVP | - | spike | NFR-08 | - |
| 1 | #4 Decision: LLM provider and Whisper model size | llm, speech | spike | NFR-02, NFR-06 | - |
| 1 | #5 Scaffold the monorepo: Electron app and Go backend | electron, backend | setup | - | - |
| 2 | #6 Electron ↔ backend IPC over the child process's pipes | electron, backend | feature | NFR-07 | #5 |
| 2 | #7 Backend core: domain model and ports with in-memory fakes | backend | feature | - | #5 |
| 2 | #22 Spike: choose a local TTS engine with per-word timestamps | speech | spike | FR-06, NFR-02 | #3 |
| 3 | #8 SQLite store and on-disk vector index | storage, backend | feature | NFR-06 | #7 |
| 3 | #9 GitHub authentication: device flow, token, and gh reuse | github, backend | feature | FR-11, NFR-07 | #6 |
| 3 | #13 Local file source: Markdown and PDF | backend, electron | feature | FR-01 | #7 |
| 3 | #14 Spec segmentation into sections and paragraphs | backend | feature | FR-02 | #7 |
| 3 | #15 LLM adapter: streaming, structured output, and cancellation | llm, backend | feature | NFR-02, NFR-06 | #7, #4 |
| 3 | #20 Audio capture in Electron: echo cancellation, VAD, and PCM streaming | electron, speech | feature | FR-04, NFR-05 | #6 |
| 3 | #21 STT adapter: whisper.cpp via Go bindings | speech, backend | feature | NFR-02 | #7, #4, #3 |
| 3 | #24 Orchestrator: session state machine, cursor, and depth stack | backend | feature | FR-03, FR-07, FR-09 | #7 |
| 4 | #10 Projects: add GitHub repos and the project picker screen | github, electron | feature | FR-12 | #9, #8 |
| 4 | #16 Preprocessing pipeline: claims, glossary, summary, reference graph, embeddings | llm, backend | feature | NFR-04 | #14, #15, #8 |
| 4 | #23 TTS adapter and playback with per-word position tracking | speech, electron, backend | feature | FR-03, NFR-03 | #22, #20 |
| 4 | #25 Intent detector for voice commands | llm, backend | feature | FR-05, FR-09 | #15, #21 |
| 4 | #26 Question anchoring to the interrupted sentence | backend | feature | FR-06 | #24 |
| 5 | #11 Open PR list per project | github, electron | feature | FR-12 | #10 |
| 5 | #17 Explanation engine: structured explanations with verified origins | llm, backend | feature | FR-03, FR-08 | #16 |
| 5 | #27 Barge-in: cut the audio locally and cancel in-flight generation | electron, backend, speech | feature | FR-04, NFR-01 | #20, #23, #24 |
| 6 | #12 Load a PR's specs: detect spec files and fetch base and head content | github, backend | feature | FR-01, FR-13 | #11, #7 |
| 6 | #18 Convert non-speakable content: tables, code, acronyms | llm | feature | FR-10 | #17 |
| 6 | #29 Latency instrumentation and session metrics | backend, electron | quality | NFR-01, NFR-02, NFR-03, NFR-04, NFR-05 | #27 |
| 7 | #19 Changes-only mode: paragraph-level diff between base and head | backend | feature | FR-14 | #12, #14 |
| 7 | #28 Session screen: walkthrough view and manual controls | electron | feature | FR-03, FR-09 | #24, #12 |
| 7 | #30 MVP evaluation: faithfulness check and exit criterion | llm | quality | FR-08 | #17, #27, #29 |

### MVP dependency graph

```mermaid
flowchart LR
  subgraph S0["Stage 1"]
    I3["#3 Decision: target operating system"]
    I4["#4 Decision: LLM provider"]
    I5["#5 Scaffold the monorepo"]
  end
  subgraph S1["Stage 2"]
    I6["#6 Electron ↔ backend IPC over the child process's pipes"]
    I7["#7 Backend core"]
    I22["#22 Spike: local TTS engine"]
  end
  subgraph S2["Stage 3"]
    I8["#8 SQLite store and on-disk vector index"]
    I9["#9 GitHub authentication"]
    I13["#13 Local file source"]
    I14["#14 Spec segmentation into sections and paragraphs"]
    I15["#15 LLM adapter"]
    I20["#20 Audio capture in Electron"]
    I21["#21 STT adapter"]
    I24["#24 Orchestrator"]
  end
  subgraph S3["Stage 4"]
    I10["#10 Projects"]
    I16["#16 Preprocessing pipeline"]
    I23["#23 TTS adapter and playback with per-word position tracking"]
    I25["#25 Intent detector for voice commands"]
    I26["#26 Question anchoring to the interrupted sentence"]
  end
  subgraph S4["Stage 5"]
    I11["#11 Open PR list per project"]
    I17["#17 Explanation engine"]
    I27["#27 Barge-in"]
  end
  subgraph S5["Stage 6"]
    I12["#12 Load a PR's specs"]
    I18["#18 Convert non-speakable content"]
    I29["#29 Latency instrumentation and session metrics"]
  end
  subgraph S6["Stage 7"]
    I19["#19 Changes-only mode"]
    I28["#28 Session screen"]
    I30["#30 MVP evaluation"]
  end
  I5 --> I6
  I5 --> I7
  I7 --> I8
  I6 --> I9
  I9 --> I10
  I8 --> I10
  I10 --> I11
  I11 --> I12
  I7 --> I12
  I7 --> I13
  I7 --> I14
  I7 --> I15
  I4 --> I15
  I14 --> I16
  I15 --> I16
  I8 --> I16
  I16 --> I17
  I17 --> I18
  I12 --> I19
  I14 --> I19
  I6 --> I20
  I7 --> I21
  I4 --> I21
  I3 --> I21
  I3 --> I22
  I22 --> I23
  I20 --> I23
  I7 --> I24
  I15 --> I25
  I21 --> I25
  I24 --> I26
  I20 --> I27
  I23 --> I27
  I24 --> I27
  I24 --> I28
  I12 --> I28
  I27 --> I29
  I17 --> I30
  I27 --> I30
  I29 --> I30
```

## v0.2.0 — Phase 2

Review workflow: PR comments as evidence, prefetch, notes, exportable summary, session resume, shortcuts, all operating systems.

**Done when:** A full PR review done with Oracle ends in a summary pasted on the PR; signed installers for every supported OS.

| Stage | Issue | Area | Type | Requirements | Depends on |
| --- | --- | --- | --- | --- | --- |
| 1 | #31 Prefetch the next paragraph's explanation | backend, llm | feature | FR-15, NFR-03 | #17, #24 |
| 1 | #32 Voice notes attached to the paragraph | backend | feature | FR-16 | #25, #26 |
| 1 | #34 Resume a session and offer to walk only what changed | backend, github | feature | FR-18 | #19, #8 |
| 1 | #35 Use PR review comments as evidence for the "why" | github, llm | feature | FR-19 | #17, #12 |
| 1 | #36 Keyboard shortcuts for everything outside the walkthrough | electron | feature | FR-20 | #28, #11 |
| 1 | #37 Adapt the technical level to the user | llm | feature | FR-21 | #17 |
| 1 | #38 Support and installers for the remaining operating systems | electron | setup | NFR-08 | #5, #21 |
| 2 | #33 Exportable session summary for the PR review | llm, electron | feature | FR-17 | #32 |

## v0.3.0 — Phase 3

Evidence beyond the spec: ADRs, tickets and repo code, plus gap and contradiction detection.

**Done when:** Explanations cite ADRs or issues with verified links; seeded contradictions are found.

| Stage | Issue | Area | Type | Requirements | Depends on |
| --- | --- | --- | --- | --- | --- |
| 1 | #39 Use ADRs, tickets, and repo code as evidence | github, llm | feature | FR-22 | #35 |
| 1 | #40 Flag gaps: unjustified decisions and contradictions | llm | feature | FR-23 | #16 |

## Versioning

- Each version is a milestone; a version ships when all its issues are closed and its *done when* criterion holds.
- Patch releases (`v0.1.x`) carry fixes only; new scope goes to the next minor version.
- Moving an issue between versions or adding scope is done in a PR that updates this file and, when requirements change, `docs/inception.md`.
