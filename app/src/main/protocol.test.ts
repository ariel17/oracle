import { describe, expect, it } from "vitest";
import {
  encodeAudio,
  encodeFrame,
  encodeJson,
  FrameDecoder,
  KIND_AUDIO,
  KIND_JSON,
  MAX_FRAME_SIZE,
  nextStatus,
  parseMessage,
  PROTOCOL_VERSION,
  type Status,
} from "./protocol";

describe("frames", () => {
  it("encodes kind, big-endian length, and payload", () => {
    const f = encodeFrame(KIND_JSON, Buffer.from("hi"));
    expect([...f]).toEqual([0x01, 0, 0, 0, 2, 0x68, 0x69]);
  });

  it("encodes audio with stream, sequence and sample rate", () => {
    const f = encodeAudio(1, 2, 16000, Buffer.from([1, 0]));
    expect(f.readUInt8(0)).toBe(KIND_AUDIO);
    expect(f.readUInt32BE(1)).toBe(14);
    expect(f.readUInt32BE(5)).toBe(1);
    expect(f.readUInt32BE(9)).toBe(2);
    expect(f.readUInt32BE(13)).toBe(16000);
  });

  it("refuses to encode an oversized frame", () => {
    expect(() => encodeFrame(KIND_AUDIO, Buffer.alloc(MAX_FRAME_SIZE + 1))).toThrow(/too large/);
  });
});

describe("FrameDecoder", () => {
  const a = encodeJson({ type: "pong", id: "1" });
  const b = encodeJson({ type: "pong", id: "2" });

  it("decodes several frames in one chunk", () => {
    const frames = new FrameDecoder().push(Buffer.concat([a, b]));
    expect(frames.map((f) => parseMessage(f.payload))).toEqual([
      { type: "pong", id: "1" },
      { type: "pong", id: "2" },
    ]);
  });

  it("reassembles frames split at every byte", () => {
    const d = new FrameDecoder();
    const all = Buffer.concat([a, b]);
    const frames = [];
    for (let i = 0; i < all.length; i++) frames.push(...d.push(all.subarray(i, i + 1)));
    expect(frames).toHaveLength(2);
    expect(parseMessage(frames[1].payload)).toEqual({ type: "pong", id: "2" });
  });

  it("throws on a frame announcing more than the maximum size", () => {
    const bad = Buffer.from([KIND_JSON, 0x7f, 0xff, 0xff, 0xff]);
    expect(() => new FrameDecoder().push(bad)).toThrow(/too large/);
  });
});

describe("parseMessage", () => {
  it.each([
    [`{"type":"ready","version":"0.1.0","protocol":1}`, { type: "ready", version: "0.1.0", protocol: 1 }],
    [`{"type":"pong","id":"3"}`, { type: "pong", id: "3" }],
    [`{"type":"audio_stats","id":"s","payload":{"frames":2}}`, { type: "audio_stats", id: "s", payload: { frames: 2 } }],
    [`{"type":"error","id":"9","error":"boom"}`, { type: "error", id: "9", error: "boom" }],
    [`{"type":"error"}`, { type: "error", id: undefined, error: "unknown error" }],
  ])("parses %s", (line, want) => {
    expect(parseMessage(line)).toEqual(want);
  });

  it.each(["", "not json", "42", "null", `{"type":"ready","version":"1"}`, `{"type":"dance"}`])("ignores %j", (line) => {
    expect(parseMessage(line)).toBeNull();
  });
});

describe("nextStatus", () => {
  const starting: Status = { state: "starting" };

  it("becomes ready when the protocol matches", () => {
    expect(
      nextStatus(starting, { kind: "message", message: { type: "ready", version: "1.2.3", protocol: PROTOCOL_VERSION } }),
    ).toEqual({ state: "ready", version: "1.2.3" });
  });

  it("refuses a backend speaking another protocol version", () => {
    const s = nextStatus(starting, { kind: "message", message: { type: "ready", version: "9", protocol: 99 } });
    expect(s.state).toBe("error");
    expect(s.error).toMatch(/protocol mismatch/);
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

  it("reports spawn and protocol errors", () => {
    expect(nextStatus(starting, { kind: "spawn-error", error: "ENOENT" }).error).toBe("backend failed to start: ENOENT");
    expect(nextStatus(starting, { kind: "protocol-error", error: "frame too large" }).error).toBe(
      "protocol error: frame too large",
    );
  });
});
