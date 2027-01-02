import { sessionTopic, TOPIC_SESSIONS } from "@calin/client/api/socket";
import type { Session } from "@calin/client/gen/Session";
import type { TaskStep } from "@calin/client/gen/TaskStep";
import { makeDetail, makeEvent, makeSession } from "@calin/client/testing/fixtures";
import {
  agentNode,
  makeGraph,
  makeSubagent,
  makeTeamMember,
} from "@calin/client/testing/orchestration";
import { afterEach, beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { mountApp, until } from "../../test/app";
import { find, settle, unmountAll } from "../../test/render";
import { RELOAD_DELAY_MS } from "./useTeam";

/** What watches the size of elements; the DOM of the tests has no layout, so a test says it changed. */
const resizers = new Map<Element, () => void>();
beforeEach(() => {
  resizers.clear();
  vi.stubGlobal(
    "ResizeObserver",
    class {
      callback: () => void;
      constructor(callback: () => void) {
        this.callback = callback;
      }
      observe(target: Element) {
        resizers.set(target, this.callback);
      }
      disconnect() {}
    },
  );
});
afterEach(() => vi.unstubAllGlobals());

const root = makeSession("s1", 1000, { title: "Ship the health check", status: "running" });
const child = (id: string) =>
  makeSession(id, 2000, { status: "running", parent_session_id: "s1", root_session_id: "s1" });
const planner = makeTeamMember("s1", { agent_id: "a1", name: "Ship", role: "planner" });
const coder = makeTeamMember("s2", { agent_id: "a2", name: "Export route", role: "coder" });
const reviewer = makeTeamMember("s3", {
  agent_id: "a3",
  name: "Review branch",
  role: "reviewer",
  state: "question",
});
const step = (title: string, state: TaskStep["state"]): TaskStep => ({
  title,
  state,
  started_at: null,
  finished_at: null,
  spent_ms: null,
});

/** The fixture's tree, whose lead also has a command running in the background. */
const graph = () => {
  const tree = makeGraph();
  tree.nodes.push(
    agentNode(makeSubagent("cmd", "shell"), "agent:a1", { label: "Watch the build" }),
  );
  return tree;
};

async function openChat(
  options: { agent?: string; team?: () => (typeof planner)[]; steps?: TaskStep[] } = {},
) {
  const { agent = "a1", team = () => [planner, coder, reviewer], steps = [] } = options;
  const getSession = vi.fn(async () => ({ ...makeDetail(root), steps }));
  const app = await mountApp(`/tasks/s1?agent=${agent}`, {
    sessions: [root, child("s2"), child("s3")],
    api: { getGraph: async () => graph(), getTeam: async () => team(), getSession },
  });
  await until(() => app.host.querySelector('[data-part="agent-header"]') !== null);
  await until(() => app.host.textContent?.includes("Working") === true);
  return app;
}
const toggle = (host: HTMLElement) =>
  host.querySelector<HTMLButtonElement>('button[data-part="activity-strip"]');
const list = (host: HTMLElement) => host.querySelector('[data-part="activity-list"]');
const items = (host: HTMLElement) => [...host.querySelectorAll('[data-part="activity-list"] li')];
const itemOf = (host: HTMLElement, text: string) =>
  items(host).find((item) => item.textContent?.includes(text));

describe("the activity strip", () => {
  it("says in one line what runs, folded until the user opens it, and remembers that", async () => {
    const { host } = await openChat({
      steps: [step("Plan", "done"), step("Build the route", "running")],
    });
    await until(() => host.querySelector('[data-part="activity-step"]') !== null);
    expect(toggle(host)?.getAttribute("aria-label")).toBe(
      "Background activity: Step 2 of 2: Build the route · 1 needs you · 3 agents · 1 command in background",
    );
    expect(toggle(host)?.getAttribute("aria-expanded")).toBe("false");
    expect(list(host)).toBeNull();
    // The line in the header it replaces is gone.
    expect(host.querySelector('[data-part="agent-header"]')?.textContent).not.toContain(
      "background",
    );

    toggle(host)!.click();
    await settle();
    expect(toggle(host)?.getAttribute("aria-expanded")).toBe("true");
    expect(items(host)).toHaveLength(5);
    unmountAll();
    const again = await openChat({ agent: "a2", team: () => [planner, coder, reviewer] });
    expect(toggle(again.host)).toBeNull();
    unmountAll();
    const back = await openChat();
    expect(list(back.host)).not.toBeNull();
  });

  it("links agents and subagents to their conversation, and not a command", async () => {
    const { host } = await openChat();
    toggle(host)!.click();
    await settle();
    const hrefOf = (text: string) => itemOf(host, text)?.querySelector("a")?.getAttribute("href");
    expect(hrefOf("Export route")).toContain("agent=a2");
    expect(hrefOf("tester")).toContain("agent=sub3");
    expect(itemOf(host, "Watch the build")).toBeDefined();
    expect(itemOf(host, "Watch the build")?.textContent).toContain("command");
    expect(hrefOf("Watch the build")).toBeUndefined();
    expect(itemOf(host, "Review branch")?.textContent).toContain("Needs you");
    // Durations tick: nothing may read them out.
    expect(list(host)?.closest("[aria-live], [role=status], [role=timer]")).toBeNull();
  });

  it("shows no strip in a subagent's chat, nor the task's step in a child's", async () => {
    const steps = [step("Build the route", "running")];
    const sub = await openChat({ agent: "sub2", steps });
    expect(sub.host.querySelector('[data-part="activity-strip"]')).toBeNull();
    unmountAll();
    const lead = await openChat({ agent: "a3", steps });
    await until(() => toggle(lead.host) !== null);
    expect(toggle(lead.host)?.textContent).not.toContain("Step");
  });

  it("shows a step alone with nothing to unfold", async () => {
    const quiet = async () => ({ ...makeGraph(), nodes: graph().nodes.slice(0, 2), edges: [] });
    const { host } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [root],
      api: {
        getGraph: quiet,
        getTeam: async () => [planner],
        getSession: async () => ({ ...makeDetail(root), steps: [step("Plan", "running")] }),
      },
    });
    await until(() => host.querySelector('[data-part="activity-step"]') !== null);
    expect(toggle(host)).toBeNull();
    expect(list(host)).toBeNull();
  });

  it("drops the step once the task is stopped, and keeps it while the lead rests", async () => {
    let session: Session = { ...root, status: "review" };
    const steps = [step("Build", "running")];
    const { host, socket } = await mountApp("/tasks/s1?agent=a1", {
      sessions: [session],
      api: {
        getGraph: async () => graph(),
        getTeam: async () => [planner],
        getSession: async () => ({ ...makeDetail(session), steps }),
      },
    });
    const shownStep = () => host.querySelector('[data-part="activity-step"]')?.textContent;
    await until(() => shownStep() !== undefined);
    expect(shownStep()).toBe("Step 1 of 1: Build");
    session = { ...session, status: "cancelled", head_seq: 9, updated_at: 3000 };
    socket.emit(TOPIC_SESSIONS, { op: "session_upserted", session });
    await until(() => shownStep() === undefined);
    expect(shownStep()).toBeUndefined();
  });

  it("keeps the rows, and the focus on one, when the team is read again", async () => {
    let team = [planner, coder, reviewer];
    const { host, socket } = await openChat({ team: () => team });
    toggle(host)!.click();
    await settle();
    const row = itemOf(host, "Review branch")!;
    row.querySelector("a")!.focus();
    team = [planner, { ...reviewer, state: "working" }];
    socket.emit(TOPIC_SESSIONS, {
      op: "session_upserted",
      session: { ...child("s2"), status: "done", head_seq: 9, updated_at: 3000 },
    });
    await until(() => itemOf(host, "Export route") === undefined);
    expect(itemOf(host, "Review branch")).toBe(row);
    expect(row.textContent).not.toContain("Needs you");
    expect(document.activeElement).toBe(row.querySelector("a"));
  });

  it("reads the team again when an agent falls silent, which no event says", async () => {
    let team = [planner, coder];
    const { host, socket } = await openChat({ team: () => team });
    toggle(host)!.click();
    await settle();
    expect(itemOf(host, "Export route")?.textContent).not.toContain("Needs you");
    // Opening the page reads the team again once: not that read, but the one silence asks for.
    await new Promise((over) => setTimeout(over, 2 * RELOAD_DELAY_MS));
    team = [planner, { ...coder, state: "silent" }];
    socket.emit(TOPIC_SESSIONS, {
      op: "session_upserted",
      session: { ...child("s2"), attention: "silent" },
    });
    await until(() => itemOf(host, "Export route")?.textContent?.includes("Needs you") === true);
    expect(itemOf(host, "Export route")?.textContent).toContain("Needs you");
  });
});

