import { describe, expect, it } from "vitest";
import { Downsampler, floatToInt16, Framer, rmsDb, TARGET_RATE } from "./dsp";
import { EnergyDetector, FRAME_MS, VoiceGate, type GateEvent } from "./vad";

const FRAME = (TARGET_RATE * FRAME_MS) / 1000; // 320 samples

function tone(frames: number, amplitude: number, hz = 220): Int16Array[] {
  const out: Int16Array[] = [];
  let n = 0;
  for (let f = 0; f < frames; f++) {
    const fr = new Int16Array(FRAME);
    for (let i = 0; i < FRAME; i++, n++) fr[i] = Math.round(amplitude * 0x7fff * Math.sin((2 * Math.PI * hz * n) / TARGET_RATE));
    out.push(fr);
  }
  return out;
}

function noise(frames: number, amplitude: number, seed = 1): Int16Array[] {
  let x = seed;
  const rnd = () => ((x = (x * 1103515245 + 12345) & 0x7fffffff) / 0x7fffffff) * 2 - 1;
  return Array.from({ length: frames }, () => Int16Array.from({ length: FRAME }, () => Math.round(rnd() * amplitude * 0x7fff)));
}

describe("dsp", () => {
  it("downsamples 48 kHz to 16 kHz across chunk boundaries", () => {
    const d = new Downsampler(48000);
    let total = 0;
    for (const size of [128, 128, 100, 333, 7]) total += d.push(new Float32Array(size).fill(0.5)).length;
    expect(Math.abs(total - Math.round((128 + 128 + 100 + 333 + 7) / 3))).toBeLessThanOrEqual(1);
    expect(d.push(new Float32Array(3).fill(0.5))[0]).toBeCloseTo(0.5);
  });

  it("downsamples 44.1 kHz with a fractional ratio", () => {
    const d = new Downsampler(44100);
    let total = 0;
    for (let i = 0; i < 441; i++) total += d.push(new Float32Array(100)).length;
    expect(Math.abs(total - 16000)).toBeLessThanOrEqual(1);
  });

  it("refuses to upsample", () => {
    expect(() => new Downsampler(8000)).toThrow();
  });

  it("converts and clips to int16", () => {
    expect(Array.from(floatToInt16(Float32Array.from([0, 1, -1, 2, -2, 0.5])))).toEqual([0, 32767, -32768, 32767, -32768, 16383]);
  });

  it("measures level in dBFS", () => {
    expect(rmsDb(new Int16Array(10))).toBe(-Infinity);
    expect(rmsDb(new Int16Array(0))).toBe(-Infinity);
    expect(rmsDb(tone(1, 1)[0])).toBeCloseTo(-3, 0);
  });

  it("frames a stream and keeps the remainder", () => {
    const f = new Framer(4);
    expect(f.push(Int16Array.from([1, 2, 3]))).toHaveLength(0);
    const out = f.push(Int16Array.from([4, 5, 6, 7, 8, 9]));
    expect(out.map((x) => Array.from(x))).toEqual([[1, 2, 3, 4], [5, 6, 7, 8]]);
  });
});

function run(frames: Int16Array[], gate = new VoiceGate(), det = new EnergyDetector()) {
  const events: { at: number; ev: GateEvent }[] = [];
  frames.forEach((fr, i) => gate.push(fr, det.isSpeech(fr)).forEach((ev) => events.push({ at: i, ev })));
  return events;
}

describe("voice gate", () => {
  it("detects voice after 120 ms and sends pre-roll, then audio until the hangover ends it", () => {
    const frames = [...noise(50, 0.001), ...tone(25, 0.3), ...noise(60, 0.001)];
    const events = run(frames);
    const onset = events.find((e) => e.ev.type === "onset")!;
    expect(onset).toBeDefined();
    // Onset 6 frames (120 ms) into the voice, well within 150 ms.
    expect((onset.at - 50 + 1) * FRAME_MS).toBe(120);
    const pre = onset.ev.type === "onset" ? onset.ev.preRoll : [];
    // Pre-roll covers the 300 ms before the voice plus the voiced frames.
    expect(pre.length * FRAME_MS).toBeGreaterThanOrEqual(300);
    const offset = events.find((e) => e.ev.type === "offset")!;
    expect((offset.at - 75 + 1) * FRAME_MS).toBe(600);
    expect(events.filter((e) => e.ev.type === "onset")).toHaveLength(1);
  });

  it("sends nothing while silent or for clicks shorter than 120 ms", () => {
    const click = tone(4, 0.8); // 80 ms
    const frames = [...noise(50, 0.001), ...click, ...noise(50, 0.001), ...click, ...noise(50, 0.001)];
    expect(run(frames)).toHaveLength(0);
  });

  it("adapts to steady loud noise, such as residual echo, instead of triggering", () => {
    // 30 s of noise at −30 dBFS: loud, but steady.
    const events = run(noise(1500, 0.045));
    const onsets = events.filter((e) => e.ev.type === "onset");
    expect(onsets.length).toBeLessThanOrEqual(1); // at most the initial jump
    expect(onsets.every((e) => e.at < 50)).toBe(true);
    // ... and the floor catches up, so the gate closes within seconds.
    const offset = events.find((e) => e.ev.type === "offset");
    if (onsets.length > 0) expect(offset!.at * FRAME_MS).toBeLessThan(8000);
    expect(events.filter((e) => e.ev.type === "audio" && e.at > 500)).toHaveLength(0);
  });

  it("still hears speech over that noise", () => {
    const det = new EnergyDetector();
    const gate = new VoiceGate();
    run(noise(500, 0.02), gate, det);
    const events = run(tone(20, 0.5), gate, det);
    expect(events.some((e) => e.ev.type === "onset")).toBe(true);
  });

  it("emits audio only between onset and offset", () => {
    const frames = [...noise(30, 0.001), ...tone(20, 0.3), ...noise(40, 0.001), ...noise(30, 0.001)];
    const events = run(frames);
    const audio = events.filter((e) => e.ev.type === "audio");
    const onset = events.find((e) => e.ev.type === "onset")!.at;
    const offset = events.find((e) => e.ev.type === "offset")!.at;
    expect(audio.every((e) => e.at > onset && e.at <= offset)).toBe(true);
    expect(new VoiceGate().isActive).toBe(false);
  });
});

describe("emitter", () => {
  it("sends pre-roll then audio with consecutive sequence numbers, and signals onset first", async () => {
    const { makeEmitter } = await import("./capture");
    const calls: string[] = [];
    const emit = makeEmitter({
      onset: (at) => calls.push(at === 5 ? "onset" : `onset at ${at}`),
      offset: () => calls.push("offset"),
      audio: (seq) => calls.push(`audio ${seq}`),
    });
    const f = new Int16Array(1);
    emit([{ type: "onset", preRoll: [f, f] }, { type: "audio", frame: f }], 5);
    emit([{ type: "audio", frame: f }, { type: "offset" }]);
    expect(calls).toEqual(["onset", "audio 0", "audio 1", "audio 2", "audio 3", "offset"]);
  });
});
