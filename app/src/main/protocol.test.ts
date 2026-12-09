import { describe, expect, it } from "vitest";
import { nextStatus, parseBackendLine, pingLine, type Status } from "./protocol";

describe("parseBackendLine", () => {
  it.each([
    ['{"type":"ready","version":"0.1.0"}', { type: "ready", version: "0.1.0" }],
    ['{"type":"pong","id":"3"}', { type: "pong", id: "3" }],
    ['{"type":"pong"}', { type: "pong", id: "" }],
    ['{"type":"error","id":"9","error":"boom"}', { type: "error", id: "9", error: "boom" }],
    ['{"type":"error"}', { type: "error", id: undefined, error: "unknown error" }],
  ])("parses %s", (line, want) => {
    expect(parseBackendLine(line)).toEqual(want);
  });

  it.each(["", "   ", "not json", "42", "null", '{"type":"ready"}', '{"type":"dance"}'])(
    "ignores %j",
    (line) => {
      expect(parseBackendLine(line)).toBeNull();
    },
  );
});

describe("nextStatus", () => {
  const starting: Status = { state: "starting" };

  it("becomes ready with the version", () => {
    expect(nextStatus(starting, { kind: "message", message: { type: "ready", version: "1.2.3" } })).toEqual({
      state: "ready",
      version: "1.2.3",
    });
  });

  it("ignores pongs", () => {
    const ready: Status = { state: "ready", version: "1" };
    expect(nextStatus(ready, { kind: "message", message: { type: "pong", id: "1" } })).toBe(ready);
  });

  it("reports an unexpected exit and keeps the version", () => {
    expect(nextStatus({ state: "ready", version: "1" }, { kind: "exit", code: 2 })).toEqual({
      state: "error",
      version: "1",
      error: "backend exited (code 2)",
    });
  });

  it("reports a spawn failure", () => {
    expect(nextStatus(starting, { kind: "spawn-error", error: "ENOENT" })).toEqual({
      state: "error",
      error: "backend failed to start: ENOENT",
    });
  });
});

describe("pingLine", () => {
  it("is one JSON line", () => {
    expect(pingLine("7")).toBe('{"type":"ping","id":"7"}\n');
  });
});
