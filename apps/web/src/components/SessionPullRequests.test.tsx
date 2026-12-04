import { flush } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import type { LinkedSession } from "@calin/client/gen/LinkedSession";
import type { PullRequestBrief } from "@calin/client/gen/PullRequestBrief";
import type { Session } from "@calin/client/gen/Session";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { makeSession, notFound } from "../test/fakes";
import { click, find, findByText, mount, unmountAll, until } from "../test/render";
import { upsertSession } from "../state/sessionsList";
import { PREVIEW_DELAY_MS } from "./Popover";
import { SessionList } from "./SessionList";

afterEach(() => {
  unmountAll();
  vi.useRealTimers();
});

const brief = (repo: string, number: number, patch: Partial<PullRequestBrief> = {}) =>
  ({
    repo_id: repo,
    number,
    state: "open",
    checks: "none",
    review: "none",
    ...patch,
  }) satisfies PullRequestBrief;

const entry = (repo: string, number: number, patch: Partial<WorkPullRequest> = {}) =>
  ({
    repo_id: repo,
    number,
    title: `Pull request ${number} of ${repo}`,
    state: "open",
    author: null,
    updated_at: 1000,
    url: `https://github.com/acme/${repo}/pull/${number}`,
    branch: null,
    base: null,
    checks: "none",
    review: "none",
    sessions: [],
    repository: `acme/${repo}`,
    additions: 40,
    deletions: 7,
    ...patch,
  }) satisfies WorkPullRequest;

/** A root that opened two pull requests and a child that opened one more and a copy of one. */
const sessions: Session[] = [
  makeSession("root", 1000, {
    title: "Ship the vehicles",
    pull_requests: [brief("api", 1), brief("web", 1, { state: "merged" })],
  }),
  makeSession("child", 1100, {
    parent_session_id: "root",
    root_session_id: "root",
    pull_requests: [brief("api", 1), brief("api", 2, { checks: "failing" })],
  }),
];

const card = [
  entry("web", 1, { state: "merged", title: "Merged one" }),
  entry("api", 1, { title: "Open one", checks: "pending", review: "changes_requested" }),
  entry("api", 2, { title: "Failing one", checks: "failing", additions: 4059, deletions: 1106 }),
  entry("cli", 9, {
    state: "draft",
    title: "Draft one",
    repository: undefined,
    url: "https://example.invalid/cli/pull/9",
  }),
];

function setup(
  load = vi.fn<(id: string) => Promise<WorkPullRequest[]>>(() => Promise.resolve(card)),
) {
  const host = mount(() => (
    <SessionList
      sessions={sessions.reduce<Session[]>(upsertSession, [])}
      now={10_000}
      loadPullRequests={load}
    />
  ));
  const chip = find<HTMLButtonElement>(
    host,
    'button[aria-haspopup="dialog"]:has([data-part="pulls-chip"])',
  );
  const dialog = () =>
    find<HTMLDialogElement>(host, `dialog#${chip.getAttribute("aria-controls")}`);
  const titles = () =>
    [...dialog().querySelectorAll('[data-part="pull-entry"]')].map(
      (one) => one.querySelector("span")?.textContent,
    );
  return { host, chip, dialog, titles, load };
}

