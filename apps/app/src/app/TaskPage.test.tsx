import type { Attention } from "@calin/client/gen/Attention";
import { makeSession } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { stateOfAttention } from "../model/task";
import { STATE_LOOK } from "../ui/states";
import { mountApp } from "../test/app";
import { find } from "../test/render";

const ATTENTIONS: readonly Attention[] = [
  "question",
  "permission",
  "limit",
  "error",
  "review",
  "working",
  "done",
  "stopped",
];

describe("the task header's state", () => {
  it.each(ATTENTIONS)("is the state of the task row when the task is %s", async (attention) => {
    const { host } = await mountApp("/tasks/s1", {
      sessions: [makeSession("s1", 1000, { title: "Export", attention })],
    });
    const state = stateOfAttention(attention);
    const row = find(host, 'nav[aria-label="Work"] a[href="/tasks/s1"] svg');
    const chip = find(host, "[data-task-state]");
    expect(row.getAttribute("data-icon")).toBe(state);
    expect(chip.getAttribute("data-task-state")).toBe(state);
    expect(chip.textContent).toContain(STATE_LOOK[state].label);
    expect(find(chip, "svg").getAttribute("data-icon")).toBe(state);
  });
});
