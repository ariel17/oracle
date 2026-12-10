// Keyboard controls for the session screen (#28). Every MVP voice command has
// a manual equivalent: pause/continue, previous, next, repeat, and ending.

export type Action = "pause" | "resume" | "next" | "previous" | "repeat" | "end";

/** The action a key triggers in the given session state, or null. */
export function actionForKey(key: string, state: string, active: boolean): Action | null {
  if (!active) return null;
  switch (key) {
    case " ":
    case "Spacebar":
      return state === "paused" ? "resume" : "pause";
    case "ArrowRight":
      return "next";
    case "ArrowLeft":
      return "previous";
    case "r":
    case "R":
      return "repeat";
    case "Escape":
      return "end";
    default:
      return null;
  }
}

/** Short label for an origin chip; empty origins (prompts like "¿Sigo?") get none. */
export function originLabel(origin: string): string {
  switch (origin) {
    case "spec":
      return "spec";
    case "deduction":
      return "deduction";
    case "pr":
      return "PR";
    case "inference":
      return "inference";
    default:
      return "";
  }
}

/** Human label for an orchestrator state. */
export function stateLabel(state: string): string {
  const labels: Record<string, string> = {
    idle: "Idle",
    reading: "Reading",
    explaining: "Explaining",
    window: "Next paragraph…",
    listening: "Listening",
    answering: "Answering",
    paused: "Paused",
    done: "Done",
  };
  return labels[state] ?? state;
}
