import type { Api } from "@calin/client/api/http";
import { sessionTopic, TOPIC_SESSIONS } from "@calin/client/api/socket";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import {
  makeDetail,
  makeEvent,
  makePullRequest,
  makeSession,
  makeSessionRepo,
} from "@calin/client/testing/fixtures";
import { makeCiCheck, makePullDetail, makeWorkPull } from "@calin/client/testing/work";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";
import { chooseSortBy, clickHeader, expectSortCycle } from "../../test/sorting";

const session = makeSession("s1", 1000, { title: "Export invoices as PDF", status: "review" });
const repos = [
  makeSessionRepo("r-infra", { repo_id: "infra", name: "infra", session_id: "s1" }),
  makeSessionRepo("r-api", { repo_id: "api", name: "api", session_id: "s1" }),
];

/** A task whose pull requests the test changes as the server would. */
function task(
  initial: WorkPullRequest[],
  extra: Partial<Api> = {},
  asked: Record<string, string[]> = {},
) {
  const state = { pulls: initial };
  const calls: string[] = [];
  const api: Partial<Api> = {
    sessionPullRequests: () => Promise.resolve(state.pulls),
    getPullRequest: (repo, number) => {
      const pull = state.pulls.find((one) => one.repo_id === repo && one.number === number);
      if (pull === undefined) return Promise.reject(new Error("unknown"));
      return Promise.resolve(
        makePullDetail(pull, {
          review_requests: asked[`${repo}#${number}`] ?? [],
          head_sha: `${repo}${number}`.padEnd(40, "0"),
          checks: [
            makeCiCheck("lint"),
            makeCiCheck("e2e", pull.checks === "failing" ? "failure" : "success"),
          ],
        }),
      );
    },
    getSession: () => Promise.resolve(makeDetail(session, repos)),
    markReady: (repo, number) => {
      calls.push(`ready ${repo}#${number}`);
      state.pulls = state.pulls.map((one) =>
        one.repo_id === repo && one.number === number ? { ...one, state: "open" } : one,
      );
      return Promise.resolve();
    },
    ...extra,
  };
  return { state, calls, api };
}

const pull = (repo: string, number: number, patch: Partial<WorkPullRequest> = {}) =>
  makeWorkPull(repo, number, { title: `${repo} change`, checks: "passing", ...patch });

const text = (element: Element) => (element.textContent ?? "").replace(/\s+/g, " ").trim();
const button = (host: ParentNode, label: string | RegExp) =>
  [...host.querySelectorAll<HTMLButtonElement>("button")].find((one) =>
    typeof label === "string" ? one.textContent === label : label.test(one.textContent ?? ""),
  );
const open = (path = "/tasks/s1/ship") => ({ sessions: [session], path });

