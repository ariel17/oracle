import { describe, expect, it } from "vitest";
import { actionForKey, originLabel, stateLabel } from "./keys";

describe("session keys", () => {
  it("maps every manual control", () => {
    expect(actionForKey(" ", "explaining", true)).toBe("pause");
    expect(actionForKey(" ", "paused", true)).toBe("resume");
    expect(actionForKey("Spacebar", "reading", true)).toBe("pause");
    expect(actionForKey("ArrowRight", "explaining", true)).toBe("next");
    expect(actionForKey("ArrowLeft", "explaining", true)).toBe("previous");
    expect(actionForKey("r", "explaining", true)).toBe("repeat");
    expect(actionForKey("R", "window", true)).toBe("repeat");
    expect(actionForKey("Escape", "explaining", true)).toBe("end");
    expect(actionForKey("x", "explaining", true)).toBeNull();
  });

  it("does nothing without a session", () => {
    expect(actionForKey(" ", "idle", false)).toBeNull();
  });

  it("labels origins and states", () => {
    expect(originLabel("pr")).toBe("PR");
    expect(originLabel("spec")).toBe("spec");
    expect(originLabel("deduction")).toBe("deduction");
    expect(originLabel("inference")).toBe("inference");
    expect(originLabel("")).toBe("");
    expect(stateLabel("paused")).toBe("Paused");
    expect(stateLabel("weird")).toBe("weird");
  });
});
