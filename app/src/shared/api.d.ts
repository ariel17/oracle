// Shape of the API that preload exposes to the renderer as `window.oracle`.
// Kept as a global declaration so the renderer stays a plain script.

interface BackendStatus {
  state: "starting" | "ready" | "error";
  version?: string;
  error?: string;
}

interface AudioStats {
  frames: number;
  samples: number;
  gaps: number;
}

interface OracleApi {
  onBackendStatus(listener: (status: BackendStatus) => void): void;
  ping(): Promise<number>;
  /** Voice started: a new utterance stream begins. */
  voiceOnset(): void;
  /** One 16 kHz mono PCM frame of the current utterance. */
  sendAudio(seq: number, pcm: Int16Array): void;
  audioStats(): Promise<AudioStats>;
  /** TTS was cut locally on voice onset (#27): where, and how long it took. */
  bargeIn(info: BargeInInfo): void;
}

interface BargeInInfo {
  generation: number;
  sentence: number;
  word: number;
  playing: boolean;
  cutMs: number;
}

interface Window {
  oracle: OracleApi;
}
