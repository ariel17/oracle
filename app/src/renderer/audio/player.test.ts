import { describe, expect, it } from "vitest";
import { SpeechPlayer, type PlaybackContext, type Sentence } from "./player";

class FakeSource {
  buffer: { length: number } | null = null;
  startedAt?: number;
  stoppedAt?: number;
  connect() {}
  start(t: number) {
    this.startedAt = t;
  }
  stop(t: number) {
    this.stoppedAt = t;
  }
}

class FakeGain {
  target?: { value: number; at: number };
  gain = {
    setTargetAtTime: (value: number, at: number) => {
      this.target = { value, at };
    },
  };
  connect() {}
}

class FakeContext {
  currentTime = 0;
  destination = {} as AudioNode;
  sources: FakeSource[] = [];
  gains: FakeGain[] = [];
  createBuffer(_c: number, length: number) {
    return { length, getChannelData: () => new Float32Array(length) } as unknown as AudioBuffer;
  }
  createBufferSource() {
    const s = new FakeSource();
    this.sources.push(s);
    return s as unknown as AudioBufferSourceNode;
  }
  createGain() {
    const g = new FakeGain();
    this.gains.push(g);
    return g as unknown as GainNode;
  }
}

const RATE = 1000; // 1 sample = 1 ms, to keep the arithmetic readable

function sentence(generation: number, index: number, ms: number, words = ["uno", "dos", "tres"]): Sentence {
  return {
    generation,
    index,
    pcm: new Int16Array(ms),
    sampleRate: RATE,
    words: words.map((word, i) => ({ word, startMs: Math.round((i * ms) / words.length) })),
  };
}

function setup() {
  const ctx = new FakeContext();
  return { ctx, player: new SpeechPlayer(ctx as unknown as PlaybackContext) };
}

describe("SpeechPlayer", () => {
  it("schedules sentences back to back with no gap", () => {
    const { ctx, player } = setup();
    player.enqueue(sentence(1, 0, 1000));
    player.enqueue(sentence(1, 1, 500));
    expect(ctx.sources[0].startedAt).toBeCloseTo(0.02);
    expect(ctx.sources[1].startedAt).toBeCloseTo(1.02);
  });

  it("reports the sentence and word playing", () => {
    const { ctx, player } = setup();
    player.enqueue(sentence(7, 0, 900));
    player.enqueue(sentence(7, 1, 900));
    ctx.currentTime = 0.02 + 0.1;
    expect(player.position()).toEqual({ generation: 7, sentence: 0, word: 0 });
    ctx.currentTime = 0.02 + 0.65;
    expect(player.position()).toEqual({ generation: 7, sentence: 0, word: 2 });
    ctx.currentTime = 0.02 + 0.9 + 0.35;
    expect(player.position()).toEqual({ generation: 7, sentence: 1, word: 1 });
    ctx.currentTime = 5;
    expect(player.position()).toBeNull();
    expect(player.playing).toBe(false);
  });

  it("cut silences now, returns the cut position, and drops later chunks of that generation", () => {
    const { ctx, player } = setup();
    player.enqueue(sentence(3, 0, 1000));
    player.enqueue(sentence(3, 1, 1000));
    ctx.currentTime = 1.5;
    expect(player.playing).toBe(true);
    const pos = player.cut();
    expect(pos).toEqual({ generation: 3, sentence: 1, word: 1 });
    expect(ctx.gains[0].target).toEqual({ value: 0, at: 1.5 });
    expect(ctx.sources.every((s) => s.stoppedAt !== undefined && s.stoppedAt <= 1.51)).toBe(true);
    expect(player.playing).toBe(false);

    // A chunk of the cancelled generation arriving late is not played.
    expect(player.enqueue(sentence(3, 2, 1000))).toBe(false);
    expect(ctx.sources).toHaveLength(2);
    // The next generation plays, at full volume, from now.
    expect(player.enqueue(sentence(4, 0, 500))).toBe(true);
    expect(ctx.sources[2].startedAt).toBeCloseTo(1.52);
    expect(ctx.gains).toHaveLength(2);
  });

  it("cut between items cancels what was queued ahead", () => {
    const { ctx, player } = setup();
    ctx.currentTime = 10;
    player.enqueue(sentence(9, 0, 500));
    ctx.currentTime = 10.001; // queued, not started yet
    expect(player.cut()).toBeNull();
    expect(player.enqueue(sentence(9, 1, 500))).toBe(false);
  });
});
