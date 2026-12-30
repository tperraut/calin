import type { Api } from "@calin/client/api/http";
import { TOPIC_SESSIONS } from "@calin/client/api/socket";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import type { WorkReview } from "@calin/client/gen/WorkReview";
import { makeRepo } from "@calin/client/testing/fixtures";
import { makeCiCheck, makeCiRun, makePullDetail, makeWorkPull } from "@calin/client/testing/work";
import { flush } from "solid-js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { UI_KEY } from "../../app/ui";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";
import { COPILOT_POLL_MS, RERUN_POLL_MS } from "./previewModel";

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
