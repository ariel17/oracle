// Speech playback (#23) and the local half of barge-in (#27, NFR-01).
//
// The backend sends speech one sentence at a time, with estimated word marks
// (decision 0005). Sentences are scheduled back to back on the AudioContext
// that capture shares, so the echo canceller hears them. cut() silences
// everything at once, in the renderer, without waiting for the backend, and
// drops any later chunk of the cancelled generation.

export interface WordMark {
  word: string;
  startMs: number;
}

export interface Sentence {
  generation: number; // one per spoken item; cancelling drops its later chunks
  index: number; // sentence index within the item
  pcm: Int16Array;
  sampleRate: number;
  words: WordMark[];
}

export interface Position {
  generation: number;
  sentence: number;
  word: number;
}

/** The parts of AudioContext the player uses, so tests can fake it. */
export interface PlaybackContext {
  readonly currentTime: number;
  readonly destination: AudioNode;
  createBuffer(channels: number, length: number, sampleRate: number): AudioBuffer;
  createBufferSource(): AudioBufferSourceNode;
  createGain(): GainNode;
}

interface Scheduled {
  sentence: Sentence;
  start: number; // context time, seconds
  end: number;
  source: AudioBufferSourceNode;
}

/** Lead time so the first sentence never starts in the past. */
const LEAD_S = 0.02;
/** Fade applied on cut, to avoid a click. */
const FADE_S = 0.008;

export class SpeechPlayer {
  private gain: GainNode;
  private scheduled: Scheduled[] = [];
  private nextStart = 0;
  private dropBelow = 0; // generations below this are cancelled

  constructor(private readonly ctx: PlaybackContext) {
    this.gain = this.newGain();
  }

  /** Schedules a sentence after the ones already queued. Returns false if its generation was cancelled. */
  enqueue(s: Sentence): boolean {
    if (s.generation < this.dropBelow) return false;
    const buffer = this.ctx.createBuffer(1, s.pcm.length, s.sampleRate);
    const data = buffer.getChannelData(0);
    for (let i = 0; i < s.pcm.length; i++) data[i] = s.pcm[i] / 0x8000;
    const source = this.ctx.createBufferSource();
    source.buffer = buffer;
    source.connect(this.gain);
    const now = this.ctx.currentTime;
    const start = Math.max(now + LEAD_S, this.nextStart);
    const end = start + s.pcm.length / s.sampleRate;
    source.start(start);
    this.nextStart = end;
    this.scheduled.push({ sentence: s, start, end, source });
    this.prune(now);
    return true;
  }

  /** What is playing now, or null between items. */
  position(): Position | null {
    const now = this.ctx.currentTime;
    const cur = this.scheduled.find((x) => x.start <= now && now < x.end);
    if (!cur) return null;
    const ms = (now - cur.start) * 1000;
    let word = 0;
    cur.sentence.words.forEach((w, i) => {
      if (w.startMs <= ms) word = i;
    });
    return { generation: cur.sentence.generation, sentence: cur.sentence.index, word };
  }

  get playing(): boolean {
    const now = this.ctx.currentTime;
    return this.scheduled.some((x) => x.end > now);
  }

  /**
   * Barge-in: silences playback now and cancels every generation up to and
   * including the current one, so chunks still in flight are dropped.
   * Returns the position that was cut, for anchoring (#27).
   */
  cut(): Position | null {
    const pos = this.position();
    const now = this.ctx.currentTime;
    this.gain.gain.setTargetAtTime(0, now, FADE_S / 3);
    for (const x of this.scheduled) {
      try {
        x.source.stop(now + FADE_S);
      } catch {
        // already stopped
      }
    }
    const maxGen = this.scheduled.reduce((m, x) => Math.max(m, x.sentence.generation), pos?.generation ?? -1);
    this.dropBelow = Math.max(this.dropBelow, maxGen + 1);
    this.scheduled = [];
    this.nextStart = 0;
    this.gain = this.newGain(); // later generations play at full volume
    return pos;
  }

  private newGain(): GainNode {
    const g = this.ctx.createGain();
    g.connect(this.ctx.destination);
    return g;
  }

  private prune(now: number): void {
    this.scheduled = this.scheduled.filter((x) => x.end > now - 1);
  }
}
