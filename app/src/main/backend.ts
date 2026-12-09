import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import {
  encodeJson,
  FrameDecoder,
  KIND_JSON,
  nextStatus,
  parseMessage,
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
  private pending = new Map<string, { resolve: () => void; reject: (err: Error) => void }>();

  constructor(
    private readonly binaryPath: string,
    private readonly onStatus: (status: Status) => void,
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
        if (message.type === "pong") {
          this.pending.get(message.id)?.resolve();
          continue;
        }
        this.apply({ kind: "message", message });
      }
    });
  }

  /** Sends a ping and resolves with the round-trip latency in milliseconds. */
  ping(): Promise<number> {
    const child = this.child;
    if (!child || this.status.state !== "ready") {
      return Promise.reject(new Error("backend is not ready"));
    }
    const id = String(++this.nextId);
    const started = performance.now();
    return new Promise<number>((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id);
        reject(new Error("ping timed out"));
      }, PING_TIMEOUT_MS);
      this.pending.set(id, {
        resolve: () => {
          clearTimeout(timer);
          this.pending.delete(id);
          resolve(performance.now() - started);
        },
        reject: (err) => {
          clearTimeout(timer);
          this.pending.delete(id);
          reject(err);
        },
      });
      child.stdin.write(encodeJson({ type: "ping", id }));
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
