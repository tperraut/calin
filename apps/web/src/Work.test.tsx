import { flush } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { App } from "./App";
import type { Api } from "@calin/client/api/http";
import type { Health } from "@calin/client/gen/Health";
import type { ProjectView } from "@calin/client/gen/ProjectView";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { itemNumber, runLook, workItemPath, workPath, workTabFrom } from "./lib/work";
import { createAppState } from "./state/app";
import { fakeApi, FakeSocket, immediately, makeRepo } from "./test/fakes";
import { click, find, findByText, mount, pageShown, unmountAll, until } from "./test/render";

afterEach(() => unmountAll());

const HEAD = "0123456789abcdef0123456789abcdef01234567";

const health: Health = {
  name: "calin",
  version: "1",
  dry_run: true,
  runners: ["mock"],
  github_problem: null,
};

const pull = (number: number, patch: Partial<WorkPullRequest> = {}): WorkPullRequest => ({
  repo_id: "api",
  number,
  title: `Pull ${number}`,
  state: "open",
  author: "octocat",
  updated_at: Date.now() - 60_000,
  url: `https://github.com/acme/api/pull/${number}`,
  branch: `fix/${number}`,
  base: "main",
  checks: "failing",
  review: "none",
  sessions: [],
  ...patch,
});

async function open(path: string, routes: Partial<Api> = {}) {
  history.replaceState(null, "", path);
  const socket = new FakeSocket();
  const api = fakeApi({
    health: () => Promise.resolve(health),
    listRepos: () => Promise.resolve([makeRepo("api"), makeRepo("web")]),
    ...routes,
  });
  const state = createAppState({ api, socket, schedule: immediately });
  const host = mount(() => <App state={state} />);
  socket.setState("open");
  await until(() => pageShown(host));
  return { host, main: () => find(host, "main") };
}

describe("the Work page's words and addresses", () => {
  it("reads its tab, numbers and paths from the address", () => {
    expect(workTabFrom("ci")).toBe("ci");
    expect(workTabFrom("nope")).toBe("pulls");
    expect(workTabFrom(undefined)).toBe("pulls");
    expect(itemNumber("12")).toBe(12);
    for (const bad of ["0", "-1", "1.5", "abc", "", undefined, "12345678901"]) {
      expect(itemNumber(bad)).toBeUndefined();
    }
    expect(workItemPath("a b", "pull_request", 3)).toBe("/work/a%20b/pull/3");
    expect(workItemPath("api", "issue", 4)).toBe("/work/api/issue/4");
    expect(workPath("pulls", undefined)).toBe("/work");
    expect(workPath("ci", "api")).toBe("/work?tab=ci&repo=api");
    expect(runLook("failure")).toEqual({ label: "Failed", tone: "danger" });
  });
});

