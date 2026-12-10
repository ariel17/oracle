// Signal helpers for the capture path (#20). Pure functions, unit-tested.

/** Sample rate the backend expects (whisper.cpp). */
export const TARGET_RATE = 16000;

/**
 * Streaming downsampler: averages the input samples that fall into each
 * output sample (a box low-pass, enough for speech going to STT), carrying
 * the fractional position across calls so chunk boundaries add no clicks.
 */
export class Downsampler {
  private readonly ratio: number;
  private pos = 0; // fractional input position of the next output sample, relative to the chunk start
  private acc = 0;
  private count = 0;

  constructor(
    readonly fromRate: number,
    readonly toRate: number = TARGET_RATE,
  ) {
    if (fromRate < toRate) throw new Error(`can't downsample ${fromRate} Hz to ${toRate} Hz`);
    this.ratio = fromRate / toRate;
  }

  push(input: Float32Array): Float32Array {
    const out: number[] = [];
    let next = this.pos + this.ratio;
    for (let i = 0; i < input.length; i++) {
      this.acc += input[i];
      this.count++;
      if (i + 1 >= next) {
        out.push(this.acc / this.count);
        this.acc = 0;
        this.count = 0;
        next += this.ratio;
      }
    }
    this.pos = next - this.ratio - input.length;
    return Float32Array.from(out);
  }
}

/** Converts [-1, 1] floats to 16-bit PCM, clipping. */
export function floatToInt16(input: Float32Array): Int16Array {
  const out = new Int16Array(input.length);
  for (let i = 0; i < input.length; i++) {
    const s = Math.max(-1, Math.min(1, input[i]));
    out[i] = s < 0 ? s * 0x8000 : s * 0x7fff;
  }
  return out;
}

/** Root-mean-square level of a frame in dBFS (−∞ for silence). */
export function rmsDb(frame: Int16Array): number {
  if (frame.length === 0) return -Infinity;
  let sum = 0;
  for (const s of frame) {
    const v = s / 0x8000;
    sum += v * v;
  }
  return 10 * Math.log10(sum / frame.length);
}

/** Splits a stream of PCM into fixed-size frames, keeping the remainder. */
export class Framer {
  private pending = new Int16Array(0);

  constructor(readonly size: number) {}

  push(input: Int16Array): Int16Array[] {
    const all = new Int16Array(this.pending.length + input.length);
    all.set(this.pending);
    all.set(input, this.pending.length);
    const frames: Int16Array[] = [];
    let i = 0;
    for (; i + this.size <= all.length; i += this.size) frames.push(all.slice(i, i + this.size));
    this.pending = all.slice(i);
    return frames;
  }
}
