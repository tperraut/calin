import { claude, claudeShown } from "../../test/runners";
import { sessionTopic, TOPIC_SESSIONS } from "@calin/client/api/socket";
import type { Attention } from "@calin/client/gen/Attention";
import type { EventBody } from "@calin/client/gen/EventBody";
import { makeBrowserStatus, makeEvent, makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";
import { justStarted, markStarted } from "./started";

const session = makeSession("s1", 1000, { title: "Ship the health check", status: "running" });
const team = [
  makeTeamMember("s1", { agent_id: "a1", name: "Ship the health check", role: "planner" }),
  makeTeamMember("s2", { agent_id: "a2", name: "API: add /health", state: "review" }),
  makeTeamMember("s3", { agent_id: "a3", name: "Web: status badge", state: "question" }),
];

const text = (element: Element) => (element.textContent ?? "").replace(/\s+/g, " ").trim();

describe("the Flow tool", () => {
  it("stops starting child replays when the planner opens between frames", async () => {
    const callbacks = new Map<number, FrameRequestCallback>();
    let frame = 0;
    vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => {
      callbacks.set(++frame, callback);
      return frame;
    });
    vi.stubGlobal("cancelAnimationFrame", (id: number) => callbacks.delete(id));
    try {
      const { host, socket } = await mountApp("/tasks/s1", {
        sessions: [session],
        api: { getGraph: async () => makeGraph(), getTeam: async () => team },
      });
      await until(() => socket.subscriberCount(sessionTopic("s2")) > 0);
      expect(socket.subscriberCount(sessionTopic("s3"))).toBe(0);
      find<HTMLAnchorElement>(host, '[data-node="session:s1"] a').click();
      await until(() => host.querySelector('[data-part="agent-header"]') !== null);
      for (const callback of callbacks.values()) callback(0);
      expect(socket.subscriberCount(sessionTopic("s3"))).toBe(0);
      find<HTMLAnchorElement>(host, 'a[aria-label="Flow"]').click();
      await until(() => socket.subscriberCount(sessionTopic("s3")) > 0);
      expect(socket.subscriberCount(sessionTopic("s2"))).toBe(1);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("keeps the planner reply ready when opening it from the graph without Info", async () => {
    const { host, socket } = await mountApp("/tasks/s1?panel=agents", {
      sessions: [session],
      api: { getGraph: async () => makeGraph(), getTeam: async () => team },
    });
    const link = '[data-node="session:s1"] a';
    await until(() => host.querySelector(link) !== null);
    const topic = sessionTopic("s1");
    socket.emit(topic, {
      op: "event",
      topic,
      event: makeEvent(
        1,
        {
          type: "item_completed",
          item: {
            id: "m",
            status: "completed",
            content: { kind: "text", text: "Already loaded." },
          },
        },
        "a1",
      ),
    });
    socket.emit(topic, { op: "subscribed", topic, head_seq: 1 });
    find<HTMLAnchorElement>(host, link).click();
    await until(() => host.querySelector('[data-part="agent-header"]') !== null);
    expect(text(host)).toContain("Already loaded.");
  });

  it("opens a direct conversation without replaying the other agents until Flow is visible", async () => {
    const { host, socket } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [session],
      api: { getGraph: async () => makeGraph(), getTeam: async () => team },
    });
    await until(() => host.querySelector('[data-part="agent-header"]') !== null);
    const topic = sessionTopic("s1");
    socket.emit(topic, {
      op: "event",
      topic,
      event: makeEvent(1, { type: "user_message", text: "Ship it" }),
    });
    socket.emit(topic, { op: "subscribed", topic, head_seq: 1 });
    expect(socket.subscriberCount(sessionTopic("s2"))).toBe(0);
    find<HTMLAnchorElement>(host, 'a[aria-label="Flow"]').click();
    await until(() => socket.subscriberCount(sessionTopic("s2")) > 0);
    expect(socket.subscriberCount(topic)).toBe(1);
    expect(host.querySelectorAll('[aria-label^="Graph of the team"] svg g')).toHaveLength(4);
  });

  it("finishes a slow first graph read before refreshing changed sessions", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      let finish: (() => void) | undefined;
      const firstRead = new Promise<void>((done) => (finish = done));
      const getGraph = vi.fn(async () => {
        await firstRead;
        return makeGraph();
      });
      const { host, socket } = await mountApp("/tasks/s1?agent=a1", {
        sessions: [session],
        api: { getGraph, getTeam: async () => team },
      });
      await until(() => getGraph.mock.calls.length > 0);
      socket.emit(TOPIC_SESSIONS, {
        op: "session_upserted",
        session: { ...session, head_seq: 42 },
      });
      await settle();
      vi.advanceTimersByTime(500);
      await settle();
      expect(getGraph).toHaveBeenCalledTimes(1);
      finish?.();
      await until(() => host.querySelector('[data-part="agent-header"]') !== null);
      vi.advanceTimersByTime(500);
      await settle();
      expect(getGraph).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });

  it("groups a burst of session summaries into one graph refresh", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const getGraph = vi.fn(async () => makeGraph());
      const getTeam = vi.fn(async () => team);
      const { host, socket } = await mountApp("/tasks/s1?agent=a1", {
        sessions: [session],
        api: { getGraph, getTeam },
      });
      await until(() => host.querySelector('[data-part="agent-header"]') !== null);
      const before = getGraph.mock.calls.length;
      for (const id of ["s2", "s3", "s4"]) {
        socket.emit(TOPIC_SESSIONS, {
          op: "session_upserted",
          session: makeSession(id, 1000, { root_session_id: "s1" }),
        });
        await settle();
      }
      expect(getGraph).toHaveBeenCalledTimes(before);
      vi.advanceTimersByTime(500);
      await settle();
      expect(getGraph).toHaveBeenCalledTimes(before + 1);
      expect(getTeam).toHaveBeenCalledTimes(before + 1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("shows a Codex estimate and falls back to tokens for an incomplete task", async () => {
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: {
        getGraph: async () => makeGraph(),
        getTeam: async () => [
          { ...team[0], runner: "codex", tokens: 2000, cost_usd: 0.75 },
          { ...team[1], runner: "codex", tokens: 1000 },
        ],
      },
    });
    await until(() => host.querySelectorAll('[data-part="cost"]').length === 2);
    expect(text(find(host, '[data-node="session:s1"]'))).toContain("≈ $0.75");
    expect(text(find(host, '[data-node="session:s2"]'))).toContain("1k tokens");
    expect(text(host)).toContain("3k tokens");
  });

  it("moves a task that was just started to the chat of its lead, once", async () => {
    markStarted("s1");
    const api = {
      getGraph: () => Promise.resolve(makeGraph()),
      getTeam: () => Promise.resolve(team),
    };
    await mountApp("/tasks/s1", { sessions: [session], api });
    await until(() => window.location.search.includes("agent=a1"));
    expect(justStarted("s1")).toBe(false);
  });

  it("draws the team as a graph whose nodes open each agent", async () => {
    const getGraph = vi.fn(() => Promise.resolve(makeGraph()));
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { getGraph, getTeam: () => Promise.resolve(team) },
    });
    await until(() => host.querySelectorAll("[data-node]").length === 4);
    const group = host.querySelector('[aria-label^="Graph of the team"]')!;
    expect(text(group)).toContain("You");
    const links = [...group.querySelectorAll("a")].map((link) => link.getAttribute("href"));
    expect(links).toEqual(["/tasks/s1?agent=a1", "/tasks/s1?agent=a2", "/tasks/s1?agent=a3"]);
    expect(text(host)).toContain("3 agents");
    // Three kinds of links: the dispatches, the notes and reports going up.
    expect(group.querySelectorAll("svg g").length).toBe(3);
    expect(text(host)).toContain("Drag the background to move");
    for (const label of ["Zoom out", "Zoom in", "Fit the graph"])
      expect(host.querySelector(`[aria-label="${label}"]`)).not.toBeNull();
  });

  describe("a failed session", () => {
    const reason = "the agent could not be started: codex: Too many open files (os error 24)";
    const topic = sessionTopic("s2");
    const failed = { type: "session_status", status: "failed", reason } satisfies EventBody;
    const child = makeTeamMember("s2", { runner: "codex", state: "error" });
    const node = (host: Element) => find<HTMLElement>(host, '[data-node="session:s2"]');

    it("retries a child without an agent once, shows a refusal and clears the failure live", async () => {
      const resumeSession = vi
        .fn()
        .mockRejectedValueOnce(new Error("Runner unavailable"))
        .mockResolvedValue(undefined);
      const { host, socket } = await mountApp("/tasks/s1", {
        width: PHONE,
        sessions: [session],
        api: {
          getGraph: async () => makeGraph(),
          getTeam: async () => [team[0], child],
          resumeSession,
        },
      });
      await until(() => socket.subscriberCount(topic) > 0);
      const emit = (seq: number, body: EventBody) =>
        socket.emit(topic, { op: "event", topic, event: makeEvent(seq, body) });
      socket.emit(topic, { op: "subscribed", topic, head_seq: 2 });
      emit(1, { type: "error", message: "Earlier error" });
      emit(2, failed);
      await settle();
      expect(text(node(host))).toContain(reason);
      expect(node(host).querySelector("a")).toBeNull();
      const retry = () => find<HTMLButtonElement>(node(host), "button");
      expect(text(retry())).toBe("Retry");
      retry().click();
      retry().click();
      await until(() => text(node(host)).includes("Runner unavailable"));
      expect(resumeSession.mock.calls).toEqual([["s2", { runner: "codex" }]]);
      retry().click();
      await until(() => resumeSession.mock.calls.length === 2);
      expect(window.location.search).toBe("");
      emit(3, { type: "session_status", status: "running", reason: null });
      await until(() => !text(node(host)).includes(reason));
      expect(node(host).querySelector("button")).toBeNull();
      emit(4, { ...failed, reason: "New failure" });
      await until(() => text(node(host)).includes("New failure"));
      expect(text(node(host))).not.toContain("Runner unavailable");
    });

    it("keeps a failed lead's chat link separate from Retry and excludes usage limits", async () => {
      const resumeSession = vi.fn(async () => {});
      const { host, socket } = await mountApp("/tasks/s1", {
        sessions: [{ ...session, status: "failed" }],
        api: {
          getGraph: async () => makeGraph(),
          getTeam: async () => [
            { ...team[0], state: "error" },
            { ...child, state: "limit" },
          ],
          resumeSession,
        },
      });
      const root = sessionTopic("s1");
      await until(() => socket.subscriberCount(root) > 0);
      socket.emit(root, { op: "event", topic: root, event: makeEvent(1, failed) });
      socket.emit(root, { op: "subscribed", topic: root, head_seq: 1 });
      await settle();
      const lead = find<HTMLElement>(host, '[data-node="session:s1"]');
      expect(text(lead)).toContain(reason);
      expect(find(lead, "a").getAttribute("href")).toBe("/tasks/s1?agent=a1");
      expect(text(find(lead, "a"))).not.toContain(reason);
      expect(lead.querySelector("a button")).toBeNull();
      expect(node(host).querySelector("button")).toBeNull();
      find<HTMLButtonElement>(lead, "button").click();
      expect(resumeSession).toHaveBeenCalledWith("s1", { runner: "mock" });
    });

    it.each(["archived", "unpaired"])("disables Retry when %s", async (why) => {
      const { host, socket } = await mountApp("/tasks/s1", {
        sessions: [{ ...session, archived: why === "archived" }],
        api: {
          getBrowser: async () => makeBrowserStatus({ paired: why !== "unpaired" }),
          getGraph: async () => makeGraph(),
          getTeam: async () => [team[0], child],
        },
      });
      await until(() => socket.subscriberCount(topic) > 0);
      if (why === "archived")
        socket.emit(topic, { op: "event", topic, event: makeEvent(1, failed) });
      await settle();
      expect(find<HTMLButtonElement>(node(host), "button").disabled).toBe(true);
    });

    it("allows a retry when the browser status lookup fails", async () => {
      const resumeSession = vi.fn(async () => {});
      const { host, socket } = await mountApp("/tasks/s1", {
        sessions: [session],
        api: {
          getBrowser: async () => {
            throw new Error("Status unavailable");
          },
          getGraph: async () => makeGraph(),
          getTeam: async () => [team[0], child],
          resumeSession,
        },
      });
      await until(() => socket.subscriberCount(topic) > 0);
      find<HTMLButtonElement>(node(host), "button").click();
      expect(resumeSession).toHaveBeenCalledWith("s2", { runner: "codex" });
    });

    it("stays on the graph when the lead starts after Retry", async () => {
      markStarted("s1");
      const resumeSession = vi.fn(async () => {});
      const { host, socket } = await mountApp("/tasks/s1", {
        sessions: [{ ...session, status: "failed" }],
        api: {
          getGraph: async () => makeGraph(),
          getTeam: async () =>
            resumeSession.mock.calls.length ? team : [makeTeamMember("s1", { state: "error" })],
          resumeSession,
        },
      });
      await until(() => socket.subscriberCount(sessionTopic("s1")) > 0);
      find<HTMLButtonElement>(host, '[data-node="session:s1"] button').click();
      socket.emit(TOPIC_SESSIONS, { op: "session_upserted", session });
      await until(() => host.querySelector('[data-node="session:s1"] a') !== null);
      expect(window.location.search).toBe("");
    });

    it.each(["failed", "cancelled"] as const)(
      "names the runner when resuming a %s chat",
      async (status) => {
        const resumeSession = vi.fn(async () => {});
        const { host, socket } = await mountApp("/tasks/s1?agent=a2", {
          sessions: [session],
          api: {
            getGraph: async () => makeGraph(),
            getTeam: async () => [team[0], { ...child, agent_id: "a2" }],
            listRunners: async () => [],
            resumeSession,
          },
        });
        await until(() => socket.subscriberCount(topic) > 0);
        socket.emit(topic, { op: "subscribed", topic, head_seq: 1 });
        socket.emit(topic, { op: "event", topic, event: makeEvent(1, { ...failed, status }) });
        const resume = () =>
          [...host.querySelectorAll("button")].find((button) => text(button) === "Resume on Codex");
        await until(() => resume() !== undefined);
        resume()?.click();
        expect(resumeSession).toHaveBeenCalledWith("s2", { runner: "codex" });
      },
    );

    it("resumes on another runner with a model picked from the fold", async () => {
      const resumeSession = vi.fn(async () => {});
      const { host, socket } = await mountApp("/tasks/s1?agent=a2", {
        sessions: [session],
        api: {
          getGraph: async () => makeGraph(),
          getTeam: async () => [team[0], { ...child, agent_id: "a2" }],
          listRunners: async () => [claude],
          resumeSession,
        },
      });
      await until(() => socket.subscriberCount(topic) > 0);
      socket.emit(topic, { op: "subscribed", topic, head_seq: 1 });
      socket.emit(topic, { op: "event", topic, event: makeEvent(1, failed) });
      const named = (label: string) =>
        [...host.querySelectorAll("button")].find((button) => text(button) === label);
      await until(() => named("Claude Code") !== undefined);
      named("Claude Code")?.click();
      await until(() => named("2 more") !== undefined);
      const models = () =>
        [...find(host, '[role="group"][aria-label="Model"]').querySelectorAll("button")].map(text);
      expect(models()).toEqual(["Default", ...claudeShown, "2 more"]);
      named("2 more")?.click();
      await until(() => named("claude-opus-5-6") !== undefined);
      named("claude-opus-5-6")?.click();
      await until(() => named("Resume on Claude Code · claude-opus-5-6") !== undefined);
      named("Resume on Claude Code · claude-opus-5-6")?.click();
      expect(resumeSession).toHaveBeenCalledWith("s2", {
        runner: "claude",
        model: "claude-opus-5-6",
      });
    });
  });

  it("reads the graph again when an agent of the team does something new", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const getGraph = vi.fn(() => Promise.resolve(makeGraph()));
      const { host, socket } = await mountApp("/tasks/s1", {
        sessions: [session],
        api: { getGraph, getTeam: () => Promise.resolve(team) },
      });
      await until(() => host.querySelectorAll("[data-node]").length === 4);
      const before = getGraph.mock.calls.length;
      socket.emit(sessionTopic("s2"), { op: "subscribed", topic: sessionTopic("s2"), head_seq: 0 });
      socket.emit(sessionTopic("s2"), {
        op: "event",
        topic: sessionTopic("s2"),
        event: makeEvent(1, { type: "agent_status", status: "running" }),
      });
      vi.advanceTimersByTime(500);
      await until(() => getGraph.mock.calls.length > before);
    } finally {
      vi.useRealTimers();
    }
  });

  it("counts what the user sent the planner from its events", async () => {
    const { host, socket } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
    });
    await until(() => host.querySelectorAll("[data-node]").length === 4);
    socket.emit(sessionTopic("s1"), {
      op: "event",
      topic: sessionTopic("s1"),
      event: makeEvent(1, { type: "user_message", text: "Ship it" }),
    });
    socket.emit(sessionTopic("s1"), { op: "subscribed", topic: sessionTopic("s1"), head_seq: 1 });
    await until(
      () => host.querySelectorAll('[aria-label^="Graph of the team"] svg g').length === 4,
    );
  });

  it("keeps the user's link when the address changes inside the task", async () => {
    const { host, socket } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
    });
    await until(() => host.querySelectorAll("[data-node]").length === 4);
    socket.emit(sessionTopic("s1"), {
      op: "event",
      topic: sessionTopic("s1"),
      event: makeEvent(1, { type: "user_message", text: "Ship it" }),
    });
    socket.emit(sessionTopic("s1"), { op: "subscribed", topic: sessionTopic("s1"), head_seq: 1 });
    const links = () => host.querySelectorAll('[aria-label^="Graph of the team"] svg g').length;
    await until(() => links() === 4);
    // Another tab of the right panel: the same task, the same graph.
    const tab = [...host.querySelectorAll<HTMLElement>('aside[aria-label="Task details"] a')].find(
      (link) => link.textContent === "Agents",
    )!;
    tab.click();
    await until(() => window.location.search.includes("panel=agents"));
    await new Promise((done) => setTimeout(done, 50));
    expect(links()).toBe(4);
  });

  it("says nothing wrong about an agent while another task's team is still being read", async () => {
    const other = makeSession("s9", 2000, { title: "Another task", status: "review" });
    let answer: (() => void) | undefined;
    const late = new Promise<void>((done) => (answer = done));
    const getGraph = (id: string) =>
      id === "s9" ? late.then(() => makeGraph()) : Promise.resolve(makeGraph());
    const { host } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [session, other],
      api: { getGraph, getTeam: () => Promise.resolve(team) },
    });
    await until(() => host.querySelector('[data-part="agent-header"]') !== null);
    // The other task, at an agent of its own, before its team has arrived.
    window.history.pushState(null, "", "/tasks/s9?agent=a9");
    window.dispatchEvent(new PopStateEvent("popstate"));
    await until(() => text(host).includes("Another task"));
    expect(text(host)).not.toContain("This agent is not part of this task");
    expect(text(host)).not.toContain("This agent cannot be written to");
    answer?.();
    // Once the team is known, an agent that is not in it is said to be so.
    await until(() => text(host).includes("This agent is not part of this task"));
  });

  it("goes back to the graph from the Flow tab, and has no Flow button of its own", async () => {
    const { host } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [session],
      api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
    });
    await until(() => host.querySelector('[data-part="agent-header"]') !== null);
    // The conversation's header names the agent only: the way back is the tool's own tab.
    const links = [...host.querySelectorAll<HTMLAnchorElement>("main a")];
    expect(links.filter((link) => link.textContent?.trim() === "Flow")).toHaveLength(0);
    const tab = find<HTMLAnchorElement>(host, 'a[aria-label="Flow"]');
    expect(tab.getAttribute("href")).toBe("/tasks/s1");
    tab.click();
    await until(() => host.querySelector('[aria-label^="Graph of the team"]') !== null);
    expect(window.location.search).toBe("");
  });

  describe("active time", () => {
    const timed = makeSession("s1", 1000, {
      title: "Ship the health check",
      status: "running",
      active_time: { spent_ms: 600_000, running_since: null },
    });
    const members = [
      { ...team[0], active_time: { spent_ms: 180_000, running_since: null } },
      { ...team[1], active_time: { spent_ms: 0, running_since: null } },
      team[2],
    ];
    const api = {
      getGraph: () => Promise.resolve(makeGraph()),
      getTeam: () => Promise.resolve(members),
    };
    const timeIn = (element: Element | null) =>
      element?.querySelector('[data-part="active-time"]')?.textContent ?? null;

    it("shows on each node the time of that agent's own session, the lead's included", async () => {
      const { host } = await mountApp("/tasks/s1", { sessions: [timed], api });
      await until(() => host.querySelectorAll("[data-node]").length === 4);
      const node = (id: string) => host.querySelector(`[data-node="session:${id}"]`);
      expect(timeIn(node("s1"))).toBe("3 min");
      expect(timeIn(node("s2"))).toBe("0 s");
      expect(timeIn(node("s3"))).toBeNull();
    });

    it("shows the same time in the chat header of the agent, and none for a subagent", async () => {
      const { host } = await mountApp("/tasks/s1?agent=a1", { sessions: [timed], api });
      const header = () => host.querySelector('[data-part="agent-header"]');
      await until(() => timeIn(header()) !== null);
      expect(timeIn(header())).toBe("3 min");
      window.history.pushState(null, "", "/tasks/s1?agent=sub2");
      window.dispatchEvent(new PopStateEvent("popstate"));
      await until(() => text(header()!).includes("reviewer of"));
      expect(timeIn(header())).toBeNull();
    });
  });

  it("works on a phone", async () => {
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      width: PHONE,
      api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
    });
    await until(() => host.querySelectorAll("[data-node]").length === 4);
    expect(text(host)).toContain("Drag to move, pinch to zoom.");
    // No right panel on a phone: the team and the task's info follow the graph.
    await until(() => host.querySelector('section[aria-label="Agents"]') !== null);
    for (const title of ["Steps", "To do", "Pull requests", "Issue", "Artifacts"])
      expect(host.querySelector(`section[aria-label="${title}"]`)).not.toBeNull();
  });

  it("opens an agent's conversation, live from its session's events, and writes to it", async () => {
    const sendMessage = vi.fn(() => Promise.resolve());
    const { host, socket } = await mountApp("/tasks/s1?agent=a2", {
      sessions: [session],
      api: {
        getGraph: () => Promise.resolve(makeGraph()),
        getTeam: () => Promise.resolve(team),
        sendMessage,
      },
    });
    await until(() => socket.subscriberCount(sessionTopic("s2")) > 0);
    const topic = sessionTopic("s2");
    socket.emit(topic, { op: "subscribed", topic, head_seq: 2 });
    socket.emit(topic, {
      op: "event",
      topic,
      event: makeEvent(1, { type: "user_message", text: "Add /health" }),
    });
    socket.emit(topic, {
      op: "event",
      topic,
      event: makeEvent(
        2,
        {
          type: "item_completed",
          item: { id: "t1", status: "completed", content: { kind: "text", text: "On it." } },
        },
        "a2",
      ),
    });
    await until(() => text(host).includes("On it."));
    expect(text(host)).toContain("Add /health");

    const box = host.querySelector<HTMLTextAreaElement>("textarea")!;
    box.value = "Also add a test";
    box.dispatchEvent(new Event("input", { bubbles: true }));
    await until(
      () => host.querySelector('[aria-label="Send"]')?.getAttribute("aria-disabled") !== "true",
    );
    host.querySelector<HTMLButtonElement>('[aria-label="Send"]')!.click();
    await until(() => sendMessage.mock.calls.length === 1);
    expect(sendMessage).toHaveBeenCalledWith("s2", { text: "Also add a test" });
  });

  it.each<Attention>(["working", "silent"])(
    "interrupts the turn of a lead that is %s, and only then",
    async (state) => {
      const interruptSession = vi.fn(() => Promise.resolve());
      const listSessions = vi.fn(() => Promise.resolve([session]));
      const { host, socket } = await mountApp("/tasks/s1?agent=a1", {
        api: {
          getGraph: () => Promise.resolve(makeGraph()),
          getTeam: () => Promise.resolve(team.map((member) => ({ ...member, state }))),
          listSessions,
          interruptSession,
        },
      });
      await until(() => host.querySelector('[aria-label="Interrupt the turn"]') !== null);
      const reads = listSessions.mock.calls.length;
      host.querySelector<HTMLButtonElement>('[aria-label="Interrupt the turn"]')!.click();
      await until(() => interruptSession.mock.calls.length === 1);
      expect(interruptSession).toHaveBeenCalledWith("s1");
      // A list read now would be older than the upsert that follows, and undo it.
      expect(listSessions.mock.calls.length).toBe(reads);
      // The session rests after the answer: the task list's socket says so, and the control goes.
      socket.emit(TOPIC_SESSIONS, {
        op: "session_upserted",
        session: { ...session, status: "review", attention: "review" },
      });
      await until(() => host.querySelector('[aria-label="Interrupt the turn"]') === null);
    },
  );

  it("offers no interrupt for an agent that is not at work", async () => {
    const { host } = await mountApp("/tasks/s1?agent=a2", {
      sessions: [session, makeSession("s2", 1000, { status: "review", root_session_id: "s1" })],
      api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
    });
    await until(() => text(host).includes("API: add /health"));
    expect(host.querySelector('[aria-label="Interrupt the turn"]')).toBeNull();
  });

  it("says why an interrupt was refused", async () => {
    const { host } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [session],
      api: {
        getGraph: () => Promise.resolve(makeGraph()),
        getTeam: () => Promise.resolve(team),
        interruptSession: () => Promise.reject(new Error("there is no turn to interrupt")),
      },
    });
    await until(() => host.querySelector('[aria-label="Interrupt the turn"]') !== null);
    host.querySelector<HTMLButtonElement>('[aria-label="Interrupt the turn"]')!.click();
    await until(() => text(host).includes("Not interrupted: there is no turn to interrupt"));
  });

  it("says a subagent cannot be written to", async () => {
    const { host } = await mountApp("/tasks/s1?agent=sub1", {
      sessions: [session],
      api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
    });
    await until(() => text(host).includes("cannot be written to"));
    expect(host.querySelector("textarea")).toBeNull();
  });

  it("answers a question, decides a permission and resumes a stop, in place", async () => {
    const answerQuestion = vi.fn(() => Promise.resolve());
    const resolvePermission = vi.fn(() => Promise.resolve());
    const resumeSession = vi.fn(() => Promise.resolve());
    const { host, socket } = await mountApp("/tasks/s1?agent=a2", {
      sessions: [session],
      api: {
        getGraph: () => Promise.resolve(makeGraph()),
        getTeam: () => Promise.resolve(team),
        getBrowser: () => Promise.resolve(makeBrowserStatus()),
        listRunners: () => Promise.resolve([]),
        answerQuestion,
        resolvePermission,
        resumeSession,
      },
    });
    await until(() => socket.subscriberCount(sessionTopic("s2")) > 0);
    const topic = sessionTopic("s2");
    const bodies: EventBody[] = [
      {
        type: "question_asked",
        question: { id: "q1", text: "Top or bottom?", options: ["Top", "Bottom"], gate: false },
      },
      {
        type: "permission_requested",
        request: {
          id: "p1",
          tool_name: "Bash",
          tool_kind: "execute",
          title: "terraform apply",
          input: {},
          item_id: null,
        },
      },
      { type: "error", message: "You've hit your session limit." },
      { type: "session_status", status: "waiting", reason: "limit" },
    ];
    // As the server does: the conversation shows once its replay is known to be complete.
    socket.emit(topic, { op: "subscribed", topic, head_seq: bodies.length });
    bodies.forEach((body, index) =>
      socket.emit(topic, { op: "event", topic, event: makeEvent(index + 1, body, "a2") }),
    );
    await until(() => text(host).includes("Usage limit reached"));
    const click = (label: string) =>
      [...host.querySelectorAll("button")]
        .find((one) => one.textContent?.trim() === label)!
        .click();
    // What waits is asked one at a time: the question first, then the permission.
    expect(text(host)).toContain("1 of 2");
    click("Bottom");
    await until(() => answerQuestion.mock.calls.length === 1);
    expect(answerQuestion).toHaveBeenCalledWith("s2", "q1", { answer: "Bottom" });
    socket.emit(topic, {
      op: "event",
      topic,
      event: makeEvent(5, {
        type: "question_answered",
        question_id: "q1",
        answer: "Bottom",
        by: "user",
      }),
    });
    await until(() => text(host).includes("2 of 2"));
    click("Allow for this agent");
    click("Resume now on mock");
    await until(() => resumeSession.mock.calls.length === 1);
    expect(resolvePermission).toHaveBeenCalledWith("s2", "p1", { decision: "allow_session" });
    expect(resumeSession).toHaveBeenCalledWith("s2");
    expect(text(host)).toContain("hit your session limit");
    // The question stays as asked, with the answer under it.
    expect(text(host)).toContain("Top or bottom?You answeredBottom");
  });

  describe("a task that waits on a usage limit", () => {
    const click = (host: Element, label: string) =>
      [...host.querySelectorAll("button")]
        .find((one) => one.textContent?.trim() === label)!
        .click();

    async function waitingOnLimit(autoResume: boolean | undefined, resumeAt: number | undefined) {
      const setAutoResume = vi.fn(() => Promise.resolve());
      const waiting = makeSession("s2", 1001, {
        title: "API: add /health",
        status: "waiting",
        ...(autoResume === undefined ? {} : { auto_resume: autoResume }),
      });
      const mounted = await mountApp("/tasks/s1?agent=a2", {
        sessions: [session, waiting],
        api: {
          getGraph: () => Promise.resolve(makeGraph()),
          getTeam: () => Promise.resolve(team),
          getBrowser: () => Promise.resolve(makeBrowserStatus()),
          listRunners: () => Promise.resolve([]),
          setAutoResume,
        },
      });
      await until(() => mounted.socket.subscriberCount(sessionTopic("s2")) > 0);
      const topic = sessionTopic("s2");
      const bodies: EventBody[] = [
        { type: "session_status", status: "waiting", reason: "limit" },
        ...(resumeAt === undefined ? [] : [{ type: "auto_resume_armed", at: resumeAt } as const]),
      ];
      mounted.socket.emit(topic, { op: "subscribed", topic, head_seq: bodies.length });
      bodies.forEach((body, index) =>
        mounted.socket.emit(topic, {
          op: "event",
          topic,
          event: makeEvent(index + 1, body, "a2"),
        }),
      );
      await until(() => text(mounted.host).includes("Usage limit reached"));
      return { ...mounted, setAutoResume };
    }

    it("says when it continues by itself and lets the user turn that off, resume now staying", async () => {
      const { host, setAutoResume } = await waitingOnLimit(undefined, Date.now() + 5 * 60_000);
      // Five minutes ahead is tomorrow in the last minutes of a day: then the day is named too.
      await until(() => /Continues automatically at [^.]*\d/.test(text(host)));
      expect(text(host)).toContain("Resume now on mock");
      click(host, "Turn off for this task");
      await until(() => setAutoResume.mock.calls.length === 1);
      expect(setAutoResume).toHaveBeenCalledWith("s2", false);
      await until(() => text(host).includes("Automatic resume is off for this task."));
      expect(text(host)).not.toContain("Continues automatically");
      expect(text(host)).toContain("Resume now on mock");
    });

    it("offers to turn it on when it is off, and still resumes now", async () => {
      const { host, setAutoResume } = await waitingOnLimit(false, undefined);
      await until(() => text(host).includes("Automatic resume is off for this task."));
      expect(text(host)).toContain("Resume now on mock");
      click(host, "Continue when usage is back");
      await until(() => setAutoResume.mock.calls.length === 1);
      expect(setAutoResume).toHaveBeenCalledWith("s2", true);
      await until(() => !text(host).includes("Automatic resume is off"));
    });
  });

  it("says when this browser is not paired", async () => {
    const { host } = await mountApp("/tasks/s1?agent=a2", {
      sessions: [session],
      api: {
        getGraph: () => Promise.resolve(makeGraph()),
        getTeam: () => Promise.resolve(team),
        getBrowser: () => Promise.resolve(makeBrowserStatus({ paired: false })),
      },
    });
    await until(() => text(host).includes("need a paired browser"));
  });
});

