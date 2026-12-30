import type { Api } from "@calin/client/api/http";
import { TOPIC_SESSIONS } from "@calin/client/api/socket";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import type { WorkReview } from "@calin/client/gen/WorkReview";
import { deferred, makeRepo } from "@calin/client/testing/fixtures";
import { makeCiCheck, makeCiRun, makePullDetail, makeWorkPull } from "@calin/client/testing/work";
import { flush } from "solid-js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { UI_KEY } from "../../app/ui";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";
import { COPILOT_POLL_MS, RERUN_POLL_MS } from "./previewModel";
import { workStoreOf } from "./work";

beforeEach(() =>
  localStorage.setItem(UI_KEY, JSON.stringify({ lists: { pulls: { mine: false, picked: true } } })),
);

const PATH = "/github/pulls?preview=acme%2Fweb%2F77";
const text = (element: Element) => (element.textContent ?? "").replace(/\s+/g, " ").trim();
const button = (root: Element, label: string | RegExp) =>
  [...root.querySelectorAll("button")].find((one) =>
    typeof label === "string" ? one.textContent === label : label.test(one.textContent ?? ""),
  );
const preview = (host: HTMLElement) => find(host, 'aside[aria-label="Preview"]');
const HEAD = makePullDetail(makeWorkPull("web", 77)).head_sha ?? "";

/** A server that remembers what was done: a marked-ready draft is open, a merged one is merged. */
function server(patch: Partial<WorkPullRequest>, allowed?: string[]) {
  const state = { pull: makeWorkPull("web", 77, { title: "Add the Export button", ...patch }) };
  const markReady = vi.fn<Api["markReady"]>(() => {
    state.pull = { ...state.pull, state: "open" };
    return Promise.resolve();
  });
  const confirm = vi.fn<Api["confirm"]>(() => Promise.resolve({ token: "tok", expires_at: 0 }));
  const mergePullRequest = vi.fn<Api["mergePullRequest"]>(() => {
    state.pull = { ...state.pull, state: "merged" };
    return Promise.resolve();
  });
  const listWorkPullRequests = vi.fn<Api["listWorkPullRequests"]>(() =>
    Promise.resolve({ items: [state.pull], problems: [], updated_at: 1 }),
  );
  const api: Partial<Api> = {
    listWorkPullRequests,
    listWorkIssues: () => Promise.resolve({ items: [], problems: [], updated_at: 1 }),
    listRepos: () => Promise.resolve([makeRepo("web")]),
    getPullRequest: () =>
      Promise.resolve(
        makePullDetail(state.pull, {
          checks: [makeCiCheck("lint")],
          ...(allowed === undefined ? {} : { allowed_merge_methods: allowed as never }),
        }),
      ),
    markReady,
    confirm,
    mergePullRequest,
  };
  return { api, state, markReady, confirm, mergePullRequest, listWorkPullRequests };
}

const actions = (host: HTMLElement) => find(host, 'section[aria-label="Pull request actions"]');

