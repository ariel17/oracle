import { app, BrowserWindow, ipcMain } from "electron";
import path from "node:path";
import { Backend } from "./backend";

function backendPath(): string {
  if (process.env.ORACLE_BACKEND_PATH) return process.env.ORACLE_BACKEND_PATH;
  // Development layout: app/ and backend/ are siblings; `make build` puts the binary in backend/bin.
  return path.join(app.getAppPath(), "..", "backend", "bin", "oracle-backend");
}

let window: BrowserWindow | undefined;

const backend = new Backend(backendPath(), (status) => {
  window?.webContents.send("backend:status", status);
});

// Read by the end-to-end tests to check that the backend process goes away with the app.
(globalThis as { oracleBackendPid?: () => number | undefined }).oracleBackendPid = () => backend.pid;

function createWindow(): void {
  window = new BrowserWindow({
    width: 960,
    height: 640,
    title: "Oracle",
    webPreferences: {
      preload: path.join(__dirname, "..", "preload", "preload.js"),
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
    },
  });
  window.on("closed", () => {
    window = undefined;
  });
  void window.loadFile(path.join(__dirname, "..", "renderer", "index.html"));
}

ipcMain.handle("backend:get-status", () => backend.getStatus());
ipcMain.handle("backend:ping", () => backend.ping());
ipcMain.handle("audio:stats", () => backend.audioStats());

// Microphone audio (#20): one stream per utterance, 16 kHz mono PCM frames.
let audioStream = 0;
ipcMain.on("audio:onset", () => {
  audioStream++;
});
ipcMain.on("speech:barge-in", (_event, b: unknown) => {
  if (typeof b !== "object" || b === null) return;
  const { generation, sentence, word, playing, cutMs } = b as Record<string, unknown>;
  const num = (v: unknown) => (typeof v === "number" && Number.isFinite(v) ? v : -1);
  backend.notify("barge_in", {
    generation: num(generation),
    sentence: num(sentence),
    word: num(word),
    playing: playing === true,
    cutMs: num(cutMs),
  });
});
ipcMain.on("audio:frame", (_event, seq: number, pcm: Uint8Array) => {
  if (!Number.isInteger(seq) || !(pcm instanceof Uint8Array) || pcm.byteLength % 2 !== 0) return;
  backend.sendAudio(audioStream, seq, 16000, Buffer.from(pcm.buffer, pcm.byteOffset, pcm.byteLength));
});

app.whenReady().then(() => {
  backend.start();
  createWindow();
  app.on("activate", () => {
    if (BrowserWindow.getAllWindows().length === 0) createWindow();
  });
});

app.on("window-all-closed", () => {
  app.quit();
});

app.on("will-quit", () => {
  backend.stop();
});
