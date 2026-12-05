import { makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, until } from "../../test/app";
import { settle } from "../../test/render";
import { memberOf, titleProblem } from "./TaskHeader";

const session = makeSession("s1", 1000, { title: "Ship the health check", status: "running" });
const team = [
  makeTeamMember("s1", { agent_id: "a1", role: "planner", effort: "high" }),
  makeTeamMember("s2", { agent_id: "a2", effort: null }),
];
const api = {
  getGraph: () => Promise.resolve(makeGraph()),
  getTeam: () => Promise.resolve(team),
};
const button = (host: ParentNode, label: string) =>
  [...host.querySelectorAll("button")].find((one) => one.textContent?.trim() === label);

describe("the task header", () => {
  it("checks a title as the server does", () => {
    expect(titleProblem("  ")).toBe("A title cannot be blank.");
    expect(titleProblem("a\nb")).toBe("A title is one line.");
    expect(titleProblem("x".repeat(201))).toContain("at most 200");
    expect(titleProblem(" Fine ")).toBeUndefined();
  });

  it("shows the effort of the agent opened, else the planner's", () => {
    expect(memberOf(team, "a2")?.session_id).toBe("s2");
    expect(memberOf(team, undefined)?.session_id).toBe("s1");
    expect(memberOf(team, "a-subagent")?.session_id).toBe("s1");
  });

  it("renames the task in place", async () => {
    const renameSession = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { ...api, renameSession },
    });
    await until(() => host.querySelector('[aria-label$="Rename the task"]') !== null);
    host.querySelector<HTMLButtonElement>('[aria-label$="Rename the task"]')!.click();
    await until(() => host.querySelector('[aria-label="Title of the task"]') !== null);
    const field = host.querySelector<HTMLInputElement>('[aria-label="Title of the task"]')!;
    field.value = "Ship /health";
    field.dispatchEvent(new Event("input", { bubbles: true }));
    await settle();
    field.form!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    await until(() => renameSession.mock.calls.length === 1);
    expect(renameSession).toHaveBeenCalledWith("s1", "Ship /health");
  });

  it("cancels a rename on Escape, even when the field's removal blurs it", async () => {
    const renameSession = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { ...api, renameSession },
    });
    await until(() => host.querySelector('[aria-label$="Rename the task"]') !== null);
    host.querySelector<HTMLButtonElement>('[aria-label$="Rename the task"]')!.click();
    await until(() => host.querySelector('[aria-label="Title of the task"]') !== null);
    const field = host.querySelector<HTMLInputElement>('[aria-label="Title of the task"]')!;
    field.value = "Something else";
    field.dispatchEvent(new Event("input", { bubbles: true }));
    await settle();
    field.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    field.dispatchEvent(new FocusEvent("blur"));
    await until(() => host.querySelector('[aria-label="Title of the task"]') === null);
    expect(renameSession).not.toHaveBeenCalled();
  });

  it("changes the effort of the agent opened, from its next message", async () => {
    const setEffort = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/tasks/s1?agent=a2", {
      sessions: [session],
      api: { ...api, setEffort },
    });
    await until(() => button(host, "effort: default") !== undefined);
    button(host, "effort: default")!.click();
    await until(() => button(document.body, "xhigh") !== undefined);
    button(document.body, "xhigh")!.click();
    await until(() => (host.textContent ?? "").includes("applies from the next message"));
    expect(setEffort).toHaveBeenCalledWith("s2", "xhigh");
    expect(button(host, "effort: xhigh")).toBeDefined();
  });

  it("stops the task after a confirmation, and shows it cancelled", async () => {
    let listed = [session];
    const stopSession = vi.fn(() => {
      listed = [{ ...session, status: "cancelled" as const, attention: "stopped" as const }];
      return Promise.resolve();
    });
    const { host } = await mountApp("/tasks/s1", {
      api: { ...api, stopSession, listSessions: () => Promise.resolve(listed) },
    });
    await until(() => host.querySelector('[aria-label="Stop task"]') !== null);
    host.querySelector<HTMLButtonElement>('[aria-label="Stop task"]')!.click();
    await until(() => document.querySelector('[role="dialog"]') !== null);
    expect(document.querySelector('[role="dialog"]')!.getAttribute("aria-label")).toBe(
      "Stop “Ship the health check”?",
    );
    expect(stopSession).not.toHaveBeenCalled();
    button(document.body, "Stop the task")!.click();
    await until(() => document.querySelector('[role="dialog"]') === null);
    expect(stopSession).toHaveBeenCalledWith("s1");
    // The list was read again: the header shows the task done, and offers no stop any more.
    await until(() => host.querySelector('[aria-label="Stop task"]') === null);
  });

  it("closes the question when the page moves to another task: it never stops that one", async () => {
    const stopSession = vi.fn(() => Promise.resolve());
    const other = makeSession("s9", 2000, { title: "Another task", status: "running" });
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session, other],
      api: { ...api, stopSession },
    });
    await until(() => host.querySelector('[aria-label="Stop task"]') !== null);
    host.querySelector<HTMLButtonElement>('[aria-label="Stop task"]')!.click();
    await until(() => document.querySelector('[role="dialog"]') !== null);
    window.history.pushState(null, "", "/tasks/s9");
    window.dispatchEvent(new PopStateEvent("popstate"));
    await until(() => (host.textContent ?? "").includes("Another task"));
    await until(() => document.querySelector('[role="dialog"]') === null);
    expect(stopSession).not.toHaveBeenCalled();
  });

  it("says why a stop was refused, in the dialog", async () => {
    const stopSession = vi.fn(() => Promise.reject(new Error("the session is done")));
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { ...api, stopSession },
    });
    await until(() => host.querySelector('[aria-label="Stop task"]') !== null);
    host.querySelector<HTMLButtonElement>('[aria-label="Stop task"]')!.click();
    await until(() => button(document.body, "Stop the task") !== undefined);
    button(document.body, "Stop the task")!.click();
    await until(() => document.querySelector('[role="dialog"] [role="alert"]') !== null);
    expect(document.querySelector('[role="dialog"] [role="alert"]')!.textContent).toBe(
      "Not stopped: the session is done",
    );
  });

  it("offers no stop for a task that is over", async () => {
    const { host } = await mountApp("/tasks/s1", {
      sessions: [{ ...session, status: "done" }],
      api,
    });
    await until(() => button(host, "effort: high") !== undefined);
    expect(host.querySelector('[aria-label="Stop task"]')).toBeNull();
  });
});
