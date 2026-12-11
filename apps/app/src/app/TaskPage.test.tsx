import type { Attention } from "@calin/client/gen/Attention";
import { makeSession } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { stateOfAttention } from "../model/task";
import { STATE_LOOK } from "../ui/states";
import { mountApp, until } from "../test/app";
import { find, settle, unmountAll } from "../test/render";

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

describe("coming back to a task", () => {
  const sessions = [makeSession("s1", 1000, { title: "Export" })];
  const here = () => window.location.pathname + window.location.search;

  it("opens it where the user left it, and keeps the choice inside the task", async () => {
    const first = await mountApp("/tasks/s1", { sessions });
    find<HTMLAnchorElement>(
      first.host,
      'a[aria-label="Changes"][href^="/tasks/s1/changes"]',
    ).click();
    await until(() => here().startsWith("/tasks/s1/changes"));
    const left = here();
    unmountAll();

    await mountApp("/tasks/s1", { sessions });
    await until(() => here() === left);

    // Inside the task a link to the flow shows the flow: only an arrival restores.
    const flow = find<HTMLAnchorElement>(document.body, 'a[aria-label="Flow"][href^="/tasks/s1"]');
    flow.click();
    await until(() => window.location.pathname === "/tasks/s1");
    await settle();
    expect(window.location.pathname).toBe("/tasks/s1");
  });

  it("opens a task nobody left, or one left on its flow, as the link says", async () => {
    await mountApp("/tasks/s1", { sessions });
    await settle();
    expect(here()).toBe("/tasks/s1");
    unmountAll();
    await mountApp("/tasks/s1", { sessions });
    await settle();
    expect(here()).toBe("/tasks/s1");
  });
});

describe("an old address of the removed Ship tool", () => {
  it("opens the task's flow", async () => {
    const { host } = await mountApp("/tasks/s1/ship", {
      sessions: [makeSession("s1", 1000, { title: "Export" })],
    });
    await until(() => window.location.pathname === "/tasks/s1");
    expect(host.querySelector('a[aria-label="Ship"]')).toBeNull();
    expect(host.querySelector('a[aria-label="Flow"]')).not.toBeNull();
  });
});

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
