import { TOPIC_SESSIONS } from "@calin/client/api/socket";
import { deferred, makeRunner, makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";
import { titleProblem } from "./TaskHeader";

const text = (element: Element) => element.textContent?.trim() ?? "";

const session = makeSession("s1", 1000, { title: "Ship the health check", status: "running" });
const team = [
  makeTeamMember("s1", { agent_id: "a1", role: "planner", effort: "high", model: "mock-1" }),
  makeTeamMember("s2", {
    agent_id: "a2",
    runner: "codex",
    model: "previous",
    selected_model: "gpt-6",
  }),
];
const codex = makeRunner("codex", ["gpt-6", "mini"]);
codex.models[0].label = "GPT 6";
codex.models[1].label = "Mini";
const api = {
  getGraph: () => Promise.resolve(makeGraph()),
  getTeam: () => Promise.resolve(team),
  listRunners: () => Promise.resolve([makeRunner("mock", ["mock-1"]), codex]),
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

  it("changes the effort of the agent opened, from the message box, from its next message", async () => {
    const setEffort = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [session],
      api: { ...api, setEffort },
    });
    await until(() => button(host, "effort: high") !== undefined);
    button(host, "effort: high")!.click();
    await until(() => button(document.body, "xhigh") !== undefined);
    button(document.body, "xhigh")!.click();
    await until(() => (host.textContent ?? "").includes("applies from the next message"));
    expect(setEffort).toHaveBeenCalledWith("s1", "xhigh");
    expect(button(host, "effort: xhigh")).toBeDefined();
  });

  it("stops the task after a confirmation, and shows it cancelled", async () => {
    let listed = [session];
    const stopSession = vi.fn(() => {
      listed = [{ ...session, status: "cancelled" as const, attention: "stopped" as const }];
      return Promise.resolve();
    });
    const { host } = await mountApp("/tasks/s1?agent=a1", {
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
    // The list was read again: the task is done, and offers no stop any more.
    await until(() => host.querySelector('[aria-label="Stop task"]') === null);
  });

  it("closes the question when the page moves to another task: it never stops that one", async () => {
    const stopSession = vi.fn(() => Promise.resolve());
    const other = makeSession("s9", 2000, { title: "Another task", status: "running" });
    const { host } = await mountApp("/tasks/s1?agent=a1", {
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
    const { host } = await mountApp("/tasks/s1?agent=a1", {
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
    const { host } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [{ ...session, status: "done" }],
      api,
    });
    await until(() => button(host, "effort: high") !== undefined);
    expect(host.querySelector('[aria-label="Stop task"]')).toBeNull();
  });

  it("puts model and effort between the paperclip and Stop and Send", async () => {
    const { host } = await mountApp("/tasks/s1?agent=a1", { sessions: [session], api });
    await until(() => button(host, "effort: high") !== undefined);
    const row = host.querySelector('[data-part="composer"] [data-part="composer-tools"]')!;
    const labels = [...row.querySelectorAll("button")].map(
      (one) => one.getAttribute("aria-label") ?? one.textContent?.trim(),
    );
    expect(labels).toEqual([
      "Attach a file",
      "model: default",
      "effort: high",
      "Stop task",
      "Send",
    ]);
    // Only the row has them: the header does not.
    expect(host.querySelectorAll('[aria-label="Stop task"]')).toHaveLength(1);
    expect(
      [...host.querySelectorAll("button")].filter((one) => text(one).startsWith("effort")),
    ).toHaveLength(1);
  });

  it("leaves the message box usable when the task cannot be stopped", async () => {
    const { host } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [{ ...session, status: "done" }],
      api,
    });
    await until(() => host.querySelector('[data-part="composer-tools"]') !== null);
    expect(host.querySelector('[aria-label="Stop task"]')).toBeNull();
    expect(host.querySelector('[aria-label="Send"]')).not.toBeNull();
  });

  const stops = (host: HTMLElement) => [...host.querySelectorAll('[aria-label="Stop task"]')];
  const inBox = (one: Element) => one.closest('[data-part="composer"]') !== null;

  it("shows Stop task in the header on the graph view and on another tool", async () => {
    const graph = await mountApp("/tasks/s1", { sessions: [session], api });
    await until(() => stops(graph.host).length === 1);
    expect(inBox(stops(graph.host)[0])).toBe(false);
    const changes = await mountApp("/tasks/s1/changes", { sessions: [session], api });
    await until(() => stops(changes.host).length === 1);
    expect(inBox(stops(changes.host)[0])).toBe(false);
  });

  it("has no Stop task in the header while the message box is shown: only one Stop at a time", async () => {
    const { host } = await mountApp("/tasks/s1?agent=a1", { sessions: [session], api });
    await until(() => host.querySelector('[data-part="composer"]') !== null);
    await settle();
    expect(stops(host)).toHaveLength(1);
    expect(inBox(stops(host)[0])).toBe(true);
  });

  it("shows Stop task in the header for an agent that cannot be written to", async () => {
    const { host } = await mountApp("/tasks/s1?agent=sub1", { sessions: [session], api });
    await until(() => (host.textContent ?? "").includes("cannot be written to"));
    await until(() => stops(host).length === 1);
    expect(host.querySelector('[data-part="composer"]')).toBeNull();
    expect(inBox(stops(host)[0])).toBe(false);
  });
});

