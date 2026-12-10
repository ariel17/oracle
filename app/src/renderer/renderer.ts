// Scaffold screen: shows the backend status, lets you ping it, and tries
// the microphone path (#20). The project picker (#10) replaces this view.

import { startCapture, type Capture } from "./audio/capture.js";
import { SpeechPlayer } from "./audio/player.js";
import { testSpeech } from "./audio/test-speech.js";

function describe(status: BackendStatus): string {
  switch (status.state) {
    case "starting":
      return "starting…";
    case "ready":
      return `ready (v${status.version ?? "?"})`;
    case "error":
      return `error: ${status.error ?? "unknown"}`;
  }
}

const statusEl = document.querySelector<HTMLElement>('[data-testid="backend-status"]')!;
const pingButton = document.querySelector<HTMLButtonElement>('[data-testid="ping"]')!;
const pingResult = document.querySelector<HTMLElement>('[data-testid="ping-result"]')!;

window.oracle.onBackendStatus((status) => {
  statusEl.textContent = describe(status);
  statusEl.dataset.state = status.state;
  pingButton.disabled = status.state !== "ready";
});

pingButton.addEventListener("click", () => {
  pingResult.textContent = "…";
  window.oracle
    .ping()
    .then((ms) => {
      pingResult.textContent = `pong in ${ms.toFixed(1)} ms`;
    })
    .catch((err: unknown) => {
      pingResult.textContent = `ping failed: ${err instanceof Error ? err.message : String(err)}`;
    });
});

const micButton = document.querySelector<HTMLButtonElement>('[data-testid="mic"]')!;
const micStatus = document.querySelector<HTMLElement>('[data-testid="mic-status"]')!;
const voiceEl = document.querySelector<HTMLElement>('[data-testid="voice-indicator"]')!;
const utterancesEl = document.querySelector<HTMLElement>('[data-testid="utterances"]')!;
const framesEl = document.querySelector<HTMLElement>('[data-testid="frames-sent"]')!;
const levelEl = document.querySelector<HTMLElement>('[data-testid="mic-level"]')!;
const playButton = document.querySelector<HTMLButtonElement>('[data-testid="play-test-speech"]')!;
const speechState = document.querySelector<HTMLElement>('[data-testid="speech-state"]')!;
const bargeInEl = document.querySelector<HTMLElement>('[data-testid="barge-in"]')!;
let capture: Capture | undefined;
let player: SpeechPlayer | undefined;
let generation = 0;
let utterances = 0;
let frames = 0;

window.oracle.onBackendStatus((status) => {
  micButton.disabled = status.state !== "ready";
});

micButton.addEventListener("click", () => {
  if (capture) {
    const c = capture;
    capture = undefined;
    void c.stop();
    micButton.textContent = "Start microphone";
    micButton.setAttribute("aria-pressed", "false");
    micStatus.textContent = "";
    voiceEl.dataset.active = "false";
    playButton.disabled = true;
    player = undefined;
    return;
  }
  micStatus.textContent = "starting…";
  startCapture({
    onset(voiceStart) {
      // Cut first: NFR-01 is measured from here, nothing may run before it.
      const playing = player?.playing ?? false;
      const pos = player?.cut() ?? null;
      const cutMs = performance.now() - voiceStart;
      voiceEl.dataset.active = "true";
      utterancesEl.textContent = String(++utterances);
      window.oracle.voiceOnset();
      if (playing) {
        speechState.textContent = "cut";
        bargeInEl.dataset.cutMs = cutMs.toFixed(1);
        bargeInEl.textContent = pos ? `cut at sentence ${pos.sentence}, word ${pos.word} after ${cutMs.toFixed(0)} ms` : `cut after ${cutMs.toFixed(0)} ms`;
      }
      window.oracle.bargeIn({ generation: pos?.generation ?? -1, sentence: pos?.sentence ?? -1, word: pos?.word ?? -1, playing, cutMs });
    },
    offset() {
      voiceEl.dataset.active = "false";
    },
    audio(seq, pcm) {
      window.oracle.sendAudio(seq, pcm);
      framesEl.textContent = String(++frames);
    },
    level(db, floorDb) {
      const peak = Number.isFinite(db) ? db : -100;
      levelEl.dataset.peakDb = peak.toFixed(1);
      levelEl.dataset.floorDb = floorDb.toFixed(1);
      // Track the loudest level seen, for diagnosing capture problems.
      const max = Number(levelEl.dataset.maxDb ?? -100);
      if (peak > max) levelEl.dataset.maxDb = peak.toFixed(1);
      levelEl.textContent = `${peak.toFixed(0)} dBFS`;
    },
  })
    .then((c) => {
      capture = c;
      player = new SpeechPlayer(c.context);
      playButton.disabled = false;
      micButton.textContent = "Stop microphone";
      micButton.setAttribute("aria-pressed", "true");
      micStatus.textContent = "listening";
    })
    .catch((err: unknown) => {
      micStatus.textContent = `microphone unavailable: ${err instanceof Error ? err.message : String(err)}`;
    });
});

// Until the TTS adapter (#23) streams real speech, a synthetic voice exercises
// playback and the local barge-in cut.
playButton.addEventListener("click", () => {
  if (!player || !capture) return;
  generation++;
  for (const s of testSpeech(generation, capture.context.sampleRate)) player.enqueue(s);
  speechState.textContent = "playing";
});