describe("the Ship tool", () => {
  it("shows the steps, the pull requests in order, and one next action", async () => {
    const { api } = task([
      pull("infra", 34, { state: "draft" }),
      pull("api", 412, { state: "draft", checks: "failing" }),
    ]);
    const { host } = await mountApp(open().path, { sessions: [session], api });
    await until(() => host.querySelectorAll('[role="row"]').length === 3);
    const steps = find(host, '[aria-label="Steps"]');
    expect(text(steps)).toBe("ReadySecond reviewMergeDeploy");
    expect(find(steps, '[aria-current="step"]').textContent).toBe("Ready");
    const rows = [...host.querySelectorAll('[role="row"]')].slice(1);
    expect(text(rows[0])).toContain("1infrainfra change #34Draft");
    expect(text(rows[1])).toContain("2apiapi change #412Send the failing CI to an agentDraft");
    expect(text(rows[1])).toContain("❌e2e");
    // A failing CI on a draft: no button, and the reason instead.
    expect(button(host, /Mark .* ready/)).toBeUndefined();
    expect(text(find(host, 'section[aria-label="Next"]'))).toContain("CI is failing on api #412");
    // The server cannot say where a pull request is deployed: the cell is an honest dash.
    expect(text(rows[0])).toContain("Deployments are not available yet");
  });

  it.each([
    ["desk", undefined],
    ["phone", PHONE],
  ])("sends a pull request's failing CI to an agent, from its row (%s)", async (_, width) => {
    const sendFailingCi = vi.fn(() =>
      Promise.resolve({ session_id: "s1", started: false, run_id: 7 }),
    );
    const { api } = task(
      [pull("infra", 34, { state: "draft" }), pull("api", 412, { checks: "failing" })],
      { sendFailingCi },
    );
    const { host } = await mountApp(open().path, { sessions: [session], api, width });
    await until(() => button(host, "Send the failing CI to an agent") !== undefined);
    // Only the pull request whose CI fails offers it.
    expect(
      [...host.querySelectorAll("button")].filter(
        (one) => one.textContent === "Send the failing CI to an agent",
      ),
    ).toHaveLength(1);
    button(host, "Send the failing CI to an agent")!.click();
    await until(() => host.querySelector('main [role="status"]') !== null);
    expect(sendFailingCi).toHaveBeenCalledWith("api", 412, {});
    expect(text(find(host, 'main [role="status"]'))).toBe("Sent to “Export invoices as PDF”");
  });

  it("marks the drafts ready, in order, only on the click", async () => {
    const { api, calls } = task([
      pull("infra", 34, { state: "draft" }),
      pull("api", 412, { state: "draft" }),
    ]);
    const { host } = await mountApp(open().path, { sessions: [session], api });
    await until(() => button(host, "Mark 2 pull requests ready") !== undefined);
    expect(calls).toEqual([]);
    button(host, "Mark 2 pull requests ready")?.click();
    await until(() => calls.length === 2);
    expect(calls).toEqual(["ready infra#34", "ready api#412"]);
    // Both are open now: the next step is the second review.
    await until(() =>
      text(find(host, 'section[aria-label="Next"]')).includes("Next: second review"),
    );
    expect(find(host, '[aria-label="Steps"] [aria-current="step"]').textContent).toBe(
      "Second review",
    );
  });

  it("asks a second review from a person named on the pull requests, or typed", async () => {
    const requestReview = vi.fn<Api["requestReview"]>().mockResolvedValue();
    const { api } = task(
      [pull("infra", 34), pull("api", 412)],
      { requestReview },
      { "api#412": ["octocat"] },
    );
    const { host } = await mountApp(open().path, { sessions: [session], api });
    await until(() => button(host, "octocat") !== undefined);
    expect(button(host, "octocat")?.getAttribute("aria-pressed")).toBe("true");
    // Only the pull request nobody was asked about gets the request.
    button(host, "Ask octocat to review")?.click();
    await until(() => requestReview.mock.calls.length === 1);
    expect(requestReview).toHaveBeenCalledWith("infra", 34, "octocat");
    // Typing someone else replaces the choice; an invalid name offers no button.
    const input = find<HTMLInputElement>(host, 'input[aria-label="Another reviewer"]');
    input.value = "not valid!";
    input.dispatchEvent(new Event("input", { bubbles: true }));
    flush();
    expect(button(host, /^Ask not valid! to review$/)?.disabled).toBe(true);
    input.value = "acme/core";
    input.dispatchEvent(new Event("input", { bubbles: true }));
    flush();
    expect(button(host, "Ask acme/core to review")?.disabled).toBe(false);
  });

  it("waits, naming who, while a requested review is pending; the review can be skipped", async () => {
    const { api } = task([pull("api", 412)], {}, { "api#412": ["octocat"] });
    const { host } = await mountApp(open().path, { sessions: [session], api });
    await until(() => text(host).includes("Second review: waiting"));
    expect(text(find(host, 'section[aria-label="Next"]'))).toContain(
      "octocat has not approved api #412",
    );
    expect(button(host, /^Ask /)).toBeUndefined();
    button(host, "Skip the second review")?.click();
    await until(() => text(find(host, 'section[aria-label="Next"]')).includes("Ready to merge"));
    // Moving inside the same task (another tab of the right panel) keeps that choice: the tool
    // starts again only for another task.
    find(host, '[role="tablist"][aria-label="Task details"] a[href*="panel=agents"]').click();
    await until(() => new URLSearchParams(location.search).get("panel") === "agents");
    await settle();
    expect(text(find(host, 'section[aria-label="Next"]'))).toContain("Ready to merge");
  });

  it("merges in order only after a click on a dialog that names each pull request and its head", async () => {
    const merged: string[] = [];
    const confirm = vi.fn<Api["confirm"]>((action) =>
      Promise.resolve({ token: `t-${JSON.stringify(action).length}`, expires_at: 0 }),
    );
    // The server reads them as merged from then on, as GitHub does.
    const server = task([
      pull("infra", 34, { review: "approved" }),
      pull("api", 412, { review: "approved" }),
    ]);
    const mergePullRequest = vi.fn<Api["mergePullRequest"]>((repo, number) => {
      merged.push(`${repo}#${number}`);
      server.state.pulls = server.state.pulls.map((one) =>
        one.repo_id === repo && one.number === number ? { ...one, state: "merged" } : one,
      );
      return Promise.resolve();
    });
    const api = { ...server.api, confirm, mergePullRequest };
    const { host } = await mountApp(open().path, { sessions: [session], api });
    await until(() => button(host, "Merge the 2 pull requests in order") !== undefined);
    // Merge commit is preselected.
    expect(button(host, "Merge commit")?.getAttribute("aria-pressed")).toBe("true");
    button(host, "Squash")?.click();
    flush();
    expect(button(host, "Squash")?.getAttribute("aria-pressed")).toBe("true");
    button(host, "Merge the 2 pull requests in order")?.click();
    await until(() => document.querySelector('[role="dialog"]') !== null);
    const dialog = find(document.body, '[role="dialog"]');
    expect(text(dialog)).toContain("Merge 2 pull requests: Squash");
    expect(text(dialog)).toContain("1 · infra infra change #34");
    expect(text(dialog)).toContain("Head infra340000");
    expect(text(dialog)).toContain("Every branch is kept");
    // Opening the dialog merged nothing.
    expect(confirm).not.toHaveBeenCalled();
    expect(mergePullRequest).not.toHaveBeenCalled();
    button(dialog, "Merge 2 pull requests")?.click();
    await until(() => merged.length === 2);
    expect(merged).toEqual(["infra#34", "api#412"]);
    expect(confirm).toHaveBeenNthCalledWith(1, {
      action: "merge",
      repo_id: "infra",
      number: 34,
      method: "squash",
      head_sha: "infra340".padEnd(40, "0"),
    });
    expect(mergePullRequest).toHaveBeenNthCalledWith(
      1,
      "infra",
      34,
      { method: "squash", confirm: 34, head_sha: "infra340".padEnd(40, "0") },
      expect.stringMatching(/^t-/),
    );
    // The dialog keeps what it showed, though the merged pull requests left the list to merge.
    await until(() => text(dialog).includes("✓ Merged"));
    expect(text(dialog)).toContain("1 · infra infra change #34");
    expect(text(dialog)).toContain("Merge 2 pull requests: Squash");
    expect(button(dialog, "Close")).toBeDefined();
  });

  it("stops the merge at the first pull request that fails, and says which", async () => {
    const mergePullRequest = vi
      .fn<Api["mergePullRequest"]>()
      .mockRejectedValueOnce(new Error("the head moved"))
      .mockResolvedValue();
    const { api } = task(
      [pull("infra", 34, { review: "approved" }), pull("api", 412, { review: "approved" })],
      { confirm: () => Promise.resolve({ token: "t", expires_at: 0 }), mergePullRequest },
    );
    const { host } = await mountApp(open().path, { sessions: [session], api });
    await until(() => button(host, "Merge the 2 pull requests in order") !== undefined);
    button(host, "Merge the 2 pull requests in order")?.click();
    await until(() => document.querySelector('[role="dialog"]') !== null);
    button(find(document.body, '[role="dialog"]'), "Merge 2 pull requests")?.click();
    await until(() =>
      text(find(document.body, '[role="dialog"]')).includes("infra #34: the head moved"),
    );
    expect(mergePullRequest).toHaveBeenCalledTimes(1);
  });

  it("does not offer a merge while the CI fails, and says why", async () => {
    const { api } = task([pull("api", 412, { review: "approved", checks: "failing" })]);
    const { host } = await mountApp(open().path, { sessions: [session], api });
    await until(() => text(host).includes("Fix the CI before merging"));
    expect(button(host, /^Merge/)).toBeUndefined();
  });

  it("offers to delete the worktrees and archive the task once everything is merged", async () => {
    const removeWorktrees = vi
      .fn<Api["removeWorktrees"]>()
      .mockResolvedValue({ removed: [], refused: [] });
    const setArchived = vi.fn<Api["setArchived"]>().mockResolvedValue();
    const { api } = task(
      [pull("infra", 34, { state: "merged" }), pull("api", 412, { state: "merged" })],
      {
        removeWorktrees,
        setArchived,
      },
    );
    const { host } = await mountApp(open().path, { sessions: [session], api });
    await until(() => button(host, "Delete the 2 worktrees") !== undefined);
    expect(text(find(host, 'section[aria-label="Next"]'))).toContain(
      "Deploying is not available yet",
    );
    expect(find(host, '[aria-label="Steps"]').textContent).toContain("✓ Merge");
    button(host, "Delete the 2 worktrees")?.click();
    await until(() => document.querySelector('[role="dialog"]') !== null);
    expect(removeWorktrees).not.toHaveBeenCalled();
    button(find(document.body, '[role="dialog"]'), "Delete the 2 worktrees")?.click();
    await until(() => removeWorktrees.mock.calls.length === 1);
    expect(removeWorktrees).toHaveBeenCalledWith({
      worktrees: [
        { session_id: "s1", session_repo_id: "r-infra" },
        { session_id: "s1", session_repo_id: "r-api" },
      ],
    });
    button(host, "Archive the task")?.click();
    await until(() => setArchived.mock.calls.length === 1);
    expect(setArchived).toHaveBeenCalledWith("s1", true);
  });

  it("shows a refused worktree's reason", async () => {
    const removeWorktrees = vi.fn<Api["removeWorktrees"]>().mockResolvedValue({
      removed: [],
      refused: [
        {
          worktree: { session_id: "s1", session_repo_id: "r-api" },
          reason: "api has unpushed commits",
        },
      ],
    });
    const { api } = task([pull("api", 412, { state: "merged" })], { removeWorktrees });
    const { host } = await mountApp(open().path, { sessions: [session], api });
    await until(() => button(host, "Delete the 2 worktrees") !== undefined);
    button(host, "Delete the 2 worktrees")?.click();
    await until(() => document.querySelector('[role="dialog"]') !== null);
    button(find(document.body, '[role="dialog"]'), "Delete the 2 worktrees")?.click();
    await until(() =>
      text(find(document.body, '[role="dialog"]')).includes("api has unpushed commits"),
    );
  });

  it("opens the merge dialog only if the task is still ready to merge when it is read again", async () => {
    const server = task([pull("api", 412, { review: "approved" })]);
    const { host } = await mountApp(open().path, { sessions: [session], api: server.api });
    await until(() => button(host, "Merge the pull request") !== undefined);
    // CI starts failing between the page's last read and the click.
    server.state.pulls = [pull("api", 412, { review: "approved", checks: "failing" })];
    button(host, "Merge the pull request")?.click();
    await until(() => text(host).includes("Fix the CI before merging"));
    expect(document.querySelector('[role="dialog"]')).toBeNull();
  });

  it("forgets the first task when the tool shows another one", async () => {
    const other = makeSession("s2", 1000, { title: "Other task", status: "review" });
    const first = task([pull("api", 412, { state: "draft" })]);
    const second = [pull("web", 9, { state: "draft", checks: "failing" })];
    const api: Partial<Api> = {
      ...first.api,
      sessionPullRequests: (id) => Promise.resolve(id === "s1" ? first.state.pulls : second),
      getPullRequest: (repo, number) =>
        Promise.resolve(
          makePullDetail(
            [...first.state.pulls, ...second].find(
              (one) => one.repo_id === repo && one.number === number,
            ) ?? second[0],
          ),
        ),
      getSession: (id) => Promise.resolve(makeDetail(id === "s1" ? session : other, repos)),
    };
    const { host } = await mountApp("/tasks/s1/ship", { sessions: [session, other], api });
    await until(() => button(host, "Mark 1 pull request ready") !== undefined);
    window.history.pushState(null, "", "/tasks/s2/ship");
    window.dispatchEvent(new PopStateEvent("popstate"));
    await until(() => text(host).includes("CI is failing on web #9"));
    expect(button(host, /Mark .* ready/)).toBeUndefined();
    expect(text(find(host, 'section[aria-label="Next"]'))).not.toContain("api");
  });

  it("says there is nothing to ship without a pull request", async () => {
    const { api } = task([]);
    const { host } = await mountApp(open().path, { sessions: [session], api });
    await until(() => text(host).includes("No pull request yet"));
  });

  describe("opening the pull requests by hand", () => {
    const shippable = {
      ...session,
      attached_repos: [
        { id: "r-infra", repo_id: "infra", name: "infra", mode: "write" as const, primary: true },
        { id: "r-api", repo_id: "api", name: "api", mode: "write" as const, primary: false },
      ],
    };
    const changed = (id: string, name: string) => ({
      session_repo_id: id,
      name,
      branch: "calin/pdf",
      base_ref: "abc",
      added: 1,
      removed: 0,
      files: [
        {
          path: "a",
          old_path: null,
          status: "added" as const,
          added: 1,
          removed: 0,
          binary: false,
        },
      ],
    });

    it("opens drafts from the empty state, and shows each repo's result as it comes", async () => {
      const shipSession = vi.fn(() => Promise.resolve());
      const { api } = task([], {
        shipSession,
        getChanges: () => Promise.resolve([changed("r-infra", "infra"), changed("r-api", "api")]),
      });
      const { host, socket } = await mountApp(open().path, { sessions: [shippable], api });
      await until(() => button(host, /Open draft pull requests/) !== undefined);
      const topic = sessionTopic("s1");
      socket.emit(topic, { op: "subscribed", topic, head_seq: 0 });
      button(host, /Open draft pull requests/)!.click();
      await until(() => shipSession.mock.calls.length === 1);
      expect(shipSession).toHaveBeenCalledWith("s1", { draft: true });
      const lines = () =>
        [...host.querySelectorAll('section[aria-label="Pull requests of the task"] li')].map(
          (one) => [...one.children].map((part) => part.textContent).join(" "),
        );
      await until(() => lines().join("|") === "infra Opening…|api Opening…");
      socket.emit(topic, {
        op: "event",
        topic,
        event: makeEvent(1, {
          type: "pull_request_opened",
          pull_request: makePullRequest("r-infra", 41, { state: "draft" }),
        }),
      });
      socket.emit(topic, {
        op: "event",
        topic,
        event: makeEvent(2, {
          type: "error",
          message: "could not ship api: push failed: the remote refused it",
        }),
      });
      await until(() => lines().length === 2 && !lines().join().includes("Opening"));
      expect(lines()).toEqual([
        "infra #41 Draft",
        "api could not ship api: push failed: the remote refused it",
      ]);
      const link = find<HTMLAnchorElement>(
        host,
        'section[aria-label="Pull requests of the task"] a',
      );
      expect(link.href).toBe("https://github.com/acme/r-infra/pull/41");
    });

    it("reads the pull requests again as soon as the task has a new one", async () => {
      const sessionPullRequests = vi.fn(() => Promise.resolve([] as WorkPullRequest[]));
      const { api } = task([], { sessionPullRequests, getChanges: () => Promise.resolve([]) });
      const { host, socket } = await mountApp(open().path, { sessions: [shippable], api });
      await until(() => text(host).includes("No pull request yet"));
      const reads = sessionPullRequests.mock.calls.length;
      socket.emit(TOPIC_SESSIONS, {
        op: "session_upserted",
        session: {
          ...shippable,
          pull_requests: [{ number: 41, state: "draft", checks: "none", review: "none" }],
        },
      });
      await until(() => sessionPullRequests.mock.calls.length > reads);
    });

    it("says why the server refused to open them", async () => {
      const { api } = task([], {
        shipSession: () =>
          Promise.reject(new Error("pull requests cannot be opened: gh is not signed in")),
        getChanges: () => Promise.resolve([]),
      });
      const { host } = await mountApp(open().path, { sessions: [shippable], api });
      await until(() => button(host, /Open draft pull requests/) !== undefined);
      button(host, /Open draft pull requests/)!.click();
      await until(() =>
        text(host).includes("Not opened: pull requests cannot be opened: gh is not signed in"),
      );
    });

    it("offers nothing while the task is still at work", async () => {
      const { api } = task([], { getChanges: () => Promise.resolve([]) });
      const { host } = await mountApp(open().path, {
        sessions: [{ ...shippable, status: "running" }],
        api,
      });
      await until(() => text(host).includes("No pull request yet"));
      expect(button(host, /Open draft pull requests/)).toBeUndefined();
    });
  });

  it("sorts the pull requests by a header and keeps each one's place in the merge order", async () => {
    const { api } = task([
      pull("infra", 34, { state: "open", checks: "pending" }),
      pull("api", 412, { state: "draft" }),
      pull("web", 7, { state: "merged", checks: "failing" }),
    ]);
    const { host } = await mountApp(open().path, { sessions: [session], api });
    await until(() => host.querySelectorAll('[role="row"]').length === 4);
    const rows = () => [...host.querySelectorAll('[role="row"]')].slice(1);
    const numbers = () => rows().map((row) => /#(\d+)/.exec(text(row))?.[1] ?? "");
    expect(numbers()).toEqual(["34", "412", "7"]);
    await expectSortCycle(host, "Repo", numbers, ["412", "34", "7"], ["7", "34", "412"]);
    // State goes by the life of a pull request (draft, open, merged), not the alphabet.
    await expectSortCycle(host, "State", numbers, ["412", "34", "7"], ["7", "34", "412"]);
    // CI goes by need for attention: failing, pending, passing.
    await expectSortCycle(host, "CI", numbers, ["7", "34", "412"], ["412", "34", "7"]);
    await clickHeader(host, "Repo");
    expect(text(rows()[0])).toMatch(/^2 ?api/);
  });

  it("sorts the cards on a phone from Sort by", async () => {
    const { api } = task([
      pull("infra", 34, { state: "draft" }),
      pull("api", 412, { state: "draft" }),
    ]);
    const { host } = await mountApp(open().path, { sessions: [session], api, width: PHONE });
    await until(() => text(host).includes("Mark 2 pull requests ready"));
    const order = () =>
      [...text(find(host, "main")).matchAll(/(\d) · (infra|api)/g)].map((m) => m[2]);
    expect(order()).toEqual(["infra", "api"]);
    await chooseSortBy(host, "Repo");
    expect(order()).toEqual(["api", "infra"]);
    // The card keeps its merge position.
    expect(text(find(host, "main"))).toContain("2 · api");
  });

  it("shows a card for each pull request on a phone, and no table", async () => {
    const { api } = task([
      pull("infra", 34, { state: "draft" }),
      pull("api", 412, { state: "draft" }),
    ]);
    const { host } = await mountApp(open().path, { sessions: [session], api, width: PHONE });
    await until(() => text(host).includes("Mark 2 pull requests ready"));
    expect(host.querySelector('[role="table"]')).toBeNull();
    expect(text(find(host, "main"))).toContain("1 · infra");
    expect(text(find(host, "main"))).toContain("2 · api");
  });
});
