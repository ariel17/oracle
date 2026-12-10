// Framed protocol with the Go backend over its stdin/stdout (decision 0003,
// docs/ipc.md). Each frame: 1 byte kind, 4 bytes big-endian payload length,
// then the payload. JSON frames carry control messages; audio frames carry PCM.

export const KIND_JSON = 0x01;
export const KIND_AUDIO = 0x02;
export const PROTOCOL_VERSION = 1;
export const MAX_FRAME_SIZE = 1 << 20;
const HEADER_SIZE = 5;
const AUDIO_HEADER_SIZE = 12;

export interface Frame {
  kind: number;
  payload: Buffer;
}

export function encodeFrame(kind: number, payload: Buffer): Buffer {
  if (payload.length > MAX_FRAME_SIZE) {
    throw new Error(`frame too large: ${payload.length} bytes`);
  }
  const header = Buffer.alloc(HEADER_SIZE);
  header.writeUInt8(kind, 0);
  header.writeUInt32BE(payload.length, 1);
  return Buffer.concat([header, payload]);
}

export function encodeJson(message: unknown): Buffer {
  return encodeFrame(KIND_JSON, Buffer.from(JSON.stringify(message), "utf8"));
}

export function encodeAudio(stream: number, seq: number, sampleRate: number, pcm: Buffer): Buffer {
  const header = Buffer.alloc(AUDIO_HEADER_SIZE);
  header.writeUInt32BE(stream >>> 0, 0);
  header.writeUInt32BE(seq >>> 0, 4);
  header.writeUInt32BE(sampleRate >>> 0, 8);
  return encodeFrame(KIND_AUDIO, Buffer.concat([header, pcm]));
}

/** Reassembles frames from arbitrarily split stdout chunks. */
export class FrameDecoder {
  private buffer: Buffer = Buffer.alloc(0);

  /** Adds a chunk and returns every frame now complete. Throws on a frame over MAX_FRAME_SIZE. */
  push(chunk: Buffer): Frame[] {
    this.buffer = this.buffer.length === 0 ? chunk : Buffer.concat([this.buffer, chunk]);
    const frames: Frame[] = [];
    while (this.buffer.length >= HEADER_SIZE) {
      const length = this.buffer.readUInt32BE(1);
      if (length > MAX_FRAME_SIZE) {
        throw new Error(`frame too large: ${length} bytes`);
      }
      if (this.buffer.length < HEADER_SIZE + length) break;
      frames.push({
        kind: this.buffer.readUInt8(0),
        payload: this.buffer.subarray(HEADER_SIZE, HEADER_SIZE + length),
      });
      this.buffer = this.buffer.subarray(HEADER_SIZE + length);
    }
    return frames;
  }
}

export type BackendMessage =
  | { type: "ready"; version: string; protocol: number }
  | { type: "pong"; id: string }
  | { type: "audio_stats"; id: string; payload: unknown }
  | { type: "error"; id?: string; error: string }
  | { type: "ok"; id: string }
  | { type: SessionEventType; payload: unknown };

/** Session messages the backend pushes; forwarded to the renderer as-is (#28). */
export const SESSION_EVENTS = ["session_outline", "session_state", "caption", "session_ended"] as const;
export type SessionEventType = (typeof SESSION_EVENTS)[number];

export type Status = BackendStatus;

/** Parses the payload of a JSON frame; returns null for anything unrecognized. */
export function parseMessage(payload: Buffer | string): BackendMessage | null {
  let raw: unknown;
  try {
    raw = JSON.parse(payload.toString());
  } catch {
    return null;
  }
  if (typeof raw !== "object" || raw === null) return null;
  const m = raw as Record<string, unknown>;
  const id = typeof m.id === "string" ? m.id : undefined;
  switch (m.type) {
    case "ready":
      return typeof m.version === "string" && typeof m.protocol === "number"
        ? { type: "ready", version: m.version, protocol: m.protocol }
        : null;
    case "pong":
      return { type: "pong", id: id ?? "" };
    case "audio_stats":
      return { type: "audio_stats", id: id ?? "", payload: m.payload };
    case "error":
      return { type: "error", id, error: typeof m.error === "string" ? m.error : "unknown error" };
    case "ok":
      return { type: "ok", id: id ?? "" };
    default:
      if ((SESSION_EVENTS as readonly unknown[]).includes(m.type)) {
        return { type: m.type as SessionEventType, payload: m.payload };
      }
      return null;
  }
}

export type LifecycleEvent =
  | { kind: "message"; message: BackendMessage }
  | { kind: "exit"; code: number | null }
  | { kind: "spawn-error"; error: string }
  | { kind: "protocol-error"; error: string };

/** Next backend status after a lifecycle event. */
export function nextStatus(prev: Status, event: LifecycleEvent): Status {
  switch (event.kind) {
    case "message":
      if (event.message.type !== "ready") return prev;
      if (event.message.protocol !== PROTOCOL_VERSION) {
        return {
          state: "error",
          version: event.message.version,
          error: `protocol mismatch: backend speaks v${event.message.protocol}, app speaks v${PROTOCOL_VERSION}`,
        };
      }
      return { state: "ready", version: event.message.version };
    case "exit":
      return { state: "error", version: prev.version, error: `backend exited (code ${event.code ?? "signal"})` };
    case "spawn-error":
      return { state: "error", error: `backend failed to start: ${event.error}` };
    case "protocol-error":
      return { state: "error", version: prev.version, error: `protocol error: ${event.error}` };
  }
}