describe("the Flow graph: what each agent does now", () => {
  const MIN = 60_000;
  const quiet = { running: null, open_tools: 0, last_output_at: null, turn_started_at: null };

  it("says on a node which tool runs, warns when it is silent, and lists the running subagents", async () => {
    const now = Date.now();
    const members = [
      makeTeamMember("s1", {
        agent_id: "a1",
        name: "Ship the health check",
        role: "planner",
        activity: {
          ...quiet,
          running: { kind: "execute", title: "cargo test", started_at: now - 30 * MIN },
          open_tools: 1,
          last_output_at: now - 6 * MIN,
          turn_started_at: now - 40 * MIN,
          waiting_for: [],
        },
      }),
      makeTeamMember("s2", {
        agent_id: "a2",
        name: "API: add /health",
        role: "coder",
        activity: {
          ...quiet,
          running: { kind: "edit", title: "src/api.rs", started_at: now - 4 * MIN },
          open_tools: 1,
          last_output_at: now - 2_000,
          turn_started_at: now - 9 * MIN,
          waiting_for: [],
        },
      }),
    ];
    const graph = makeGraph();
    const sub = graph.nodes.find((node) => node.id === "agent:sub2");
    if (sub !== undefined)
      sub.activity = { ...quiet, turn_started_at: now - 40_000, waiting_for: [] };
    const { host } = await mountApp("/tasks/s1", {
      sessions: [session],
      api: { getGraph: () => Promise.resolve(graph), getTeam: () => Promise.resolve(members) },
    });
    const node = (id: string) => host.querySelector(`[data-node="session:${id}"]`) as HTMLElement;
    await until(() => text(node("s2")).includes("Running src/api.rs · 4 min"));
    // The planner's tool is silent: the line warns, and the node explains why on hover.
    expect(text(node("s1"))).toContain("Silent for 6 min");
    const warning = node("s1").querySelector("[data-silent]") as HTMLElement;
    expect(warning.style.color).toBe("var(--c-state-question)");
    expect(node("s1").querySelector("[title]")?.getAttribute("title")).toMatch(
      /^No output since .*\. The agent may be waiting on a long command\. You can interrupt the turn from its conversation\.$/,
    );
    // The running subagent shows by what it was asked to do; the finished one only in the count.
    expect(text(node("s1"))).toContain("2 subagents");
    expect(text(node("s1"))).toContain("↳reviewer · 40 s");
    expect(text(node("s1"))).not.toContain("explorer");
  });
});
