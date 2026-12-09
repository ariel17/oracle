// Shape of the API that preload exposes to the renderer as `window.oracle`.
// Kept as a global declaration so the renderer stays a plain script.

interface BackendStatus {
  state: "starting" | "ready" | "error";
  version?: string;
  error?: string;
}

interface OracleApi {
  onBackendStatus(listener: (status: BackendStatus) => void): void;
  ping(): Promise<number>;
}

interface Window {
  oracle: OracleApi;
}
