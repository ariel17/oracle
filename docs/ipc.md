# IPC between Electron and the backend

Electron's main process starts the Go backend as a child process and talks to it over the backend's **stdin** (app → backend) and **stdout** (backend → app). The backend writes logs to **stderr** only; stdout carries frames and nothing else. Why pipes and not a socket: [decision 0003](decisions/0003-stdio-ipc.md).

Implementations: `backend/internal/adapters/stdioipc` (Go) and `app/src/main/protocol.ts` (TypeScript). Both have tests for every rule below.

## Frames

```
+--------+----------------------+-------------------+
| kind   | length               | payload           |
| 1 byte | 4 bytes, big-endian  | `length` bytes    |
+--------+----------------------+-------------------+
```

| Kind | Value | Payload |
| --- | --- | --- |
| JSON | `0x01` | UTF-8 JSON message (below) |
| Audio | `0x02` | Audio header + PCM (below) |

- Maximum payload: 1 MiB. A larger frame is a protocol error; the stream can't be resynchronized, so the side that sees it stops.
- A stream that ends between frames is a clean shutdown. A stream that ends mid-frame is an error.
- The backend exits when its stdin closes, so it never outlives the app.

## Audio frames

```
+------------+------------+-------------+------------------------------+
| stream     | seq        | sample rate | PCM                          |
| uint32 BE  | uint32 BE  | uint32 BE   | int16 little-endian, mono    |
+------------+------------+-------------+------------------------------+
```

- `stream` identifies one utterance; `seq` counts frames within it from 0, so the receiver can detect gaps.
- Microphone audio goes to the backend at 16 kHz in 20 ms frames (320 samples), only while the VAD reports voice (#20).

## JSON messages

Every JSON frame is an object with a `type`. Requests carry an `id`, and the reply echoes it.

| Type | Direction | Fields | Meaning |
| --- | --- | --- | --- |
| `ready` | backend → app | `version`, `protocol` | First frame the backend sends. The app refuses a `protocol` different from its own. |
| `ping` | app → backend | `id` | Liveness and latency check |
| `pong` | backend → app | `id` | Reply to `ping` |
| `audio_stats` | both | `id`; reply `payload: {frames, samples, gaps}` | Audio received so far (diagnostics and tests) |
| `session_start` | app → backend | `id`, `payload: {path, mode}`; reply `ok` or `error` | Start walking a local spec (#28) |
| `session_control` | app → backend | `id`, `payload: {action}` (`pause`, `resume`, `next`, `previous`, `repeat`, `end`); reply `ok` or `error` | Manual controls; every voice command has one |
| `session_mode` | app → backend | `id`, `payload: {mode}`; reply `ok` or `error` | Restart the session in another reading mode at the current paragraph |
| `session_outline` | backend → app | `payload: {title, mode, items: [{id, sectionPath, type, preview}]}` | Sent when a session starts |
| `session_state` | backend → app | `payload: {state, segmentId, index, total, depth}` | Every orchestrator transition |
| `caption` | backend → app | `payload: {text, origin}` | Each sentence as it is spoken; origin is `spec`, `deduction`, `pr`, `inference`, or empty for prompts |
| `session_ended` | backend → app | `payload: {}` | The walkthrough finished or was ended |
| `barge_in` | app → backend | `payload: {generation, sentence, word, playing, cutMs}`; no reply | The app already muted TTS on voice onset (#27); where it was cut, and voice onset → mute in ms (NFR-01) |
| `error` | backend → app | `id` (if the request had one), `error` | The request couldn't be handled |

Protocol version: **1**. Any change to framing or to the meaning of an existing message bumps it; adding a message type doesn't.

## Measured

On the dev machine (integration tests in `backend/cmd/oracle-backend`): ping round trip p50 0.07 ms, p95 0.13 ms; 30,000 audio frames (10 minutes of 20 ms frames) sent in 0.2 s with no gaps.