describe("the Work page", () => {
  it("lists pull requests across repos with their sessions, and says which repo failed", async () => {
    const listWorkPullRequests = vi.fn<Api["listWorkPullRequests"]>().mockResolvedValue({
      items: [
        pull(7, {
          sessions: [{ session_id: "s1", title: "Fix it", status: "review", origin: "branch" }],
        }),
        pull(3, { repo_id: "web", state: "draft", checks: "passing" }),
      ],
      problems: [{ repo_id: "docs", name: "docs", problem: "HTTP 502" }],
      updated_at: Date.now(),
    });
    const { main } = await open("/work", { listWorkPullRequests });
    await until(() => main().querySelectorAll('[data-part="pull-request"]').length === 2);
    expect(listWorkPullRequests).toHaveBeenCalledWith({ repo: undefined, state: "open" });
    const text = main().textContent ?? "";
    expect(text).toContain("Checks failing");
    expect(text).toContain("Draft");
    expect(text).toContain("docs: HTTP 502");
    const chip = findByText<HTMLAnchorElement>(main(), "a", "Fix it");
    expect(chip.getAttribute("href")).toBe("/s/s1");
    const title = find<HTMLAnchorElement>(main(), 'a[href="/work/api/pull/7"]');
    expect(title.textContent).toContain("Pull 7");
  });

  it("switches to CI and to one repo through the address", async () => {
    const listWorkRuns = vi.fn<Api["listWorkRuns"]>().mockResolvedValue({
      items: [
        {
          repo_id: "api",
          id: 9,
          workflow: "CI",
          title: "Fix it",
          branch: "fix/7",
          sha: "abc",
          event: "pull_request",
          state: "failure",
          url: "javascript:alert(1)",
          updated_at: Date.now(),
          pull_request: 7,
          sessions: [],
        },
      ],
      problems: [],
      updated_at: Date.now(),
    });
    const listWorkPullRequests = vi
      .fn<Api["listWorkPullRequests"]>()
      .mockResolvedValue({ items: [], problems: [], updated_at: Date.now() });
    const { main } = await open("/work", { listWorkRuns, listWorkPullRequests });
    await until(() => (main().textContent ?? "").includes("No pull requests here."));
    await click(findByText(main(), "button", "CI"));
    await until(() => main().querySelector('[data-part="run"]') !== null);
    expect(location.search).toBe("?tab=ci");
    expect(main().textContent).toContain("Failed");
    // A link GitHub would never send is not made a link.
    expect(main().querySelector('a[href^="javascript"]')).toBeNull();
    expect(find(main(), 'a[href="/work/api/pull/7"]').textContent).toBe("#7");
    const select = find<HTMLSelectElement>(main(), "select");
    select.value = "api";
    select.dispatchEvent(new Event("change", { bubbles: true }));
    await until(() => listWorkRuns.mock.calls.some(([query]) => query?.repo === "api"));
  });

  it("shows a pull request in full: body as text, checks, reviews and comments", async () => {
    const detail: PullRequestDetail = {
      pull_request: pull(7),
      body: "## Why\n<script>alert(1)</script> **bold**",
      comments: [
        { author: "reviewer", body: "Looks [good](javascript:x)", created_at: 1, url: null },
      ],
      reviews: [{ author: "reviewer", state: "changes_requested", body: "", submitted_at: 2 }],
      review_requests: ["core"],
      checks: [
        {
          name: "ci / test",
          workflow: "CI",
          state: "failure",
          url: "https://github.com/acme/api/actions/runs/1",
        },
      ],
      files: [{ path: "src/a.rs", additions: 2, deletions: 1 }],
      additions: 2,
      deletions: 1,
    };
    const getPullRequest = vi.fn<Api["getPullRequest"]>().mockResolvedValue(detail);
    const { main } = await open("/work/api/pull/7", { getPullRequest });
    await until(() => main().querySelector('[data-part="checks"]') !== null);
    expect(getPullRequest).toHaveBeenCalledWith("api", 7);
    expect(main().querySelector("script")).toBeNull();
    expect(main().textContent).toContain("<script>alert(1)</script>");
    expect(main().querySelector('a[href^="javascript"]')).toBeNull();
    expect(main().textContent).toContain("Changes requested");
    expect(main().textContent).toContain("Asked to review: core");
    expect(main().textContent).toContain("src/a.rs");
    expect(findByText(main(), "a", "Open on GitHub").getAttribute("href")).toBe(
      "https://github.com/acme/api/pull/7",
    );
  });

  it("says an address that names no item is wrong, without asking", async () => {
    const getPullRequest = vi.fn<Api["getPullRequest"]>();
    const { main } = await open("/work/api/pull/zero", { getPullRequest });
    await until(() => (main().textContent ?? "").includes("names no issue or pull request"));
    expect(getPullRequest).not.toHaveBeenCalled();
  });
});