describe("the conversation when the strip changes height", () => {
  const page = () => document.scrollingElement!;
  const size = (scrollHeight: number) => {
    Object.defineProperty(page(), "scrollHeight", { configurable: true, value: scrollHeight });
    Object.defineProperty(page(), "clientHeight", { configurable: true, value: 500 });
  };
  const scrollTo = (top: number) => {
    page().scrollTop = top;
    page().dispatchEvent(new Event("scroll"));
  };
  afterEach(() => {
    const own = page() as unknown as Record<string, unknown>;
    delete own.scrollHeight;
    delete own.clientHeight;
    page().scrollTop = 0;
  });

  /** The chat with something said, read to the end of a page 2000 px high. */
  async function reading() {
    const { host, socket } = await openChat();
    const topic = sessionTopic("s1");
    await until(() => socket.subscriberCount(topic) > 0);
    socket.emit(topic, {
      op: "event",
      topic,
      event: makeEvent(1, { type: "user_message", text: "Please plan it" }, null),
    });
    socket.emit(topic, { op: "subscribed", topic, head_seq: 1 });
    await until(() => host.textContent?.includes("Please plan it") === true);
    size(2000);
    scrollTo(1500);
    const strip = find(host, '[data-part="activity-strip"]').parentElement!.parentElement!;
    const grow = () => {
      size(2200);
      resizers.get(strip)!();
    };
    return { grow };
  }

  it("keeps the newest in view for a reader at the end", async () => {
    const { grow } = await reading();
    grow();
    expect(page().scrollTop).toBe(2200);
  });

  it("does not move a reader further up", async () => {
    const { grow } = await reading();
    scrollTo(900);
    grow();
    expect(page().scrollTop).toBe(900);
  });
});
