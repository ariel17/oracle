import { _electron as electron, expect, test, type ElectronApplication } from "@playwright/test";
import path from "node:path";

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
