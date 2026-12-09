// Scaffold screen: shows the backend status and lets you ping it.
// The project picker (#10) replaces this view.

function describe(status: BackendStatus): string {
  switch (status.state) {
    case "starting":
      return "starting…";
    case "ready":
      return `ready (v${status.version ?? "?"})`;
    case "error":
      return `error: ${status.error ?? "unknown"}`;
  }
}

const statusEl = document.querySelector<HTMLElement>('[data-testid="backend-status"]')!;
const pingButton = document.querySelector<HTMLButtonElement>('[data-testid="ping"]')!;
const pingResult = document.querySelector<HTMLElement>('[data-testid="ping-result"]')!;

window.oracle.onBackendStatus((status) => {
  statusEl.textContent = describe(status);
  statusEl.dataset.state = status.state;
  pingButton.disabled = status.state !== "ready";
});

pingButton.addEventListener("click", () => {
  pingResult.textContent = "…";
  window.oracle
    .ping()
    .then((ms) => {
      pingResult.textContent = `pong in ${ms.toFixed(1)} ms`;
    })
    .catch((err: unknown) => {
      pingResult.textContent = `ping failed: ${err instanceof Error ? err.message : String(err)}`;
    });
});
