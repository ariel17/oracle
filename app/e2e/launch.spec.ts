import { _electron as electron, expect, test, type ElectronApplication } from "@playwright/test";
import { mkdirSync } from "node:fs";
import path from "node:path";
import { writeVoiceBurst } from "./voice-fixture";

const appDir = path.join(__dirname, "..");

async function launch(env: Record<string, string> = {}): Promise<ElectronApplication> {
  // Chromium's sandbox can't start as root (CI containers); it stays on for normal runs.
  const args = process.getuid?.() === 0 ? ["--no-sandbox", appDir] : [appDir];
  return electron.launch({ args, env: { ...process.env, ...env } as Record<string, string> });
}

function isAlive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

test("starts the backend, answers a ping, and stops the backend on quit", async () => {
  const app = await launch();
  const window = await app.firstWindow();

  await expect(window.getByTestId("backend-status")).toHaveText(/^ready \(v.+\)$/);

  await window.getByTestId("ping").click();
  await expect(window.getByTestId("ping-result")).toHaveText(/^pong in \d+(\.\d+)? ms$/);

  const pid = await app.evaluate(() =>
    (globalThis as { oracleBackendPid?: () => number | undefined }).oracleBackendPid?.(),
  );
  expect(pid).toBeGreaterThan(0);

  await app.close();
  await expect.poll(() => isAlive(pid!), { timeout: 3_000 }).toBe(false);
});

test("shows an error when the backend can't start", async () => {
  const app = await launch({ ORACLE_BACKEND_PATH: "/nonexistent/oracle-backend" });
  const window = await app.firstWindow();

  await expect(window.getByTestId("backend-status")).toHaveText(/^error: backend failed to start/);
  await expect(window.getByTestId("ping")).toBeDisabled();

  await app.close();
});

test("streams microphone audio to the backend only while voice is active", async () => {
  const wav = path.join(test.info().outputDir, "voice-burst.wav");
  mkdirSync(path.dirname(wav), { recursive: true });
  writeVoiceBurst(wav);
  const root = process.getuid?.() === 0 ? ["--no-sandbox"] : [];
  const app = await electron.launch({
    args: [
      ...root,
      "--use-fake-ui-for-media-stream",
      "--use-fake-device-for-media-stream",
      `--use-file-for-fake-audio-capture=${wav}`,
      appDir,
    ],
  });
  try {
    const window = await app.firstWindow();
    await expect(window.getByTestId("backend-status")).toHaveText(/^ready/);
    await window.getByTestId("mic").click();
    await expect(window.getByTestId("mic-status")).toHaveText("listening");
    const started = Date.now();

    // The fixture has 1.2 s of voice every 5 s: the gate opens once per burst.
    const level = window.getByTestId("mic-level");
    await expect(level, "the microphone delivers audio").toHaveAttribute("data-peak-db", /\d/, { timeout: 5_000 });
    try {
      await expect(window.getByTestId("utterances")).not.toHaveText("0", { timeout: 12_000 });
    } catch (err) {
      const seen = await level.evaluate((el) => ({ ...(el as HTMLElement).dataset }));
      throw new Error(`no utterance detected; levels seen: ${JSON.stringify(seen)}`, { cause: err });
    }
    await expect(window.getByTestId("voice-indicator")).toHaveAttribute("data-active", "false", { timeout: 4_000 });
    await window.waitForTimeout(1_000);

    const stats = await window.evaluate(() => window.oracle.audioStats());
    const elapsed = (Date.now() - started) / 1000;
    expect(stats.frames).toBeGreaterThan(0);
    expect(stats.gaps).toBe(0);
    // Silence is never sent: what arrived is the bursts plus pre-roll and
    // hangover, far less than everything the microphone captured.
    expect(stats.samples / 16000).toBeLessThan(elapsed * 0.7);
    console.log(`audio: ${stats.frames} frames, ${(stats.samples / 16000).toFixed(2)} s sent of ${elapsed.toFixed(2)} s captured`);
  } finally {
    await app.close();
  }
});

// TEMPORARY diagnostic for macOS CI (#64): which capture settings deliver signal from the fake device.
test("diagnostic: fake microphone level by processing setting", async () => {
  const wav = path.join(test.info().outputDir, "voice-burst.wav");
  mkdirSync(path.dirname(wav), { recursive: true });
  writeVoiceBurst(wav);
  const root = process.getuid?.() === 0 ? ["--no-sandbox"] : [];
  const app = await electron.launch({
    args: [...root, "--use-fake-ui-for-media-stream", "--use-fake-device-for-media-stream", `--use-file-for-fake-audio-capture=${wav}`, appDir],
  });
  try {
    const window = await app.firstWindow();
    for (const constraints of [
      { echoCancellation: true, noiseSuppression: true, autoGainControl: true },
      { echoCancellation: false, noiseSuppression: false, autoGainControl: false },
      { echoCancellation: true, noiseSuppression: false, autoGainControl: false },
    ]) {
      const result = await window.evaluate(async (c) => {
        const stream = await navigator.mediaDevices.getUserMedia({ audio: c });
        const ctx = new AudioContext();
        const an = ctx.createAnalyser();
        ctx.createMediaStreamSource(stream).connect(an);
        const buf = new Float32Array(an.fftSize);
        let max = 0;
        const end = performance.now() + 5500;
        while (performance.now() < end) {
          await new Promise((r) => setTimeout(r, 50));
          an.getFloatTimeDomainData(buf);
          for (const v of buf) max = Math.max(max, Math.abs(v));
        }
        const settings = stream.getAudioTracks()[0].getSettings();
        stream.getTracks().forEach((t) => t.stop());
        await ctx.close();
        return { max, state: ctx.state, rate: ctx.sampleRate, settings };
      }, constraints);
      console.log(`diagnostic ${process.platform} ${JSON.stringify(constraints)} -> ${JSON.stringify(result)}`);
    }
  } finally {
    await app.close();
  }
});