describe("the preview's ready and merge", () => {
  it("shows Mark ready, not Merge, on a draft, and marks it ready", async () => {
    const one = server({ state: "draft", checks: "passing" });
    const { host } = await mountApp(PATH, { api: one.api });
    await until(() => host.querySelector('section[aria-label="Pull request actions"]') !== null);
    expect(button(actions(host), "Merge")).toBeUndefined();
    const reads = one.listWorkPullRequests.mock.calls.length;
    button(actions(host), "Mark ready")?.click();
    await until(() => button(actions(host), "Merge") !== undefined);
    expect(one.markReady).toHaveBeenCalledWith("web", 77);
    expect(button(actions(host), "Mark ready")).toBeUndefined();
    expect(text(preview(host))).toContain("Open");
    // The table behind the preview is read again, so its State column follows.
    expect(one.listWorkPullRequests.mock.calls.length).toBeGreaterThan(reads);
  });

  it("shows Merge, not Mark ready, on an open pull request, with its methods", async () => {
    const one = server({ state: "open", checks: "passing" });
    const { host } = await mountApp(PATH, { api: one.api });
    await until(() => button(actions(host), "Merge") !== undefined);
    expect(button(actions(host), "Mark ready")).toBeUndefined();
    expect(button(actions(host), "Merge commit")?.getAttribute("aria-pressed")).toBe("true");
    expect((button(actions(host), "Merge") as HTMLButtonElement).disabled).toBe(false);
  });

  it("merges only after the dialog names the pull request and the method, with a token", async () => {
    const one = server({ state: "open", checks: "passing" });
    const { host } = await mountApp(PATH, { api: one.api });
    await until(() => button(actions(host), "Merge") !== undefined);
    button(actions(host), "Squash")?.click();
    flush();
    button(actions(host), "Merge")?.click();
    await until(() => document.querySelector('[role="dialog"]') !== null);
    const dialog = find(document.body, '[role="dialog"]');
    expect(text(dialog)).toContain("Merge 1 pull request: Squash");
    expect(text(dialog)).toContain("web Add the Export button #77");
    expect(text(dialog)).toContain(`Head ${HEAD.slice(0, 12)}`);
    expect(text(dialog)).toContain("Every branch is kept");
    expect(one.confirm).not.toHaveBeenCalled();
    expect(one.mergePullRequest).not.toHaveBeenCalled();
    button(dialog, "Merge the pull request")?.click();
    await until(() => text(dialog).includes("✓ Merged"));
    expect(one.confirm).toHaveBeenCalledWith({
      action: "merge",
      repo_id: "web",
      number: 77,
      method: "squash",
      head_sha: HEAD,
    });
    expect(one.mergePullRequest).toHaveBeenCalledWith(
      "web",
      77,
      { method: "squash", confirm: 77, head_sha: HEAD },
      "tok",
    );
    // The preview behind the dialog follows, and offers no merge any more.
    await until(() => text(preview(host)).includes("Merged"));
    expect(button(actions(host), "Merge")).toBeUndefined();
  });

  it("calls nothing when the dialog is cancelled", async () => {
    const one = server({ state: "open", checks: "passing" });
    const { host } = await mountApp(PATH, { api: one.api });
    await until(() => button(actions(host), "Merge") !== undefined);
    button(actions(host), "Merge")?.click();
    await until(() => document.querySelector('[role="dialog"]') !== null);
    button(find(document.body, '[role="dialog"]'), "Cancel")?.click();
    await until(() => document.querySelector('[role="dialog"]') === null);
    expect(one.confirm).not.toHaveBeenCalled();
    expect(one.mergePullRequest).not.toHaveBeenCalled();
    expect(one.markReady).not.toHaveBeenCalled();
  });

  it("offers only the methods the repo allows", async () => {
    const one = server({ state: "open", checks: "passing" }, ["squash"]);
    const { host } = await mountApp(PATH, { api: one.api });
    await until(() => button(actions(host), "Squash") !== undefined);
    expect(button(actions(host), "Merge commit")).toBeUndefined();
    expect(button(actions(host), "Squash")?.getAttribute("aria-pressed")).toBe("true");
  });

  it("disables Merge with the reason while the CI fails, and opens no dialog", async () => {
    const one = server({ state: "open", checks: "failing" });
    const { host } = await mountApp(PATH, { api: one.api });
    await until(() => button(actions(host), "Merge") !== undefined);
    const merge = button(actions(host), "Merge") as HTMLButtonElement;
    expect(merge.disabled).toBe(true);
    expect(text(preview(host))).toContain("CI is failing on web #77.");
    merge.click();
    flush();
    expect(document.querySelector('[role="dialog"]')).toBeNull();
  });

  it("disables Merge while the CI runs, and when changes were requested", async () => {
    const running = server({ state: "open", checks: "pending" });
    const first = await mountApp(PATH, { api: running.api });
    await until(() => button(actions(first.host), "Merge") !== undefined);
    expect((button(actions(first.host), "Merge") as HTMLButtonElement).disabled).toBe(true);
    expect(text(preview(first.host))).toContain("CI is still running on web #77.");
    const changes = server({ state: "open", checks: "passing", review: "changes_requested" });
    const second = await mountApp(PATH, { api: changes.api });
    await until(() => button(actions(second.host), "Merge") !== undefined);
    expect((button(actions(second.host), "Merge") as HTMLButtonElement).disabled).toBe(true);
    expect(text(preview(second.host))).toContain("A reviewer asked for changes on web #77.");
  });

  it("disables Mark ready with the reason while the CI of the draft fails", async () => {
    const one = server({ state: "draft", checks: "failing" });
    const { host } = await mountApp(PATH, { api: one.api });
    await until(() => button(actions(host), "Mark ready") !== undefined);
    expect((button(actions(host), "Mark ready") as HTMLButtonElement).disabled).toBe(true);
    expect(text(preview(host))).toContain("A draft is marked ready once its CI passes.");
  });

  it("shows neither Merge nor Mark ready on a merged or a closed pull request", async () => {
    for (const state of ["merged", "closed"] as const) {
      const one = server({ state });
      const { host } = await mountApp(PATH, { api: one.api });
      await until(() => text(host).includes("Add the Export button"));
      await until(() => text(preview(host)).includes("lint"));
      expect(button(preview(host), "Merge")).toBeUndefined();
      expect(button(preview(host), "Mark ready")).toBeUndefined();
    }
  });

  it("shows what the server said when marking ready is refused", async () => {
    const one = server({ state: "draft", checks: "passing" });
    one.markReady.mockRejectedValueOnce(new Error("this browser is not paired"));
    const { host } = await mountApp(PATH, { api: one.api });
    await until(() => button(actions(host), "Mark ready") !== undefined);
    button(actions(host), "Mark ready")?.click();
    await until(() => text(preview(host)).includes("web #77: this browser is not paired"));
    expect(button(actions(host), "Mark ready")).toBeDefined();
  });

  it("shows what the server said when the merge is refused, in the dialog", async () => {
    const one = server({ state: "open", checks: "passing" });
    one.mergePullRequest.mockRejectedValueOnce(new Error("the head moved"));
    const { host } = await mountApp(PATH, { api: one.api });
    await until(() => button(actions(host), "Merge") !== undefined);
    button(actions(host), "Merge")?.click();
    await until(() => document.querySelector('[role="dialog"]') !== null);
    const dialog = find(document.body, '[role="dialog"]');
    button(dialog, "Merge the pull request")?.click();
    await until(() => text(dialog).includes("web #77: the head moved"));
    expect(text(dialog)).toContain("Failed: the head moved");
  });

  it("fits a phone: the actions lead the body, out of the sticky header, in 44 px targets", async () => {
    const one = server({ state: "open", checks: "passing" });
    const { host } = await mountApp(PATH, { api: one.api, width: PHONE });
    await until(() => button(actions(host), "Merge") !== undefined);
    expect(actions(host).className).toContain("w-full");
    expect(button(actions(host), "Merge")?.className).toContain("min-h-11");
    expect(actions(host).closest(".sticky")).toBeNull();
  });

  it("draws Merge in GitHub's green and the other buttons in its grey", async () => {
    const one = server({ state: "open", checks: "passing" });
    const { host } = await mountApp(PATH, { api: one.api });
    await until(() => button(actions(host), "Merge") !== undefined);
    expect(button(actions(host), "Merge")?.className).toContain("bg-gh-button-primary");
    expect(button(actions(host), "Squash")?.className).toContain("bg-gh-button");
    expect(button(actions(host), "Squash")?.className).not.toContain("bg-gh-button-primary");
  });
});

