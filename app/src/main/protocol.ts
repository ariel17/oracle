// Line protocol with the Go backend over stdio (see backend/internal/adapters/stdioipc).
// Temporary: issue #6 replaces it with a localhost WebSocket.

export type BackendMessage =
  | { type: "ready"; version: string }
  | { type: "pong"; id: string }
  | { type: "error"; id?: string; error: string };

export type Status = BackendStatus;

/** Parses one stdout line from the backend; returns null for anything unrecognized. */
export function parseBackendLine(line: string): BackendMessage | null {
  const trimmed = line.trim();
  if (trimmed === "") return null;
  let raw: unknown;
  try {
    raw = JSON.parse(trimmed);
  } catch {
    return null;
  }
  if (typeof raw !== "object" || raw === null) return null;
  const m = raw as Record<string, unknown>;
  switch (m.type) {
    case "ready":
      return typeof m.version === "string" ? { type: "ready", version: m.version } : null;
    case "pong":
      return { type: "pong", id: typeof m.id === "string" ? m.id : "" };
    case "error":
      return {
        type: "error",
        id: typeof m.id === "string" ? m.id : undefined,
        error: typeof m.error === "string" ? m.error : "unknown error",
      };
    default:
      return null;
  }
}

export type LifecycleEvent =
  | { kind: "message"; message: BackendMessage }
  | { kind: "exit"; code: number | null }
  | { kind: "spawn-error"; error: string };

/** Next backend status after a lifecycle event. */
export function nextStatus(prev: Status, event: LifecycleEvent): Status {
  switch (event.kind) {
    case "message":
      if (event.message.type === "ready") return { state: "ready", version: event.message.version };
      return prev;
    case "exit":
      return { state: "error", version: prev.version, error: `backend exited (code ${event.code ?? "signal"})` };
    case "spawn-error":
      return { state: "error", error: `backend failed to start: ${event.error}` };
  }
}

/** Encodes a ping request as one protocol line. */
export function pingLine(id: string): string {
  return JSON.stringify({ type: "ping", id }) + "\n";
}
