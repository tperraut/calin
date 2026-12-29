import { sessionTopic } from "@calin/client/api/socket";
import { makeEvent, makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { afterEach, beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { UI_KEY } from "../../app/ui";
import { mountApp, until } from "../../test/app";
import { settle, unmountAll } from "../../test/render";

/** The observers the conversation made, so that a test says when the mark is on screen. */
const watchers: Array<{
  callback: IntersectionObserverCallback;
  target?: Element;
  gone: boolean;
}> = [];
class FakeObserver {
  watcher: (typeof watchers)[number];
  constructor(callback: IntersectionObserverCallback) {
    this.watcher = { callback, gone: false };
    watchers.push(this.watcher);
  }
  observe(target: Element) {
    this.watcher.target = target;
  }
  disconnect() {
    this.watcher.gone = true;
  }
}
const scrolled = vi.fn();
beforeEach(() => {
  watchers.length = 0;
  scrolled.mockClear();
  vi.stubGlobal("IntersectionObserver", FakeObserver);
  // jsdom has no layout: the call is what is checked.
  Element.prototype.scrollIntoView = function (this: Element, options?: ScrollIntoViewOptions) {
    scrolled(this, options);
  };
});
afterEach(() => vi.unstubAllGlobals());

/** Tells the live observer of the mark where the mark is: on screen, or above or below it. */
function markIs(where: "visible" | "above" | "below", moved = true) {
  // Seen counts once the list moved (the first look can be before it reaches the end).
  if (where === "visible" && moved) document.scrollingElement?.dispatchEvent(new Event("scroll"));
  const live = watchers.filter((one) => !one.gone && one.target !== undefined).at(-1)!;
  live.callback(
    [
      {
        isIntersecting: where === "visible",
        boundingClientRect: { top: where === "above" ? -50 : 900 },
        rootBounds: { top: 0 },
        target: live.target,
      } as unknown as IntersectionObserverEntry,
    ],
    {} as IntersectionObserver,
  );
}
const jump = (host: HTMLElement) =>
  host.querySelector<HTMLButtonElement>('button[aria-label="Jump to new messages"]');
const dismiss = (host: HTMLElement) =>
  host.querySelector<HTMLButtonElement>('button[aria-label="Dismiss new messages mark"]');

const session = makeSession("s1", 1000, { title: "Ship the health check", status: "running" });
const team = [makeTeamMember("s1", { agent_id: "a1", name: "Ship the health check" })];
const topic = sessionTopic("s1");

/** Opens the conversation on a server that holds the user's request and `replies` answers. */
async function visit(replies: number, question?: string) {
  const { host, socket } = await mountApp("/tasks/s1?agent=a1", {
    sessions: [session],
    api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
  });
  await until(() => socket.subscriberCount(topic) > 0);
  const say = (seq: number) =>
    socket.emit(topic, {
      op: "event",
      topic,
      event: makeEvent(
        seq,
        {
          type: "item_completed",
          item: {
            id: `t${seq}`,
            status: "completed",
            content: { kind: "text", text: `Answer ${seq}` },
          },
        },
        "a1",
      ),
    });
  socket.emit(topic, {
    op: "event",
    topic,
    event: question
      ? makeEvent(
          1,
          {
            type: "question_asked",
            question: { id: "q", text: question, options: ["Yes"], gate: false },
          },
          "a1",
        )
      : makeEvent(1, { type: "user_message", text: "Please plan it" }, null),
  });
  for (let seq = 2; seq <= replies + 1; seq += 1) {
    // The frames of a replay do not come in one go: the screen settles between them.
    await settle();
    say(seq);
  }
  // As the server does (proto/ws.go): the replay first, then the frame that says it is complete.
  socket.emit(topic, { op: "subscribed", topic, head_seq: replies + 1 });
  await until(() => host.textContent?.includes(`Answer ${replies + 1}`) === true);
  await settle();
  return { host, socket, say };
}

const mark = (host: HTMLElement) => host.querySelector('[data-part="new-mark"]');
const older = (host: HTMLElement) =>
  host.querySelector<HTMLButtonElement>('[data-part="show-older"]');
const answers = (host: HTMLElement) =>
  [...host.querySelectorAll("p")]
    .map((p) => p.textContent)
    .filter((text) => text?.startsWith("Answer "));

async function openPartial(places: Record<string, string>) {
  localStorage.setItem(UI_KEY, JSON.stringify({ places: { s1: places } }));
  const events = Array.from({ length: 600 }, (_, i) =>
    makeEvent(
      i + 1,
      {
        type: "item_completed",
        item: {
          id: `t${i + 1}`,
          status: "completed",
          content: { kind: "text", text: `Answer ${i + 1}` },
        },
      },
      "a1",
    ),
  );
  const getConversation = vi.fn(async (_id: string, full = false) => ({
    head_seq: events.length,
    events: full ? events : [events[0]!, ...events.slice(-40)],
    recent_from: full ? 1 : 561,
    has_older: !full,
    prompts: 0,
    questions: 0,
  }));
  const { host } = await mountApp("/tasks/s1?agent=a1", {
    sessions: [{ ...session, head_seq: events.length }],
    api: { getGraph: async () => makeGraph(), getTeam: async () => team, getConversation },
  });
  await until(() => answers(host).at(-1) === "Answer 600");
  return { host, getConversation };
}

describe("a partial conversation", () => {
  it("only requests missing history once local pages run out", async () => {
    const { host, getConversation } = await openPartial({});
    expect(answers(host)).toHaveLength(30);
    older(host)!.click();
    await settle();
    expect(answers(host).at(0)).toBe("Answer 561");
    expect(getConversation).toHaveBeenCalledTimes(1);
    older(host)!.click();
    await until(() => answers(host).at(0) === "Answer 531");
    expect(getConversation).toHaveBeenLastCalledWith("s1", true);
    expect(answers(host)).toHaveLength(70);
  });

  it("remembers a missing seen key until the user asks to jump", async () => {
    const { host, getConversation } = await openPartial({ "seen:a1": "item:t550" });
    expect(getConversation).toHaveBeenCalledTimes(1);
    expect(mark(host)).toBeNull();
    jump(host)!.click();
    await until(() => mark(host) !== null);
    expect(getConversation).toHaveBeenLastCalledWith("s1", true);
    expect(afterMark(host)).toContain("Answer 551");
    expect(afterMark(host)).not.toContain("Answer 550");
    expect(scrolled).toHaveBeenCalledWith(mark(host), { block: "start" });
  });
});

describe("a long conversation", () => {
  it("opens on the last 30 blocks and keeps them as replies arrive or older pages open", async () => {
    const { host, say } = await visit(64);
    expect(answers(host)).toHaveLength(30);
    expect(answers(host).at(0)).toBe("Answer 36");
    say(66);
    await settle();
    expect(answers(host).at(0)).toBe("Answer 36");
    expect(answers(host).at(-1)).toBe("Answer 66");
    older(host)!.click();
    await settle();
    expect(document.activeElement?.getAttribute("aria-label")).toBe("Conversation");
    expect(answers(host).at(0)).toBe("Answer 6");
    older(host)!.click();
    await settle();
    expect(host.textContent).toContain("Please plan it");
    expect(answers(host)).toHaveLength(65);
    expect(older(host)).toBeNull();
  });

  it("keeps a pending question available when its message is outside the window", async () => {
    const { host } = await visit(35, "Go ahead?");
    expect(host.querySelector('[data-part="asked-below"]')).toBeNull();
    expect(host.querySelector('[data-part="waiting"]')?.textContent).toContain("Go ahead?");
  });

  it("keeps expanded history across panels and starts a fresh page for another agent", async () => {
    const { host, socket } = await visit(35);
    older(host)!.click();
    await settle();
    window.history.pushState(null, "", "/tasks/s1?agent=a1&panel=agents");
    window.dispatchEvent(new PopStateEvent("popstate"));
    await settle();
    expect(answers(host)).toHaveLength(35);

    window.history.pushState(null, "", "/tasks/s1?agent=a2");
    window.dispatchEvent(new PopStateEvent("popstate"));
    const child = sessionTopic("s2");
    await until(() => socket.subscriberCount(child) > 0);
    for (let seq = 1; seq <= 35; seq++) {
      socket.emit(child, {
        op: "event",
        topic: child,
        event: {
          ...makeEvent(seq, { type: "user_message", text: `Child ${seq}` }),
          session_id: "s2",
        },
      });
    }
    socket.emit(child, { op: "subscribed", topic: child, head_seq: 35 });
    await until(() => host.textContent?.includes("Child 35") === true);
    expect(answers(host)).toHaveLength(0);
    expect(host.querySelectorAll("[data-own]")).toHaveLength(30);
  });

  it("can jump to new messages even when they start before the rendered page", async () => {
    await visit(1);
    unmountAll();
    const { host } = await visit(40);
    expect(mark(host)).toBeNull();
    jump(host)!.click();
    await settle();
    expect(mark(host)).not.toBeNull();
    expect(afterMark(host)).toContain("Answer 3");
    expect(scrolled).toHaveBeenCalledWith(mark(host), { block: "start" });
    expect(jump(host)).toBeNull();
  });
});
/** What follows the mark, up to the end of the conversation. */
const afterMark = (host: HTMLElement) => {
  const range = document.createRange();
  range.setStartAfter(mark(host)!);
  range.setEndAfter(host.lastChild!);
  return range.toString();
};

describe("the New mark of a conversation", () => {
  it("shows where the user left, only on a visit that finds something new", async () => {
    // A first visit has nothing to compare with.
    const first = await visit(1);
    expect(mark(first.host)).toBeNull();
    // What arrives while the user reads is read, not new.
    first.say(3);
    await until(() => first.host.textContent?.includes("Answer 3") === true);
    expect(mark(first.host)).toBeNull();
    unmountAll();

    // Two more answers came while the user was away: the mark sits before the first of them.
    const second = await visit(4);
    expect(mark(second.host)?.getAttribute("role")).toBe("separator");
    expect(mark(second.host)?.textContent).toBe("New");
    const rest = afterMark(second.host);
    expect(rest).not.toContain("Answer 3");
    expect(rest).toContain("Answer 4");
    expect(rest).toContain("Answer 5");
    // The view stays at the end: nothing scrolls to the mark by itself.
    await new Promise((resolve) => requestAnimationFrame(resolve));
    expect(scrolled).not.toHaveBeenCalled();
    // It stays where it is while the user reads on.
    second.say(6);
    await until(() => second.host.textContent?.includes("Answer 6") === true);
    expect(second.host.querySelectorAll('[data-part="new-mark"]').length).toBe(1);
    expect(afterMark(second.host)).toContain("Answer 4");
    unmountAll();

    // Nothing new since: no mark.
    const third = await visit(5);
    expect(mark(third.host)).toBeNull();
    // And no pill without a mark.
    expect(jump(third.host)).toBeNull();
  });
});

/** A visit that finds a mark: two answers came while the user was away. */
async function visitWithMark() {
  await visit(1);
  unmountAll();
  const { host } = await visit(3);
  expect(mark(host)).not.toBeNull();
  return host;
}

describe("the Bottom pill", () => {
  const bottom = (host: HTMLElement) =>
    host.querySelector<HTMLButtonElement>('button[aria-label="Go to the bottom"]');
  /** jsdom has no layout: gives the page a height and a place in it, then says it scrolled. */
  function scrollPage(top: number) {
    const page = document.scrollingElement!;
    Object.defineProperty(page, "scrollHeight", { configurable: true, value: 2000 });
    Object.defineProperty(page, "clientHeight", { configurable: true, value: 500 });
    page.scrollTop = top;
    page.dispatchEvent(new Event("scroll"));
  }
  afterEach(() => {
    const page = document.scrollingElement as unknown as Record<string, unknown>;
    delete page.scrollHeight;
    delete page.clientHeight;
    document.scrollingElement!.scrollTop = 0;
  });

  it.each([
    ["425:item:t525", "Answer 525"],
    ["425", "Answer 1"],
  ])("loads the missing page before restoring %s", async (saved, first) => {
    scrollPage(0);
    const { host, getConversation } = await openPartial({ "scroll:a1": saved });
    await until(() => document.scrollingElement!.scrollTop === 425);
    expect(answers(host).at(0)).toBe(first);
    expect(getConversation).toHaveBeenLastCalledWith("s1", true);
  });

  it("restores a pre-window scroll offset and opens at the latest page after reading to the end", async () => {
    localStorage.setItem(UI_KEY, JSON.stringify({ places: { s1: { "scroll:a1": "425" } } }));
    scrollPage(0);
    const { host } = await visit(35);
    await until(() => document.scrollingElement!.scrollTop === 425);
    expect(answers(host)).toHaveLength(35);
    scrollPage(1500);
    unmountAll();
    const back = await visit(35);
    expect(answers(back.host)).toHaveLength(30);
    await until(() => document.scrollingElement!.scrollTop === 2000);
  });

  it("anchors the first visible card while paging up and restores the expanded page on return", async () => {
    const { host, say } = await visit(64);
    const page = document.scrollingElement!;
    const anchor = older(host)!.nextElementSibling!;
    vi.spyOn(anchor, "getBoundingClientRect").mockImplementation(
      () =>
        new DOMRect(
          0,
          (answers(host).at(0) === "Answer 36" ? 100 : 1300) - page.scrollTop,
          400,
          70,
        ),
    );
    scrollPage(1500);
    scrollPage(50);
    await settle();
    expect(answers(host).at(0)).toBe("Answer 6");
    expect(anchor.getBoundingClientRect().top).toBe(50);
    scrollPage(1100);
    say(66);
    await settle();
    await new Promise((resolve) => requestAnimationFrame(resolve));
    expect(page.scrollTop).toBe(1100);
    expect(bottom(host)).not.toBeNull();
    unmountAll();
    page.scrollTop = 0;
    const back = await visit(66);
    await until(() => page.scrollTop === 1100);
    expect(answers(back.host).at(0)).toBe("Answer 6");
    expect(answers(back.host).at(-1)).toBe("Answer 67");
    expect(bottom(back.host)).not.toBeNull();
  });

  it("shows only while the user reads away from the end, and goes back to the end", async () => {
    const host = await visitWithMark();
    await settle();
    expect(bottom(host)).toBeNull();
    scrollPage(200);
    await settle();
    expect(bottom(host)?.textContent).toContain("Bottom");
    // Within a few pixels of the end is the end.
    scrollPage(1490);
    await settle();
    expect(bottom(host)).toBeNull();
    scrollPage(200);
    await settle();
    bottom(host)!.click();
    await settle();
    expect(bottom(host)).toBeNull();
    await until(() => document.scrollingElement!.scrollTop === 2000);
  });
});

describe("the Jump to new pill", () => {
  it("shows only while the mark is off screen, with an arrow towards it", async () => {
    const host = await visitWithMark();
    await settle();
    expect(jump(host)).toBeNull();
    markIs("above");
    await settle();
    expect(jump(host)?.textContent).toContain("Jump to new");
    expect(jump(host)?.querySelector("svg")).not.toBeNull();
    const up = jump(host)?.innerHTML;
    markIs("below");
    await settle();
    expect(jump(host)?.innerHTML).not.toBe(up);
  });

  it("goes for good once the mark was on screen", async () => {
    const host = await visitWithMark();
    markIs("below");
    await settle();
    expect(jump(host)).not.toBeNull();
    markIs("visible");
    await settle();
    expect(jump(host)).toBeNull();
    // It does not come back when the mark scrolls away.
    markIs("above");
    await settle();
    expect(jump(host)).toBeNull();
    expect(mark(host)).not.toBeNull();
  });

  it("does not count a first look, before the list moved, as seeing the mark", async () => {
    const host = await visitWithMark();
    markIs("visible", false);
    markIs("below");
    await settle();
    expect(jump(host)).not.toBeNull();
  });

  it("takes the user to the mark when clicked", async () => {
    const host = await visitWithMark();
    markIs("above");
    await settle();
    jump(host)!.click();
    await settle();
    expect(scrolled).toHaveBeenCalledWith(mark(host), { block: "start" });
    expect(jump(host)).toBeNull();
    expect(mark(host)).not.toBeNull();
  });

  it("removes the mark and itself when the cross is clicked", async () => {
    const host = await visitWithMark();
    markIs("above");
    await settle();
    expect(dismiss(host)).not.toBeNull();
    dismiss(host)!.click();
    await settle();
    expect(mark(host)).toBeNull();
    expect(jump(host)).toBeNull();
    expect(dismiss(host)).toBeNull();
  });
});
