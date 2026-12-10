// Voice activity detection for barge-in (#20, FR-04, NFR-05).
//
// A detector scores each 20 ms frame; the gate turns those scores into voice
// onset and offset with a minimum voice duration (filters clicks and bumps),
// a hangover (doesn't cut between words), and a pre-roll (the first syllable
// isn't lost). Audio leaves the gate only while voice is active.

import { rmsDb } from "./dsp.js";

export const FRAME_MS = 20;

/** Scores frames as speech or not. Silero (ONNX) can replace the energy detector behind this. */
export interface Detector {
  isSpeech(frame: Int16Array): boolean;
}

export interface EnergyOptions {
  /** How far above the noise floor a frame must be, in dB. */
  marginDb?: number;
  /** Absolute minimum level for speech, in dBFS. */
  minDb?: number;
}

/**
 * Energy detector with an adaptive noise floor. The floor follows quiet
 * frames quickly and loud ones slowly, so steady noise (and the residual
 * echo AEC leaves) raises it instead of triggering. Speech is a frame that
 * clears both the floor plus a margin and an absolute minimum.
 */
export class EnergyDetector implements Detector {
  private floor = -70;
  private readonly margin: number;
  private readonly minDb: number;

  constructor(opts: EnergyOptions = {}) {
    this.margin = opts.marginDb ?? 15;
    this.minDb = opts.minDb ?? -45;
  }

  get noiseFloorDb(): number {
    return this.floor;
  }

  isSpeech(frame: Int16Array): boolean {
    const db = Math.max(rmsDb(frame), -100);
    const speech = db > this.floor + this.margin && db > this.minDb;
    // Fast attack downwards, slower release upwards. Frames judged speech
    // still pull the floor up, slowly (~4 s time constant): an utterance
    // barely moves it, but a steady sound becomes the new floor.
    const rate = db < this.floor ? 0.3 : speech ? 0.005 : 0.02;
    this.floor += (db - this.floor) * rate;
    return speech;
  }
}

export interface GateOptions {
  minVoiceMs?: number; // voice must last this long before onset (default 120)
  hangoverMs?: number; // silence that ends the utterance (default 600)
  preRollMs?: number; // audio before onset that is sent with it (default 300)
}

export type GateEvent =
  | { type: "onset"; preRoll: Int16Array[] }
  | { type: "audio"; frame: Int16Array }
  | { type: "offset" };

/** Turns per-frame speech decisions into onset, audio and offset events. */
export class VoiceGate {
  private readonly minVoice: number;
  private readonly hangover: number;
  private readonly preRollFrames: number;
  private ring: Int16Array[] = [];
  private voiced = 0; // consecutive speech frames while idle
  private silent = 0; // consecutive silent frames while active
  private active = false;

  constructor(opts: GateOptions = {}) {
    this.minVoice = Math.ceil((opts.minVoiceMs ?? 120) / FRAME_MS);
    this.hangover = Math.ceil((opts.hangoverMs ?? 600) / FRAME_MS);
    this.preRollFrames = Math.ceil((opts.preRollMs ?? 300) / FRAME_MS);
  }

  get isActive(): boolean {
    return this.active;
  }

  push(frame: Int16Array, speech: boolean): GateEvent[] {
    if (!this.active) {
      this.ring.push(frame);
      if (this.ring.length > this.preRollFrames + this.minVoice) this.ring.shift();
      this.voiced = speech ? this.voiced + 1 : 0;
      if (this.voiced < this.minVoice) return [];
      this.active = true;
      this.silent = 0;
      this.voiced = 0;
      const preRoll = this.ring;
      this.ring = [];
      return [{ type: "onset", preRoll }];
    }
    this.silent = speech ? 0 : this.silent + 1;
    const events: GateEvent[] = [{ type: "audio", frame }];
    if (this.silent >= this.hangover) {
      this.active = false;
      this.silent = 0;
      events.push({ type: "offset" });
    }
    return events;
  }
}
