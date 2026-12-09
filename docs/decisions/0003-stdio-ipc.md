# 0003: IPC over the backend's stdin/stdout instead of a localhost WebSocket

- Status: accepted (taken without a meeting; revisit freely)
- Date: 2026-12-09
- Issue: #6
- Requirements: NFR-01, NFR-07

## Context

The inception had Electron and the Go backend talking over a localhost WebSocket protected by a per-launch token (§7.3). Electron already starts the backend as a child process, and the scaffold (#5) talks to it over stdin/stdout. A WebSocket also needs a third-party Go library, which the current development environment can't download.

## Decision

Keep the pipes and frame them: 1 byte kind, 4 bytes big-endian length, payload. JSON frames carry control messages and audio frames carry PCM with a stream id and sequence number. The protocol is in [`docs/ipc.md`](../ipc.md).

## Why

| | Localhost WebSocket | stdio pipes |
| --- | --- | --- |
| Exposure | A port any local process can connect to; needs a token | No port; only the parent process holds the pipes |
| Lifecycle | Backend must notice the app is gone | Backend exits when stdin closes |
| Dependencies | WebSocket library on both sides | Standard library only |
| Latency | Sub-millisecond | Sub-millisecond (measured p95 0.13 ms) |

The pipes are simpler and strictly safer, at no cost in latency or throughput for 16 kHz mono audio.

## Consequences

- NFR-07's "local WebSocket with a per-launch token" becomes "IPC over the child process's pipes, with no listening port".
- Only the Electron main process talks to the backend. The renderer reaches it through `preload` and main, as before.
- If a second client ever needs the backend (a CLI, a debugger), it gets its own transport adapter; the core doesn't change.
