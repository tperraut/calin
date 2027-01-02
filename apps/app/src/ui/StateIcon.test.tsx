import { describe, expect, it } from "vite-plus/test";
import { find, mount } from "../test/render";
import { StateIcon } from "./StateIcon";
import { TASK_STATES } from "./states";

describe("StateIcon", () => {
  it.each([
    ["question", "Question", "help-like", "var(--c-state-question)"],
    ["permission", "Permission", "lock", "var(--c-state-permission)"],
    ["error", "Error", "cancel", "var(--c-state-error)"],
    ["review", "To review", "visibility", "var(--c-state-review)"],
    ["silent", "Silent", "volume_off", "var(--c-state-question)"],
    ["working", "Working", "play_circle", "var(--c-state-working)"],
    ["done", "Done", "check_circle", "var(--c-state-done)"],
  ] as const)("shows %s with its name and colour", (state, label, _icon, color) => {
    const host = mount(() => <StateIcon state={state} />);
    expect(find(host, "svg").getAttribute("aria-label")).toBe(label);
    expect(find(host, "svg").getAttribute("data-icon")).toBe(state);
    expect(find(host, "span").style.color).toBe(color);
  });

  it("covers the seven task states and the agent's waiting for agents", () => {
    expect(TASK_STATES).toHaveLength(8);
  });
});
