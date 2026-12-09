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