describe("actions on a pull request", () => {
  const detail = (patch: Partial<WorkPullRequest> = {}): PullRequestDetail => ({
    pull_request: pull(7, patch),
    body: "",
    comments: [],
    reviews: [],
    review_requests: [],
    checks: [],
    files: [],
    additions: 0,
    deletions: 0,
    head_sha: HEAD,
  });

  it("merges only from a dialog that names the pull request, with its own confirmation", async () => {
    const mergePullRequest = vi.fn<Api["mergePullRequest"]>().mockResolvedValue();
    const getPullRequest = vi.fn<Api["getPullRequest"]>().mockResolvedValue(detail());
    let asked = 0;
    const confirm = vi.fn<Api["confirm"]>(() => {
      asked += 1;
      return Promise.resolve({ token: `t${asked}`, expires_at: 0 });
    });
    const { host, main } = await open("/work/api/pull/7", {
      getPullRequest,
      mergePullRequest,
      confirm,
    });
    await until(() => main().querySelector('[data-part="actions"]') !== null);
    expect(mergePullRequest).not.toHaveBeenCalled();
    await click(findByText(main(), "button", "Merge…"));
    const dialog = find(host, '[data-part="merge-dialog"]');
    expect(dialog.textContent).toContain("#7");
    expect(dialog.textContent).toContain("Pull 7");
    const rebase = find<HTMLInputElement>(dialog, 'input[value="rebase"]');
    rebase.checked = true;
    rebase.dispatchEvent(new Event("change", { bubbles: true }));
    flush();
    const confirmButton = findByText<HTMLButtonElement>(dialog, "button", "Rebase and merge: #7");
    // Disabled until the confirmation for that method came back.
    await until(() => !confirmButton.disabled);
    await click(confirmButton);
    await until(() => mergePullRequest.mock.calls.length === 1);
    // Asked when the dialog opened, for the merge commit it preselects, then again for the method
    // chosen; the last one is sent.
    const merging = { action: "merge", repo_id: "api", number: 7, head_sha: HEAD } as const;
    expect(confirm.mock.calls).toEqual([
      [{ ...merging, method: "merge" }],
      [{ ...merging, method: "rebase" }],
    ]);
    expect(mergePullRequest).toHaveBeenCalledWith(
      "api",
      7,
      { method: "rebase", confirm: 7, head_sha: HEAD },
      "t2",
    );
  });

  it("offers ready for a draft, no merge, and posts a comment", async () => {
    const getPullRequest = vi
      .fn<Api["getPullRequest"]>()
      .mockResolvedValue(detail({ state: "draft", checks: "passing" }));
    const commentWork = vi.fn<Api["commentWork"]>().mockResolvedValue({
      author: null,
      body: "Thanks",
      created_at: 1,
      url: null,
    });
    const { main } = await open("/work/api/pull/7", { getPullRequest, commentWork });
    await until(() => main().querySelector('[data-part="actions"]') !== null);
    const buttons = [...main().querySelectorAll("button")].map((one) => one.textContent);
    expect(buttons).toContain("Mark ready for review");
    expect(buttons).not.toContain("Merge…");
    expect(buttons).not.toContain("Send failing CI to the agent");
    const box = find<HTMLTextAreaElement>(main(), "textarea");
    box.value = "Thanks";
    box.dispatchEvent(new InputEvent("input", { bubbles: true }));
    flush();
    await click(findByText(main(), "button", "Comment"));
    await until(() => commentWork.mock.calls.length === 1);
    expect(commentWork).toHaveBeenCalledWith("api", "pull_request", 7, "Thanks");
    await until(() => getPullRequest.mock.calls.length === 2);
  });
});

describe("live state", () => {
  it("asks GitHub again on Refresh, and says when it last answered", async () => {
    const listWorkPullRequests = vi
      .fn<Api["listWorkPullRequests"]>()
      .mockResolvedValue({ items: [pull(7)], problems: [], updated_at: Date.now() - 120_000 });
    const { main } = await open("/work", { listWorkPullRequests });
    await until(() => main().querySelector('[data-part="pull-request"]') !== null);
    expect(main().textContent).toContain("updated 2 min ago");
    await click(findByText(main(), "button", "Refresh"));
    await until(() => listWorkPullRequests.mock.calls.length === 2);
    expect(listWorkPullRequests.mock.calls[0][0]?.fresh).toBeUndefined();
    expect(listWorkPullRequests.mock.calls[1][0]?.fresh).toBe(true);
  });
});

