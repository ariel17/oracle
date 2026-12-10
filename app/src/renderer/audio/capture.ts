// Microphone capture (#20, FR-04): echo-cancelled input, local VAD, and
// 16 kHz mono PCM to the backend only while the user is speaking. Audio is
// never written to disk; frames go straight to the backend over IPC.

import { Downsampler, floatToInt16, Framer, rmsDb, TARGET_RATE } from "./dsp.js";
import { EnergyDetector, FRAME_MS, VoiceGate, type GateEvent } from "./vad.js";

export interface CaptureSink {
  /**
   * Voice started: cut TTS now (NFR-01), locally, before the backend hears
   * anything. voiceStart is when the first voiced frame of this utterance was
   * processed (performance.now()), so onset - voiceStart is the VAD's share
   * of the cut latency.
   */
  onset(voiceStart: number): void;
  offset(): void;
  audio(seq: number, pcm: Int16Array): void;
  /** Input level and noise floor in dBFS, about every 100 ms, for the level meter. */
  level?(db: number, floorDb: number): void;
}

export interface Capture {
  /** Shared with TTS playback so the echo canceller sees what we play (#23). */
  readonly context: AudioContext;
  stop(): Promise<void>;
}

export const MIC_CONSTRAINTS: MediaTrackConstraints = {
  echoCancellation: true,
  noiseSuppression: true,
  autoGainControl: true,
  channelCount: 1,
};

/** Wires gate events to the sink, numbering audio frames per utterance stream. */
export function makeEmitter(sink: CaptureSink): (events: GateEvent[], voiceStart?: number) => void {
  let seq = 0;
  return (events, voiceStart = performance.now()) => {
    for (const ev of events) {
      switch (ev.type) {
        case "onset":
          sink.onset(voiceStart);
          for (const frame of ev.preRoll) sink.audio(seq++, frame);
          break;
        case "audio":
          sink.audio(seq++, ev.frame);
          break;
        case "offset":
          sink.offset();
          break;
      }
    }
  };
}

export async function startCapture(sink: CaptureSink): Promise<Capture> {
  const stream = await navigator.mediaDevices.getUserMedia({ audio: MIC_CONSTRAINTS, video: false });
  const context = new AudioContext({ latencyHint: "interactive" });
  await context.audioWorklet.addModule(new URL("./capture-worklet.js", import.meta.url));
  const source = context.createMediaStreamSource(stream);
  const node = new AudioWorkletNode(context, "oracle-capture", { numberOfInputs: 1, numberOfOutputs: 0 });

  const down = new Downsampler(context.sampleRate, TARGET_RATE);
  const framer = new Framer((TARGET_RATE * FRAME_MS) / 1000);
  const detector = new EnergyDetector();
  const gate = new VoiceGate();
  const emit = makeEmitter(sink);

  let peak = -Infinity;
  let frames = 0;
  let voiceStart = 0;
  let wasSpeech = false;
  node.port.onmessage = (e: MessageEvent<{ samples: Float32Array }>) => {
    for (const frame of framer.push(floatToInt16(down.push(e.data.samples)))) {
      const speech = detector.isSpeech(frame);
      if (speech && !wasSpeech) voiceStart = performance.now();
      wasSpeech = speech;
      emit(gate.push(frame, speech), voiceStart);
      peak = Math.max(peak, rmsDb(frame));
      if (++frames % 5 === 0) {
        sink.level?.(peak, detector.noiseFloorDb);
        peak = -Infinity;
      }
    }
  };
  source.connect(node);

  return {
    context,
    async stop() {
      node.port.onmessage = null;
      source.disconnect();
      node.disconnect();
      for (const track of stream.getTracks()) track.stop();
      await context.close();
    },
  };
}
