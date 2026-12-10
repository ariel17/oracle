import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import {
  encodeJson,
  FrameDecoder,
  KIND_JSON,
  nextStatus,
  parseMessage,
  encodeAudio,
  type BackendMessage,
  type LifecycleEvent,
  type Status,
} from "./protocol";

const PING_TIMEOUT_MS = 2000;

/**
 * Owns the Go backend child process: starts it, tracks its status, answers
 * pings, and stops it when the app quits. The backend also exits on its own
 * when its stdin closes, so it never outlives the app.
 */
export class Backend {
  private child?: ChildProcessWithoutNullStreams;
  private status: Status = { state: "starting" };
  private stopping = false;
  private nextId = 0;
  private pending = new Map<string, { resolve: (message: BackendMessage) => void; reject: (err: Error) => void }>();

  constructor(
    private readonly binaryPath: string,
    private readonly onStatus: (status: Status) => void,
    private readonly onSessionEvent: (type: string, payload: unknown) => void = () => {},
  ) {}

  get pid(): number | undefined {
    return this.child?.pid;
  }

  getStatus(): Status {
    return this.status;
  }

  start(): void {
    const child = spawn(this.binaryPath, [], { stdio: ["pipe", "pipe", "pipe"] });
    this.child = child;

    child.on("error", (err) => this.apply({ kind: "spawn-error", error: err.message }));
    child.on("exit", (code) => {
      this.rejectPending();
      if (!this.stopping) this.apply({ kind: "exit", code });
    });
    child.stderr.on("data", (chunk: Buffer) => process.stderr.write(chunk));

    const decoder = new FrameDecoder();
    child.stdout.on("data", (chunk: Buffer) => {
      let frames;
      try {
        frames = decoder.push(chunk);
      } catch (err) {
        // A corrupt stream can't be resynchronized: stop the backend.
        this.apply({ kind: "protocol-error", error: err instanceof Error ? err.message : String(err) });
        this.stop();
        return;
      }
      for (const frame of frames) {
        if (frame.kind !== KIND_JSON) continue; // the backend sends no audio yet
        const message = parseMessage(frame.payload);
        if (message === null) continue;
        if (message.type === "pong" || message.type === "audio_stats" || message.type === "ok") {
          this.pending.get(message.id)?.resolve(message);
          continue;
        }
        if (message.type === "error" && message.id && this.pending.has(message.id)) {
          this.pending.get(message.id)?.reject(new Error(message.error));
          continue;
        }
        if ("payload" in message) {
          this.onSessionEvent(message.type, message.payload);
          continue;
        }
        this.apply({ kind: "message", message });
      }
    });
  }

  /** Sends a ping and resolves with the round-trip latency in milliseconds. */
  async ping(): Promise<number> {
    const started = performance.now();
    await this.request("ping");
    return performance.now() - started;
  }

  /** Asks the backend how much audio it has received (frames, samples, sequence gaps). */
  async audioStats(): Promise<unknown> {
    const reply = await this.request("audio_stats");
    return reply.type === "audio_stats" ? reply.payload : undefined;
  }

  /**
   * Sends one PCM frame. Audio goes straight from the renderer to the
   * backend's stdin; it is never written to disk.
   */
  sendAudio(stream: number, seq: number, sampleRate: number, pcm: Buffer): void {
    const child = this.child;
    if (!child || this.status.state !== "ready") return; // dropped: the backend can't hear yet
    child.stdin.write(encodeAudio(stream, seq, sampleRate, pcm));
  }

  /** Sends a one-way message (no reply), such as barge_in. */
  notify(type: string, payload: unknown): void {
    const child = this.child;
    if (!child || this.status.state !== "ready") return;
    child.stdin.write(encodeJson({ type, payload }));
  }

  /** Sends a session request (session_start, session_control, session_mode); rejects with the backend's error. */
  async session(type: "session_start" | "session_control" | "session_mode", payload: unknown): Promise<void> {
    await this.request(type, payload);
  }

  private request(type: string, payload?: unknown): Promise<BackendMessage> {
    const child = this.child;
    if (!child || this.status.state !== "ready") {
      return Promise.reject(new Error("backend is not ready"));
    }
    const id = String(++this.nextId);
    return new Promise<BackendMessage>((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error(`${type} timed out`));
      }, PING_TIMEOUT_MS);
      this.pending.set(id, {
        resolve: (message) => {
          clearTimeout(timer);
          this.pending.delete(id);
          resolve(message);
        },
        reject: (err) => {
          clearTimeout(timer);
          this.pending.delete(id);
          reject(err);
        },
      });
      child.stdin.write(encodeJson(payload === undefined ? { type, id } : { type, id, payload }));
    });
  }

  /** Closes stdin so the backend exits; kills it if it doesn't within a second. */
  stop(): void {
    const child = this.child;
    if (!child || child.exitCode !== null) return;
    this.stopping = true;
    child.stdin.end();
    const killTimer = setTimeout(() => child.kill("SIGKILL"), 1000);
    child.once("exit", () => clearTimeout(killTimer));
  }

  private apply(event: LifecycleEvent): void {
    this.status = nextStatus(this.status, event);
    this.onStatus(this.status);
  }

  private rejectPending(): void {
    for (const { reject } of [...this.pending.values()]) reject(new Error("backend exited"));
  }
}
