import { writeFileSync } from "node:fs";

/**
 * Writes a synthetic, voice-like WAV (no recording of anyone): 1.5 s of
 * silence, 1.2 s of a 140 Hz harmonic tone with a 4 Hz syllable envelope and
 * some intonation, then 2.3 s of silence. 48 kHz mono 16-bit. Chromium's fake
 * audio capture loops it, so the pattern repeats every 5 s.
 */
export function writeVoiceBurst(file: string): void {
  const rate = 48000;
  const voice = Math.round(1.2 * rate);
  const total = Math.round(5 * rate);
  const start = Math.round(1.5 * rate);
  const pcm = Buffer.alloc(total * 2);
  for (let i = 0; i < voice; i++) {
    const t = i / rate;
    const env = 0.55 + 0.45 * Math.sin(2 * Math.PI * 4 * t);
    const fade = Math.min(1, i / (0.02 * rate), (voice - i) / (0.02 * rate));
    const f0 = 140 + 20 * Math.sin(2 * Math.PI * 1.5 * t);
    let v = 0;
    for (let k = 1; k < 8; k++) v += Math.sin(2 * Math.PI * f0 * k * t) / k;
    const s = Math.max(-32768, Math.min(32767, Math.round(((0.25 * env * fade * v) / 1.5) * 32767)));
    pcm.writeInt16LE(s, (start + i) * 2);
  }
  const header = Buffer.alloc(44);
  header.write("RIFF", 0);
  header.writeUInt32LE(36 + pcm.length, 4);
  header.write("WAVEfmt ", 8);
  header.writeUInt32LE(16, 16);
  header.writeUInt16LE(1, 20); // PCM
  header.writeUInt16LE(1, 22); // mono
  header.writeUInt32LE(rate, 24);
  header.writeUInt32LE(rate * 2, 28);
  header.writeUInt16LE(2, 32);
  header.writeUInt16LE(16, 34);
  header.write("data", 36);
  header.writeUInt32LE(pcm.length, 40);
  writeFileSync(file, Buffer.concat([header, pcm]));
}

/**
 * Runs in the page: replaces getUserMedia with a stream that loops the same
 * synthetic voice as writeVoiceBurst, generated in an AudioContext.
 */
export function installSyntheticMicrophone(): void {
  navigator.mediaDevices.getUserMedia = async () => {
    const ctx = new AudioContext({ sampleRate: 48000 });
    const rate = ctx.sampleRate;
    const buffer = ctx.createBuffer(1, 5 * rate, rate);
    const data = buffer.getChannelData(0);
    const start = Math.round(1.5 * rate);
    const voice = Math.round(1.2 * rate);
    for (let i = 0; i < voice; i++) {
      const t = i / rate;
      const env = 0.55 + 0.45 * Math.sin(2 * Math.PI * 4 * t);
      const fade = Math.min(1, i / (0.02 * rate), (voice - i) / (0.02 * rate));
      const f0 = 140 + 20 * Math.sin(2 * Math.PI * 1.5 * t);
      let v = 0;
      for (let k = 1; k < 8; k++) v += Math.sin(2 * Math.PI * f0 * k * t) / k;
      data[start + i] = (0.25 * env * fade * v) / 1.5;
    }
    const source = ctx.createBufferSource();
    source.buffer = buffer;
    source.loop = true;
    const dest = ctx.createMediaStreamDestination();
    source.connect(dest);
    source.start();
    return dest.stream;
  };
}
