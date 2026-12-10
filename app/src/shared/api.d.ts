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
  /** Picks a spec file (native dialog in main) and starts a session; resolves to its name, or null if cancelled. */
  openSpec(mode: ReadingMode): Promise<string | null>;
  control(action: SessionAction): Promise<void>;
  switchMode(mode: ReadingMode): Promise<void>;
  onSessionEvent(listener: (event: SessionEvent) => void): void;
}

type ReadingMode = "explain-only" | "read-and-explain" | "skim" | "changes-only";
type SessionAction = "pause" | "resume" | "next" | "previous" | "repeat" | "end";
type Origin = "spec" | "deduction" | "pr" | "inference" | "";

interface OutlineItem {
  id: string;
  sectionPath: string[];
  type: string;
  preview: string;
}

type SessionEvent =
  | { type: "session_outline"; payload: { title: string; mode: ReadingMode; items: OutlineItem[] } }
  | { type: "session_state"; payload: { state: string; segmentId: string; index: number; total: number; depth: number } }
  | { type: "caption"; payload: { text: string; origin: Origin } }
  | { type: "session_ended"; payload: Record<string, never> };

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