describe("the pull request chip of a session row", () => {
  it("counts the tree's pull requests once each, and is a button named by count and state", () => {
    const { chip } = setup();
    expect(chip.getAttribute("aria-label")).toBe("3 pull requests, checks failing");
    expect(find(chip, '[data-part="pulls-chip"]').textContent).toBe("3");
    expect(chip.getAttribute("aria-expanded")).toBe("false");
  });

  it("opens the card on a click, open ones first with failing checks first, then drafts and merged", async () => {
    const { chip, dialog, titles, load } = setup();
    await click(chip);
    await until(() => titles().length === 4);
    expect(load).toHaveBeenCalledWith("root");
    expect(dialog().open).toBe(true);
    expect(dialog().getAttribute("aria-label")).toBe("3 pull requests");
    expect(titles()).toEqual(["Failing one", "Open one", "Draft one", "Merged one"]);
    const failing = find(dialog(), '[data-part="pull-entry"]');
    const text = failing.textContent;
    expect(text).toContain("Open");
    expect(text).toContain("CI failing");
    expect(text).toContain("acme/api");
    expect(text).toContain("#2");
    expect(find(failing, '[data-part="lines"]').textContent).toContain("+4059 −1106");
    // One word besides the state: failing checks first, else the review, else the checks.
    const open = findByText(dialog(), "li", "Open one").textContent;
    expect(open).toContain("Changes asked");
    expect(open).not.toContain("CI pending");
    expect(findByText(dialog(), "li", "Merged one").textContent).not.toContain("CI");
  });

  it("leads each entry to its Work page, and to GitHub in a new tab when it has a real address", async () => {
    const { chip, dialog, titles } = setup();
    await click(chip);
    await until(() => titles().length === 4);
    const first = find(dialog(), '[data-part="pull-entry"]');
    const links = [...first.querySelectorAll("a")];
    expect(links[0]?.getAttribute("href")).toBe("/work/api/pull/2");
    expect(links[1]?.getAttribute("href")).toBe("https://github.com/acme/api/pull/2");
    expect(links[1]?.getAttribute("target")).toBe("_blank");
    expect(links[1]?.getAttribute("rel")).toBe("noopener noreferrer");
    expect(links[1]?.getAttribute("aria-label")).toBe("Open #2 on GitHub");
    // A made-up address (dry run) is no link out.
    const draft = findByText(dialog(), "li", "Draft one");
    expect(draft.querySelectorAll("a")).toHaveLength(1);
  });

  it("previews on a resting pointer, and Escape closes it", async () => {
    vi.useFakeTimers();
    const { chip, dialog, load } = setup();
    chip.dispatchEvent(new PointerEvent("pointerenter", { pointerType: "mouse" }));
    vi.advanceTimersByTime(PREVIEW_DELAY_MS);
    flush();
    expect(dialog().open).toBe(true);
    expect(load).toHaveBeenCalledTimes(1);
    document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    flush();
    expect(dialog().open).toBe(false);
  });

  it("previews when the keyboard reaches it", () => {
    const { chip, dialog } = setup();
    chip.focus();
    flush();
    expect(dialog().open).toBe(true);
    expect(document.activeElement).toBe(chip);
  });

  it("says when the pull requests could not be read, and tries again", async () => {
    const load = vi.fn<(id: string) => Promise<WorkPullRequest[]>>(() =>
      Promise.reject(notFound()),
    );
    const { chip, dialog } = setup(load);
    await click(chip);
    await until(() => dialog().querySelector('[role="alert"]') !== null);
    expect(find(dialog(), '[role="alert"]').textContent).toContain("session not found");
    load.mockImplementation(() => Promise.resolve(card));
    await click(findByText<HTMLButtonElement>(dialog(), "button", "Try again"));
    await until(() => dialog().querySelectorAll('[data-part="pull-entry"]').length === 4);
  });

  it("counts and lists what the tree is linked to, marked in the Links panel's words", async () => {
    const linkedBy = (origin: LinkedSession["origin"]): LinkedSession[] => [
      { session_id: "solo", title: "Solo", status: "review", origin },
    ];
    const load = vi.fn<(id: string) => Promise<WorkPullRequest[]>>(() =>
      Promise.resolve([
        entry("api", 1, { title: "Opened one", sessions: linkedBy("opened") }),
        entry("api", 5, { title: "Hand one", state: "closed", sessions: linkedBy("user") }),
        entry("web", 8, { title: "Unread one", unread: true, sessions: linkedBy("branch") }),
      ]),
    );
    const solo = makeSession("solo", 1000, {
      pull_requests: [brief("api", 1)],
      linked_pull_requests: [
        { repo_id: "api", kind: "pull_request", number: 5 },
        { repo_id: "web", kind: "pull_request", number: 8 },
        // Opened and linked: counted once.
        { repo_id: "api", kind: "pull_request", number: 1 },
      ],
    });
    const host = mount(() => (
      <SessionList sessions={[solo]} now={10_000} loadPullRequests={load} />
    ));
    const chip = find<HTMLButtonElement>(host, 'button:has([data-part="pulls-chip"])');
    expect(chip.getAttribute("aria-label")).toBe("3 pull requests, 1 open, 2 linked");
    await click(chip);
    const dialog = find<HTMLDialogElement>(host, `dialog#${chip.getAttribute("aria-controls")}`);
    await until(() => dialog.querySelectorAll('[data-part="pull-entry"]').length === 3);
    const marks = [...dialog.querySelectorAll('[data-part="pull-entry"]')].map((one) => [
      one.querySelector('[data-part="linked"]')?.textContent,
      one.querySelector("[data-state]")?.textContent ??
        one.querySelector('[data-part="unread"]')?.textContent,
    ]);
    expect(marks).toEqual([
      [undefined, "Open"],
      ["linked by hand", "Closed"],
      ["on its branch", "State not read yet"],
    ]);
  });

  it("is absent from a row whose tree opened none", () => {
    const host = mount(() => <SessionList sessions={[makeSession("bare")]} now={10_000} />);
    expect(host.querySelector('[data-part="pulls-chip"]')).toBeNull();
  });
});