describe("the conversation's model and effort", () => {
  const choose = async (host: HTMLElement, trigger: string, label: string) => {
    button(host, trigger)!.click();
    await until(() => button(document.body, label) !== undefined);
    button(document.body, label)!.click();
    await settle();
  };

  it("offers only the child's runner, sends ids and resets both choices on that session", async () => {
    const setModel = vi.fn(() => Promise.resolve());
    const setEffort = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/tasks/s1?agent=a2", {
      sessions: [session],
      width: PHONE,
      api: { ...api, setModel, setEffort },
    });
    await until(() => button(host, "model: GPT 6") !== undefined);
    expect(text(host)).toContain("Codex · previous");
    button(host, "model: GPT 6")!.click();
    await settle();
    const models = find(document, '[role="group"][aria-label="Model"]');
    expect([...models.querySelectorAll("button")].map(text)).toEqual([
      "GPT 6",
      "Mini",
      "the runner's default",
    ]);
    expect(button(models, "GPT 6")?.getAttribute("aria-pressed")).toBe("true");
    button(models, "Mini")!.click();
    await settle();
    expect(setModel).toHaveBeenCalledWith("s2", "mini");
    expect(text(host)).toContain("applies from the next message");
    await choose(host, "model: Mini", "the runner's default");
    expect(setModel).toHaveBeenLastCalledWith("s2", null);
    expect(button(host, "model: default")).toBeDefined();
    await choose(host, "effort: default", "low");
    expect(setEffort).toHaveBeenCalledWith("s2", "low");
    await choose(host, "effort: low", "the runner's default");
    expect(setEffort).toHaveBeenLastCalledWith("s2", null);
    expect(button(host, "effort: default")).toBeDefined();
  });

  it("marks the runner default and dismisses the picker without changing it", async () => {
    const setModel = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [session],
      api: { ...api, setModel },
    });
    await until(() => button(host, "model: default")?.disabled === false);
    button(host, "model: default")!.click();
    await settle();
    const option = () => button(document.body, "the runner's default");
    expect(option()?.getAttribute("aria-pressed")).toBe("true");
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    await settle();
    expect(option()).toBeUndefined();
    expect(setModel).not.toHaveBeenCalled();
  });

  it("holds Send until the chosen model is saved", async () => {
    const save = deferred();
    const sendMessage = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [session],
      api: { ...api, setModel: () => save.promise, sendMessage },
    });
    await until(() => button(host, "model: default")?.disabled === false);
    const box = find<HTMLTextAreaElement>(host, "textarea");
    box.value = "Continue";
    box.dispatchEvent(new Event("input", { bubbles: true }));
    const send = find<HTMLButtonElement>(host, '[aria-label="Send"]');
    await until(() => send.getAttribute("aria-disabled") !== "true");
    await choose(host, "model: default", "mock-1");
    send.click();
    expect(sendMessage).not.toHaveBeenCalled();
    save.resolve();
    await until(() => send.getAttribute("aria-disabled") !== "true");
    send.click();
    expect(sendMessage).toHaveBeenCalledWith("s1", { text: "Continue" });
  });

  it("closes the old menu and isolates a late save error when switching agents", async () => {
    const save = deferred();
    const { host } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [session],
      api: { ...api, setModel: () => save.promise },
    });
    await until(() => button(host, "effort: high") !== undefined);
    await choose(host, "model: default", "mock-1");
    expect(button(host, "model: default")?.disabled).toBe(true);
    button(host, "effort: high")!.click();
    await until(() => button(document.body, "xhigh") !== undefined);
    window.history.pushState(null, "", "/tasks/s1?agent=a2");
    window.dispatchEvent(new PopStateEvent("popstate"));
    await until(() => button(host, "model: GPT 6") !== undefined);
    save.reject(new Error("late refusal"));
    await settle();
    expect(text(host)).not.toContain("late refusal");
    expect(button(document.body, "xhigh")).toBeUndefined();
    expect(button(host, "model: GPT 6")?.disabled).toBe(false);
  });

  it("keeps effort available during discovery and lets the user retry a failed lookup", async () => {
    const lookup = deferred<(typeof codex)[]>();
    const listRunners = vi.fn(() => lookup.promise);
    const { host } = await mountApp("/tasks/s1?agent=a2", {
      sessions: [session],
      api: { ...api, listRunners },
    });
    await until(() => button(host, "effort: default") !== undefined);
    expect(button(host, "effort: default")?.disabled).toBe(false);
    expect(button(host, "model: gpt-6")?.disabled).toBe(true);
    lookup.reject(new Error("offline"));
    await until(() => text(host).includes("Could not load models: offline"));
    listRunners.mockImplementation(api.listRunners);
    button(host, "Retry models")!.click();
    await until(() => button(host, "model: GPT 6") !== undefined);
    expect(text(host)).not.toContain("Could not load models");
  });

  it.each(["before", "after"])(
    "follows a team update %s a successful save response",
    async (order) => {
      let members = team;
      const save = deferred();
      const setModel = vi.fn(() => save.promise).mockRejectedValueOnce(new Error("refused"));
      const { host, socket } = await mountApp("/tasks/s1?agent=a2", {
        sessions: [session],
        api: { ...api, getTeam: () => Promise.resolve(members), setModel },
      });
      await until(() => button(host, "effort: default") !== undefined);
      await choose(host, "model: GPT 6", "Mini");
      expect(text(host)).toContain("Model not changed: refused");
      await choose(host, "model: GPT 6", "Mini");
      expect(text(host)).not.toContain("refused");
      if (order === "after") {
        save.resolve();
        await until(() => button(host, "model: Mini") !== undefined);
      }
      members = [team[0], { ...team[1], selected_model: "another" }];
      socket.emit(TOPIC_SESSIONS, {
        op: "session_upserted",
        session: { ...session, head_seq: session.head_seq + 1 },
      });
      await until(() => button(host, "model: another") !== undefined);
      if (order === "before") save.resolve();
      await until(() => button(host, "model: another")?.disabled === false);
      expect(text(host)).not.toContain("applies from the next message");
    },
  );
});