describe("the GitHub project", () => {
  const view = (patch: Partial<ProjectView> = {}): ProjectView => ({
    configured: true,
    project: "acme/3",
    board: {
      title: "Roadmap",
      url: "https://github.com/orgs/acme/projects/3",
      statuses: [
        { id: "o1", name: "Todo" },
        { id: "o2", name: "Done" },
      ],
      items: [
        {
          id: "i1",
          title: "Login fails",
          status_id: "o1",
          kind: "issue",
          repository: "acme/api",
          repo_id: "api",
          number: 12,
          url: "https://github.com/acme/api/issues/12",
          sessions: [],
        },
      ],
    },
    problem: null,
    command: null,
    ...patch,
  });

  it("is a tab only once named, grouped by status, and an item moves", async () => {
    const getProject = vi.fn<Api["getProject"]>().mockResolvedValue(view());
    const moveProjectItem = vi.fn<Api["moveProjectItem"]>().mockResolvedValue();
    const listWorkPullRequests = vi
      .fn<Api["listWorkPullRequests"]>()
      .mockResolvedValue({ items: [], problems: [], updated_at: Date.now() });
    const { main } = await open("/work?tab=project", {
      getProject,
      moveProjectItem,
      listWorkPullRequests,
    });
    await until(() => main().querySelector('[data-part="project"]') !== null);
    expect(find(main(), 'section[aria-label="Todo"]').textContent).toContain("Login fails");
    expect(find(main(), 'a[href="/work/api/issue/12"]').textContent).toContain("#12");
    const select = find<HTMLSelectElement>(main(), '[data-part="project-item"] select');
    select.value = "o2";
    select.dispatchEvent(new Event("change", { bubbles: true }));
    await until(() => moveProjectItem.mock.calls.length === 1);
    expect(moveProjectItem).toHaveBeenCalledWith("i1", "o2");
  });

  it("says which command adds the missing scope, and is no tab when none is named", async () => {
    const missing = view({
      board: null,
      problem: "the GitHub token lacks the `project` scope",
      command: "gh auth refresh -s project",
    });
    const { main } = await open("/work?tab=project", {
      getProject: () => Promise.resolve(missing),
    });
    await until(() => main().querySelector('[data-part="project-problem"]') !== null);
    expect(find(main(), '[data-part="project-problem"] code').textContent).toBe(
      "gh auth refresh -s project",
    );
    unmountAll();
    const listWorkPullRequests = vi
      .fn<Api["listWorkPullRequests"]>()
      .mockResolvedValue({ items: [], problems: [], updated_at: Date.now() });
    const plain = await open("/work", { listWorkPullRequests });
    await until(() => (plain.main().textContent ?? "").includes("No pull requests here."));
    const tabs = [...plain.main().querySelectorAll('[role="tab"]')].map((one) => one.textContent);
    expect(tabs).toEqual(["Pull requests", "Issues", "CI"]);
  });
});

describe("impact reports", () => {
  it("renders the report and posts it as a comment only on a click", async () => {
    const detail: PullRequestDetail = {
      pull_request: pull(7, {
        sessions: [
          {
            session_id: "s9",
            title: "Impact report #7: Pull 7",
            status: "review",
            origin: "impact",
          },
        ],
      }),
      body: "",
      comments: [],
      reviews: [],
      review_requests: [],
      checks: [],
      files: [],
      additions: 0,
      deletions: 0,
    };
    const getImpactReport = vi.fn<Api["getImpactReport"]>().mockResolvedValue({
      session_id: "s9",
      repo_id: "api",
      number: 7,
      status: "review",
      markdown: "## Impact report\n\n**Risks.** Low.",
    });
    const commentWork = vi.fn<Api["commentWork"]>().mockResolvedValue({
      author: null,
      body: "x",
      created_at: 1,
      url: null,
    });
    const { main } = await open("/work/api/pull/7", {
      getPullRequest: () => Promise.resolve(detail),
      getImpactReport,
      commentWork,
    });
    await until(() => (main().textContent ?? "").includes("Low."));
    expect(getImpactReport).toHaveBeenCalledWith("s9");
    expect(commentWork).not.toHaveBeenCalled();
    await click(findByText(main(), "button", "Post as a comment"));
    await until(() => commentWork.mock.calls.length === 1);
    expect(commentWork).toHaveBeenCalledWith(
      "api",
      "pull_request",
      7,
      "## Impact report\n\n**Risks.** Low.",
    );
    expect(main().textContent).toContain("Posted on the pull request");
  });
});

describe("the Work page's address", () => {
  it("starts another tab on its default state and reads an empty repo as all", async () => {
    const { nextSearch } = await import("./pages/WorkPage");
    const now = { tab: "issues", repo: "api", state: "closed" };
    expect(nextSearch(now, { tab: "ci" })).toEqual({ tab: "ci", repo: "api", state: undefined });
    expect(nextSearch(now, { repo: "" })).toEqual({
      tab: "issues",
      repo: undefined,
      state: "closed",
    });
    expect(nextSearch(now, { state: "open" })).toEqual({ ...now, state: "open" });
    expect(nextSearch({}, { repo: "web" })).toEqual({
      tab: undefined,
      repo: "web",
      state: undefined,
    });
  });
});
