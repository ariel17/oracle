import { contextBridge, ipcRenderer } from "electron";

// The only surface the renderer gets. It never reaches Node, GitHub, or the LLM directly.
const api: OracleApi = {
  onBackendStatus(listener) {
    ipcRenderer.on("backend:status", (_event, status: BackendStatus) => listener(status));
    void ipcRenderer.invoke("backend:get-status").then((status: BackendStatus) => listener(status));
  },
  ping() {
    return ipcRenderer.invoke("backend:ping") as Promise<number>;
  },
  voiceOnset() {
    ipcRenderer.send("audio:onset");
  },
  sendAudio(seq, pcm) {
    ipcRenderer.send("audio:frame", seq, new Uint8Array(pcm.buffer, pcm.byteOffset, pcm.byteLength));
  },
  bargeIn(info) {
    ipcRenderer.send("speech:barge-in", info);
  },
  openSpec(mode) {
    return ipcRenderer.invoke("session:open", mode) as Promise<string | null>;
  },
  control(action) {
    return ipcRenderer.invoke("session:control", action) as Promise<void>;
  },
  switchMode(mode) {
    return ipcRenderer.invoke("session:mode", mode) as Promise<void>;
  },
  onSessionEvent(listener) {
    ipcRenderer.on("session:event", (_event, type: SessionEvent["type"], payload: unknown) =>
      listener({ type, payload } as SessionEvent),
    );
  },
  audioStats() {
    return ipcRenderer.invoke("audio:stats") as Promise<AudioStats>;
  },
};

contextBridge.exposeInMainWorld("oracle", api);
