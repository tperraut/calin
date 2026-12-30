import { TOPIC_SESSIONS } from "@calin/client/api/socket";
import { makeSession } from "@calin/client/testing/fixtures";
import { makeWorkPull } from "@calin/client/testing/work";
import { flush } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE } from "../../test/app";
import { find, settle } from "../../test/render";
import { CARD_CLOSE_MS, CARD_OPEN_MS } from "./TaskRow";

const task = () =>
  makeSession("run", 1000, {
    title: "Export invoices as PDF",
    status: "waiting",
    attention: "permission",
    attached_repos: [
      { id: "r1", repo_id: "api", name: "api", mode: "write", primary: true },
      { id: "r2", repo_id: "web", name: "web", mode: "write", primary: false },
    ],
    linked_pull_requests: [
      { repo_id: "api", kind: "pull_request", number: 409 },
      { repo_id: "api", kind: "pull_request", number: 412 },
    ],
  });

const draft = makeWorkPull("api", 412, { state: "draft" });

const rowOf = (host: HTMLElement) =>
  find(host, 'section[aria-label="Current tasks"] a[href="/tasks/run"]')
    .parentElement as HTMLElement;
const card = () =>
  document.querySelector<HTMLElement>('[role="dialog"][aria-label="Task details"]');
const enter = (element: Element) => element.dispatchEvent(new PointerEvent("pointerenter"));
const leave = (element: Element) => element.dispatchEvent(new PointerEvent("pointerleave"));

afterEach(() => vi.useRealTimers());

describe("a task's card on a desk", () => {
  it("shows a linked pull request's confirmed state and follows a merge while open", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    let linked = makeWorkPull("api", 409);
    const { host, socket } = await mountApp("/", {
      sessions: [task()],
      api: { sessionPullRequests: async () => [linked, draft] },
    });
    enter(rowOf(host));
    vi.advanceTimersByTime(CARD_OPEN_MS);
    flush();
    await settle();
    expect(card()?.textContent).toContain("#409Open");
    linked = { ...linked, state: "merged" };
    socket.emit(TOPIC_SESSIONS, { op: "work_changed", repo_id: "api" });
    await settle();
    await settle();
    expect(card()?.textContent).toContain("#409Merged");
    expect(card()?.textContent).toContain("#412Draft");
  });

  it("opens to the right of the row after a rest, with its repos and pull requests", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const { host } = await mountApp("/", {
      sessions: [task()],
      api: { sessionPullRequests: async () => [draft] },
    });
    enter(rowOf(host));
    expect(card()).toBeNull();
    vi.advanceTimersByTime(CARD_OPEN_MS);
    flush();
    await settle();
    const shown = card() as HTMLElement;
    expect(shown.textContent).toContain("Export invoices as PDF");
    expect(shown.textContent).toContain("Needs you: an agent asks your permission.");
    expect(shown.textContent).toContain("api");
    expect(shown.textContent).toContain("#412");
    expect(shown.textContent).toContain("Draft");
    expect(find(shown, '[aria-label="CI passed"]').textContent).toContain("CI");
    expect(shown.textContent).toContain("#409");
    expect(shown.textContent).toContain("linked");
    expect(shown.textContent).toContain("No pull request yet");
  });

  it("stays open, the same card, when the task is announced again while the pointer rests", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const { host, socket } = await mountApp("/", { sessions: [task()] });
    enter(rowOf(host));
    vi.advanceTimersByTime(CARD_OPEN_MS);
    flush();
    const shown = card();
    expect(shown).not.toBeNull();
    // What every event of a working agent brings: the same task, a moment later.
    socket.emit(TOPIC_SESSIONS, {
      op: "session_upserted",
      session: { ...task(), updated_at: 2000, head_seq: 12 },
    });
    flush();
    expect(card()).toBe(shown);
  });

  it("has Zed and VS Code on every line, and Open the pull request on each pull request", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const { host } = await mountApp("/", { sessions: [task()] });
    enter(rowOf(host));
    vi.advanceTimersByTime(CARD_OPEN_MS);
    flush();
    const shown = card() as HTMLElement;
    expect(shown.querySelectorAll('button[aria-label="Open in Zed"]')).toHaveLength(3);
    expect(shown.querySelectorAll('button[aria-label="Open in VS Code"]')).toHaveLength(3);
    const open = [...shown.querySelectorAll('a[aria-label="Open the pull request"]')];
    expect(open.map((link) => link.getAttribute("href"))).toEqual([
      "/github/pulls?preview=api%2F409",
      "/github/pulls?preview=api%2F412",
    ]);
  });

  it("says why an editor cannot open yet, as the Info panel does", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const { host } = await mountApp("/", { sessions: [task()] });
    enter(rowOf(host));
    vi.advanceTimersByTime(CARD_OPEN_MS);
    flush();
    const zed = find(card() as HTMLElement, 'button[aria-label="Open in Zed"]');
    expect(zed.getAttribute("aria-disabled")).toBe("true");
  });

  it("closes a little after the pointer leaves, and stays while it is on the card", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const { host } = await mountApp("/", { sessions: [task()] });
    enter(rowOf(host));
    vi.advanceTimersByTime(CARD_OPEN_MS);
    flush();
    leave(rowOf(host));
    enter(card() as HTMLElement);
    vi.advanceTimersByTime(CARD_CLOSE_MS * 2);
    flush();
    expect(card()).not.toBeNull();
    leave(card() as HTMLElement);
    vi.advanceTimersByTime(CARD_CLOSE_MS);
    flush();
    expect(card()).toBeNull();
  });

  it("is held open by the count buttons, and closes on a second press", async () => {
    const { host } = await mountApp("/", { sessions: [task()] });
    find(rowOf(host), 'button[aria-label="Repos"]').click();
    flush();
    expect(card()).not.toBeNull();
    leave(rowOf(host));
    expect(card()).not.toBeNull();
    find(rowOf(host), 'button[aria-label="Pull requests"]').click();
    flush();
    expect(card()).toBeNull();
  });
});

describe("a task's card on a phone", () => {
  it("opens under the row from the counts, with Open and no editor buttons", async () => {
    const { host } = await mountApp("/", { sessions: [task()], width: PHONE });
    const row = rowOf(host);
    expect(row.textContent).not.toContain("#412");
    find(row, 'button[aria-label="Pull requests"]').click();
    await settle();
    expect(card()).toBeNull();
    expect(row.textContent).toContain("Needs you: an agent asks your permission.");
    expect(row.textContent).toContain("#412");
    expect(row.querySelector('button[aria-label="Open in Zed"]')).toBeNull();
    const open = [...row.querySelectorAll("a")].filter((link) => link.textContent === "Open");
    expect(open.map((link) => link.getAttribute("href"))).toEqual([
      "/github/pulls?preview=api%2F409",
      "/github/pulls?preview=api%2F412",
    ]);
  });

  it("does not open from the pointer resting on the row", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const { host } = await mountApp("/", { sessions: [task()], width: PHONE });
    enter(rowOf(host));
    vi.advanceTimersByTime(CARD_OPEN_MS);
    flush();
    expect(rowOf(host).textContent).not.toContain("#412");
  });
});
