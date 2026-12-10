// Synthetic "speech" for the scaffold screen and the barge-in e2e test, until
// the TTS adapter (#23) sends real sentences. Three sentences of a vowel-like
// tone with word marks every 300 ms; quiet enough that the echo canceller and
// the noise floor keep it from triggering the VAD on its own.

import type { Sentence } from "./player.js";

export function testSpeech(generation: number, sampleRate: number): Sentence[] {
  const words = ["el", "spec", "dice", "que", "los", "webhooks", "se", "reintentan"];
  return [0, 1, 2].map((index) => {
    const ms = words.length * 300;
    const pcm = new Int16Array(Math.round((sampleRate * ms) / 1000));
    for (let i = 0; i < pcm.length; i++) {
      const t = i / sampleRate;
      const env = 0.5 + 0.5 * Math.sin(2 * Math.PI * 3 * t);
      pcm[i] = Math.round(0x7fff * 0.05 * env * Math.sin(2 * Math.PI * 180 * t));
    }
    return { generation, index, pcm, sampleRate, words: words.map((word, i) => ({ word, startMs: i * 300 })) };
  });
}