const COPILOT = "copilot-pull-request-reviewer";
const copilotReview = (id: string): WorkReview => ({
  author: COPILOT,
  state: "commented",
  body: "",
  submitted_at: 1,
  id,
});

/** A server whose answer the test sets: GitHub may list the request late, or never. */
function copilotServer(patch: Partial<WorkPullRequest>, start: Partial<PullRequestDetail> = {}) {
  const github = {
    pull: makeWorkPull("web", 77, { title: "Add the Export button", ...patch }),
    detail: start,
  };
  const requestReview = vi.fn<Api["requestReview"]>(() => Promise.resolve());
  const getPullRequest = vi.fn<Api["getPullRequest"]>(() =>
    Promise.resolve(
      makePullDetail(github.pull, { checks: [makeCiCheck("lint")], ...github.detail }),
    ),
  );
  const api: Partial<Api> = {
    listWorkPullRequests: () =>
      Promise.resolve({ items: [github.pull], problems: [], updated_at: 1 }),
    listWorkIssues: () => Promise.resolve({ items: [], problems: [], updated_at: 1 }),
    listRepos: () => Promise.resolve([makeRepo("web")]),
    getPullRequest,
    requestReview,
  };
  return { api, github, requestReview, getPullRequest };
}

describe("the preview's Copilot review", () => {
  const ASK = "Copilot review";
  const REVIEWING = "Copilot reviewing…";
  const copilot = (host: HTMLElement) =>
    button(actions(host), /^Copilot/) as HTMLButtonElement | undefined;
  const says = (host: HTMLElement, label: string) =>
    until(
      () =>
        host.querySelector('section[aria-label="Pull request actions"]') !== null &&
        copilot(host)?.textContent === label,
    );
  type Server = ReturnType<typeof copilotServer>;
  const open = async (one: Server, label = ASK) => {
    const app = await mountApp(PATH, { api: one.api });
    await says(app.host, label);
    const readAgain = async () => {
      const reads = one.getPullRequest.mock.calls.length;
      app.socket.emit(TOPIC_SESSIONS, { op: "work_changed", repo_id: "web" });
      await until(() => one.getPullRequest.mock.calls.length > reads);
    };
    return { ...app, readAgain };
  };
  const ask = async (host: HTMLElement) => {
    copilot(host)?.click();
    await says(host, REVIEWING);
  };

  it("says Copilot is reviewing once GitHub took the request, though no read lists it yet", async () => {
    const one = copilotServer({ state: "open", checks: "passing" });
    const { host, readAgain } = await open(one);
    expect(copilot(host)?.disabled).toBe(false);
    await ask(host);
    expect(one.requestReview).toHaveBeenCalledExactlyOnceWith("web", 77, "@copilot");
    expect(copilot(host)?.disabled).toBe(true);
    expect(find(actions(host), "svg").getAttribute("class")).toContain("animate-spin");
    await readAgain();
    expect(copilot(host)?.textContent).toBe(REVIEWING);
  });

  it("follows GitHub's list once it names Copilot, and offers a review again when it no longer does", async () => {
    const one = copilotServer({ state: "open", checks: "passing" });
    const { host, readAgain } = await open(one);
    await ask(host);
    one.github.detail = { review_requests: [COPILOT] };
    await readAgain();
    expect(copilot(host)?.textContent).toBe(REVIEWING);
    one.github.detail = { reviews: [copilotReview("PRR_1")] };
    await readAgain();
    await says(host, ASK);
    expect(copilot(host)?.disabled).toBe(false);
    expect(actions(host).querySelector("svg")).toBeNull();
  });

  it("ends on a new Copilot review when no read ever listed the request", async () => {
    const one = copilotServer({ state: "open", checks: "passing" });
    const { host, readAgain } = await open(one);
    await ask(host);
    one.github.detail = { reviews: [copilotReview("PRR_1")] };
    await readAgain();
    await says(host, ASK);
  });

  it("waits for the new review when Copilot is asked again", async () => {
    const one = copilotServer({ state: "open" }, { reviews: [copilotReview("PRR_1")] });
    const { host, readAgain } = await open(one);
    await ask(host);
    await readAgain();
    expect(copilot(host)?.textContent).toBe(REVIEWING);
    one.github.detail = { reviews: [copilotReview("PRR_1"), copilotReview("PRR_2")] };
    await readAgain();
    await says(host, ASK);
  });

  it("goes on when a read could not say which bots are asked", async () => {
    const one = copilotServer({ state: "open" }, { review_requests: [COPILOT] });
    const { host, readAgain } = await open(one, REVIEWING);
    one.github.detail = { review_threads_problem: "The line comments could not be read." };
    await readAgain();
    expect(copilot(host)?.textContent).toBe(REVIEWING);
    one.github.detail = {};
    await readAgain();
    await says(host, ASK);
  });

  it("keeps the wait through a failed read of the bots, until a review newer than the last listing", async () => {
    const one = copilotServer({ state: "open" }, { review_requests: [COPILOT] });
    const { host, readAgain } = await open(one, REVIEWING);
    const problem = { review_threads_problem: "The line comments could not be read." };
    one.github.detail = { review_requests: [COPILOT], reviews: [copilotReview("PRR_1")] };
    await readAgain();
    one.github.detail = { ...problem, reviews: [copilotReview("PRR_1")] };
    await readAgain();
    expect(copilot(host)?.textContent).toBe(REVIEWING);
    one.github.detail = {
      ...problem,
      reviews: [copilotReview("PRR_1"), copilotReview("PRR_2")],
    };
    await readAgain();
    await says(host, ASK);
  });

  it("ignores a read of the panel that began before the dialog's newer one", async () => {
    const one = copilotServer({ state: "open" });
    const { host, readAgain } = await open(one);
    const stale = deferred<PullRequestDetail>();
    one.getPullRequest.mockReturnValueOnce(stale.promise);
    await readAgain();
    find<HTMLElement>(preview(host), 'a[aria-label="Open at full size"]').click();
    const dialog = () => find(document.body, '[role="dialog"]');
    await until(() => button(dialog(), ASK) !== undefined);
    one.requestReview.mockImplementationOnce(() => {
      one.github.detail = { review_requests: [COPILOT] };
      return Promise.resolve();
    });
    button(dialog(), ASK)?.click();
    await until(
      () => button(dialog(), REVIEWING) !== undefined && text(dialog()).includes("Asked: Copilot"),
    );
    stale.resolve(makePullDetail(one.github.pull));
    await settle();
    await settle();
    expect(button(dialog(), REVIEWING)).toBeDefined();
  });

  it("does not take a review finished before the click for the new one, asked from a kept detail", async () => {
    const one = copilotServer({ state: "open" });
    const { host, readAgain } = await open(one);
    find<HTMLElement>(preview(host), 'a[aria-label="Close"]').click();
    await until(() => host.querySelector('aside[aria-label="Preview"]') === null);
    one.github.detail = { reviews: [copilotReview("PRR_1")] };
    one.getPullRequest.mockReturnValueOnce(new Promise(() => undefined));
    find<HTMLElement>(host, 'a[href*="preview=acme%2Fweb%2F77"]').click();
    await says(host, ASK);
    copilot(host)?.click();
    await until(() => one.requestReview.mock.calls.length === 1);
    await readAgain();
    await says(host, REVIEWING);
    one.github.detail = { reviews: [copilotReview("PRR_1"), copilotReview("PRR_2")] };
    await readAgain();
    await says(host, ASK);
  });

  describe("while GitHub has not answered the click", () => {
    const pending = async () => {
      const one = copilotServer({ state: "open" });
      const app = await open(one);
      const answer = deferred<void>();
      one.requestReview.mockReturnValueOnce(answer.promise);
      copilot(app.host)?.click();
      await until(() => one.requestReview.mock.calls.length === 1);
      return { ...app, one, answer };
    };

    it("counts a review that becomes visible as an older one", async () => {
      const { host, one, answer, readAgain } = await pending();
      one.github.detail = { reviews: [copilotReview("PRR_1")] };
      await readAgain();
      answer.resolve();
      await until(() => copilot(host)?.disabled === false || copilot(host)?.textContent !== ASK);
      await readAgain();
      expect(copilot(host)?.textContent).toBe(REVIEWING);
    });

    it("starts no wait when the pull request is merged meanwhile", async () => {
      const { host, one, answer, readAgain } = await pending();
      one.github.pull = { ...one.github.pull, state: "merged" };
      await readAgain();
      await until(() => text(preview(host)).includes("is merged"));
      one.getPullRequest.mockReturnValue(new Promise(() => undefined));
      answer.resolve();
      await settle();
      await settle();
      expect(copilot(host)?.textContent).toBe(ASK);
    });
  });

  it("does not ask when the pull request cannot be read again, and says why", async () => {
    const one = copilotServer({ state: "open" });
    const { host } = await open(one);
    one.getPullRequest.mockRejectedValueOnce(new Error("GitHub is away"));
    copilot(host)?.click();
    await until(() => text(preview(host)).includes("web #77: GitHub is away"));
    expect(one.requestReview).not.toHaveBeenCalled();
    await says(host, ASK);
  });

  it("does not ask when the pull request was merged since it was shown, and says why", async () => {
    const one = copilotServer({ state: "open" });
    const { host } = await open(one);
    one.github.pull = { ...one.github.pull, state: "merged" };
    copilot(host)?.click();
    await until(() => host.querySelector('aside [role="alert"]') !== null);
    expect(text(find(host, 'aside [role="alert"]'))).toBe(
      "web #77 is merged: Copilot reviews open pull requests only.",
    );
    expect(one.requestReview).not.toHaveBeenCalled();
  });

  it("does not ask when a newer read showed it merged before the click's own read landed", async () => {
    const one = copilotServer({ state: "open" });
    const { host, readAgain } = await open(one);
    const late = deferred<PullRequestDetail>();
    const stillOpen = makePullDetail(one.github.pull);
    const reads = one.getPullRequest.mock.calls.length;
    one.getPullRequest.mockReturnValueOnce(late.promise);
    copilot(host)?.click();
    await until(() => one.getPullRequest.mock.calls.length > reads);
    one.github.pull = { ...one.github.pull, state: "merged" };
    await readAgain();
    await until(() => text(preview(host)).includes("is merged"));
    late.resolve(stillOpen);
    await until(() => host.querySelector('aside [role="alert"]') !== null);
    expect(text(find(host, 'aside [role="alert"]'))).toContain("web #77 is merged");
    expect(one.requestReview).not.toHaveBeenCalled();
  });

  it("still says so when the preview is closed and opened again", async () => {
    const one = copilotServer({ state: "open", checks: "passing" });
    const { host } = await open(one);
    await ask(host);
    find<HTMLElement>(preview(host), 'a[aria-label="Close"]').click();
    await until(() => host.querySelector('aside[aria-label="Preview"]') === null);
    find<HTMLElement>(host, 'a[href*="preview=acme%2Fweb%2F77"]').click();
    await says(host, REVIEWING);
  });

  it("is on a draft too, not blocked by its CI, beside Mark ready", async () => {
    const { host } = await open(copilotServer({ state: "draft", checks: "failing" }));
    expect((button(actions(host), "Mark ready") as HTMLButtonElement).disabled).toBe(true);
    expect(copilot(host)?.disabled).toBe(false);
    await ask(host);
  });

  it.each(["merged", "closed"] as const)(
    "is blocked with its reason on a %s pull request, even with a request left open",
    async (state) => {
      const one = copilotServer({ state }, { review_requests: [COPILOT] });
      const { host } = await open(one);
      expect(copilot(host)?.disabled).toBe(true);
      expect(text(preview(host))).toContain(
        `is ${state}: Copilot reviews open pull requests only.`,
      );
      expect(button(actions(host), "Merge")).toBeUndefined();
    },
  );

  it("shows what the server said when asking is refused, and does not say it is reviewing", async () => {
    const one = copilotServer({ state: "open", checks: "passing" });
    one.requestReview.mockRejectedValueOnce(new Error("this browser is not paired"));
    const { host } = await open(one);
    copilot(host)?.click();
    await until(() => text(preview(host)).includes("web #77: this browser is not paired"));
    await says(host, ASK);
    expect(copilot(host)?.disabled).toBe(false);
  });

  describe("read again while it runs", () => {
    beforeEach(() => void vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] }));
    afterEach(() => void vi.useRealTimers());
    const pass = async (ms: number) => {
      vi.advanceTimersByTime(ms);
      await settle();
    };

    it("reads every 30 s until the review arrives", async () => {
      const one = copilotServer({ state: "open" }, { review_requests: [COPILOT] });
      const { host } = await open(one, REVIEWING);
      const reads = one.getPullRequest.mock.calls.length;
      await pass(COPILOT_POLL_MS - 1_000);
      expect(one.getPullRequest).toHaveBeenCalledTimes(reads);
      await pass(1_000);
      expect(one.getPullRequest).toHaveBeenCalledTimes(reads + 1);
      one.github.detail = { reviews: [copilotReview("PRR_1")] };
      await pass(COPILOT_POLL_MS);
      await says(host, ASK);
      await pass(3 * COPILOT_POLL_MS);
      expect(one.getPullRequest).toHaveBeenCalledTimes(reads + 2);
    });

    it("keeps its pace when a read lands late and when another pull request is awaited", async () => {
      const one = copilotServer({ state: "open" }, { review_requests: [COPILOT] });
      const { api } = await open(one, REVIEWING);
      const reads = () => one.getPullRequest.mock.calls.filter((call) => call[1] === 77).length;
      const before = reads();
      const late = deferred<PullRequestDetail>();
      one.getPullRequest.mockReturnValueOnce(late.promise);
      await pass(COPILOT_POLL_MS);
      expect(reads()).toBe(before + 1);
      await pass(8_000);
      late.resolve(
        makePullDetail(one.github.pull, { review_requests: [COPILOT], body: "Landed late." }),
      );
      await settle();
      await pass(COPILOT_POLL_MS - 8_000);
      expect(reads()).toBe(before + 2);
      await pass(10_000);
      one.getPullRequest.mockResolvedValueOnce(
        makePullDetail(makeWorkPull("api", 9), { review_requests: [COPILOT] }),
      );
      await workStoreOf(api).readPull("api", 9);
      await settle();
      await pass(COPILOT_POLL_MS - 10_000);
      expect(reads()).toBe(before + 3);
    });

    it("starts its 30 s again for another pull request that Copilot reviews too", async () => {
      const one = copilotServer({ state: "open" }, { review_requests: [COPILOT] });
      const other = makeWorkPull("web", 78);
      one.api.listWorkPullRequests = () =>
        Promise.resolve({ items: [one.github.pull, other], problems: [], updated_at: 1 });
      one.getPullRequest.mockImplementation((_, number) =>
        Promise.resolve(makePullDetail(number === 77 ? one.github.pull : other, one.github.detail)),
      );
      const { host, api } = await open(one, REVIEWING);
      await workStoreOf(api).readPull("web", 78);
      await pass(10_000);
      find<HTMLElement>(host, 'a[href*="preview=acme%2Fweb%2F78"]').click();
      await until(() => text(preview(host)).includes(other.title));
      const reads = one.getPullRequest.mock.calls.length;
      await pass(COPILOT_POLL_MS - 10_000);
      expect(one.getPullRequest).toHaveBeenCalledTimes(reads);
      await pass(10_000);
      expect(one.getPullRequest).toHaveBeenCalledTimes(reads + 1);
      expect(one.getPullRequest.mock.lastCall?.[1]).toBe(78);
    });

    it("stops when the preview closes", async () => {
      const one = copilotServer({ state: "open" }, { review_requests: [COPILOT] });
      const { host } = await open(one, REVIEWING);
      find<HTMLElement>(preview(host), 'a[aria-label="Close"]').click();
      await until(() => host.querySelector('aside[aria-label="Preview"]') === null);
      const reads = one.getPullRequest.mock.calls.length;
      await pass(3 * COPILOT_POLL_MS);
      expect(one.getPullRequest).toHaveBeenCalledTimes(reads);
    });

    it("does not read a merged pull request again for a request left open", async () => {
      const one = copilotServer({ state: "merged" }, { review_requests: [COPILOT] });
      await open(one);
      const reads = one.getPullRequest.mock.calls.length;
      await pass(3 * COPILOT_POLL_MS);
      expect(one.getPullRequest).toHaveBeenCalledTimes(reads);
    });

    it("adds no read to those of an awaited re-run", async () => {
      const one = copilotServer(
        { state: "open", branch: "fix/77" },
        { review_requests: [COPILOT], checks: [makeCiCheck("e2e", "failure")] },
      );
      one.api.listWorkRuns = () =>
        Promise.resolve({
          items: [makeCiRun("web", 55, { branch: "fix/77" })],
          problems: [],
          updated_at: 1,
        });
      one.api.rerunFailed = () => Promise.resolve();
      const { host } = await open(one, REVIEWING);
      button(preview(host), "Re-run CI")?.click();
      await until(() => button(preview(host), "Re-run asked") !== undefined);
      const reads = one.getPullRequest.mock.calls.length;
      for (let at = 0; at < COPILOT_POLL_MS; at += RERUN_POLL_MS) await pass(RERUN_POLL_MS);
      expect(one.getPullRequest).toHaveBeenCalledTimes(reads + COPILOT_POLL_MS / RERUN_POLL_MS);
    });
  });
});
