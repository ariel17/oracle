import { _electron as electron, expect, test, type ElectronApplication } from "@playwright/test";
import { mkdirSync } from "node:fs";
import path from "node:path";
import { installSyntheticMicrophone, writeVoiceBurst } from "./voice-fixture";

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
    if (process.platform === "darwin") {
      // macOS CI runners have no audio input: Chromium's fake capture device
      // delivers digital silence there whatever the constraints (measured in
      // #64). Feed the same synthetic voice through getUserMedia from inside
      // the page instead; capture, VAD, IPC and backend are unchanged. Linux
      // covers the real fake-device path.
      await window.evaluate(installSyntheticMicrophone);
    }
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


test("cuts speech locally on voice onset and reports where (barge-in, NFR-01)", async () => {
  const wav = path.join(test.info().outputDir, "voice-burst.wav");
  mkdirSync(path.dirname(wav), { recursive: true });
  writeVoiceBurst(wav);
  const root = process.getuid?.() === 0 ? ["--no-sandbox"] : [];
  const app = await electron.launch({
    args: [...root, "--use-fake-ui-for-media-stream", "--use-fake-device-for-media-stream", `--use-file-for-fake-audio-capture=${wav}`, appDir],
  });
  try {
    const window = await app.firstWindow();
    await expect(window.getByTestId("backend-status")).toHaveText(/^ready/);
    if (process.platform === "darwin") await window.evaluate(installSyntheticMicrophone);
    await window.getByTestId("mic").click();
    await expect(window.getByTestId("mic-status")).toHaveText("listening");
    // 7.2 s of speech: the fixture's voice burst (every 5 s) lands inside it.
    await window.getByTestId("play-test-speech").click();
    await expect(window.getByTestId("speech-state")).toHaveText("playing");

    await expect(window.getByTestId("speech-state")).toHaveText("cut", { timeout: 9_000 });
    const bargeIn = window.getByTestId("barge-in");
    await expect(bargeIn).toHaveText(/^cut at sentence \d, word \d+ after \d+ ms$/);
    const cutMs = Number(await bargeIn.getAttribute("data-cut-ms"));
    console.log(`barge-in: voice onset to TTS muted in ${cutMs.toFixed(1)} ms (NFR-01: ≤ 250 ms p95)`);
    expect(cutMs).toBeLessThanOrEqual(250);
  } finally {
    await app.close();
  }
});
