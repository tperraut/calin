import type { Api } from "@calin/client/api/http";
import { TOPIC_SESSIONS } from "@calin/client/api/socket";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { PullRequestDiff } from "@calin/client/gen/PullRequestDiff";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import type { WorkPullRequests } from "@calin/client/gen/WorkPullRequests";
import { deferred, makeRepo } from "@calin/client/testing/fixtures";
import {
  makeFileDiff,
  makePullDetail,
  makeWorkIssue,
  makeWorkPull,
} from "@calin/client/testing/work";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find } from "../../test/render";
import { FOLD_OVER } from "./FilesChanged";

const PATH = "/github/pulls?preview=acme%2Fweb%2F77";
const image = "https://user-images.githubusercontent.com/42/example.png";
const dark = "https://raw.githubusercontent.com/acme/web/main/dark.png";
const pull = makeWorkPull("web", 77, { title: "Add the Export button" });
const text = (element: Element) => (element.textContent ?? "").replace(/\s+/g, " ").trim();
const preview = (host: HTMLElement) => find(host, 'aside[aria-label="Preview"]');
const never = <T,>() => new Promise<T>(() => undefined);
const list: WorkPullRequests = { items: [pull], problems: [], updated_at: 1 };

const base = (patch: Partial<Api> = {}): Partial<Api> => ({
  listWorkPullRequests: () => Promise.resolve(list),
  listWorkIssues: () => Promise.resolve({ items: [], problems: [], updated_at: 1 }),
  listRepos: () => Promise.resolve([makeRepo("web")]),
  getPullRequest: () => Promise.resolve(makePullDetail(pull, { body: "The body." })),
  ...patch,
});

describe("the preview's header", () => {
  it("removes a merged pull from the open list even when the change arrives during a read", async () => {
    const stale = deferred<WorkPullRequests>();
    const listWorkPullRequests = vi.fn<Api["listWorkPullRequests"]>().mockResolvedValue(list);
    const { host, socket } = await mountApp(PATH, { api: base({ listWorkPullRequests }) });
    const table = () => find(host, '[role="table"][aria-label="Pull requests"]');
    await until(() => text(table()).includes("#77"));
    const reads = listWorkPullRequests.mock.calls.length;
    listWorkPullRequests.mockReturnValueOnce(stale.promise);
    socket.emit(TOPIC_SESSIONS, { op: "work_changed", repo_id: "api" });
    await until(() => listWorkPullRequests.mock.calls.length > reads);
    listWorkPullRequests.mockResolvedValue({ ...list, items: [] });
    socket.emit(TOPIC_SESSIONS, { op: "work_changed", repo_id: "web" });
    stale.resolve(list);
    await until(() => text(find(host, "main")).includes("No open pull request."));
    expect(text(find(host, 'nav[aria-label="Work"]'))).not.toContain("Pull requests1");
  });

  it("shows the title, number, state and repo of a known row before the detail arrives", async () => {
    const { host } = await mountApp(PATH, {
      api: base({ getPullRequest: () => never<PullRequestDetail>() }),
    });
    await until(() => text(preview(host)).includes("Add the Export button #77"));
    expect(text(preview(host))).toContain("Open");
    expect(text(preview(host))).toContain("web");
    // Only the body waits.
    expect(text(preview(host))).toContain("Loading…");
    expect(find(preview(host), 'a[aria-label="Open on GitHub"]').getAttribute("href")).toBe(
      "https://github.com/acme/web/pull/77",
    );
  });

  describe("the branches", () => {
    const header = (host: HTMLElement) => text(find(preview(host), ".sticky"));
    const shown = async (branches: Pick<WorkPullRequest, "base" | "branch">) => {
      const row = { ...pull, ...branches };
      const { host } = await mountApp(PATH, {
        api: base({
          listWorkPullRequests: () => Promise.resolve({ ...list, items: [row] }),
          getPullRequest: () => never<PullRequestDetail>(),
        }),
      });
      await until(() => header(host).includes("Add the Export button #77"));
      return host;
    };

    it.each([
      ["both", { base: "main", branch: "fix/77" }, "Base branch main ← head branch fix/77"],
      ["a fork's", { base: "main", branch: null }, "Base branch main ← head branch fork"],
      ["no base", { base: null, branch: "fix/77" }, "Head branch fix/77"],
    ] as const)("shows them from the list's row: %s", async (_, branches, words) => {
      expect(header(await shown(branches))).toContain(words);
    });

    it("shows nothing when GitHub gave neither", async () => {
      expect(header(await shown({ base: null, branch: null }))).not.toMatch(/branch|fork|←/i);
    });

    it("shows those of the detail once it is read, in code font, and lets a long name wrap", async () => {
      const long = "feature/" + "very-long-".repeat(12);
      const { host } = await mountApp(PATH, {
        width: PHONE,
        api: base({
          getPullRequest: () =>
            Promise.resolve(makePullDetail({ ...pull, base: "release", branch: long })),
        }),
      });
      await until(() => header(host).includes(long));
      const names = find(preview(host), ".sticky .font-code.wrap-anywhere");
      expect(text(names)).toContain("release");
      expect(names.className).toContain("min-w-0");
    });

    it("shows none for an issue", async () => {
      const issue = makeWorkIssue("web", 5);
      const { host } = await mountApp("/github/issues?preview=acme%2Fweb%2F5", {
        api: base({
          listWorkIssues: () => Promise.resolve({ items: [issue], problems: [], updated_at: 1 }),
          getIssue: () => Promise.resolve({ issue: issue.issue, body: "Text.", comments: [] }),
        }),
      });
      await until(() => text(preview(host)).includes("Text."));
      expect(header(host)).not.toMatch(/branch|←/i);
    });
  });

  it("stays in place while the body scrolls, on a desk and on a phone", async () => {
    for (const width of [undefined, PHONE]) {
      const { host } = await mountApp(PATH, { api: base(), width });
      await until(() => text(preview(host)).includes("The body."));
      const header = find(preview(host), ".sticky");
      expect(header.className).toContain("top-0");
      expect(header.textContent).toContain("Add the Export button");
      expect(header.querySelector('a[aria-label="Open on GitHub"]')).not.toBeNull();
    }
  });

  it("reads the preview and the lists again when the server says the repo's pull requests changed", async () => {
    const getPullRequest = vi.fn<Api["getPullRequest"]>(() =>
      Promise.resolve(makePullDetail(pull, { body: "The body." })),
    );
    const listWorkPullRequests = vi.fn<Api["listWorkPullRequests"]>(() => Promise.resolve(list));
    const { host, socket } = await mountApp(PATH, {
      api: base({ getPullRequest, listWorkPullRequests }),
    });
    await until(() => text(preview(host)).includes("The body."));
    const [details, lists] = [
      getPullRequest.mock.calls.length,
      listWorkPullRequests.mock.calls.length,
    ];
    socket.emit(TOPIC_SESSIONS, { op: "work_changed", repo_id: "api" });
    expect(getPullRequest).toHaveBeenCalledTimes(details);
    socket.emit(TOPIC_SESSIONS, { op: "work_changed", repo_id: "web" });
    await until(() => getPullRequest.mock.calls.length === details + 1);
    await until(() => listWorkPullRequests.mock.calls.length > lists);
  });

  it.each([
    { state: "open", reads: 2 },
    { state: "merged", reads: 1 },
  ] as const)(
    "follows a merge while resolving a $state preview in $reads reads",
    async ({ state, reads }) => {
      const first = deferred<PullRequestDetail>();
      const getPullRequest = vi
        .fn<Api["getPullRequest"]>()
        .mockReturnValueOnce(first.promise)
        .mockResolvedValue(makePullDetail({ ...pull, state: "merged" }));
      const { host, socket } = await mountApp(PATH, {
        api: base({ getPullRequest, listWorkPullRequests: async () => ({ ...list, items: [] }) }),
      });
      await until(() => getPullRequest.mock.calls.length === 1);
      socket.emit(TOPIC_SESSIONS, { op: "work_changed", repo_id: "web" });
      first.resolve(makePullDetail({ ...pull, state }));
      await until(() => text(preview(host)).includes("Conversation"));
      expect(text(preview(host))).toContain("Merged");
      expect(getPullRequest).toHaveBeenCalledTimes(reads);
    },
  );

  it("reads the detail at once, by owner/repo, without waiting for the list, and not again after it", async () => {
    let release: (value: WorkPullRequests) => void = () => undefined;
    const getPullRequest = vi.fn<Api["getPullRequest"]>(() =>
      Promise.resolve(makePullDetail(pull, { body: "The body." })),
    );
    const { host } = await mountApp(PATH, {
      api: base({
        getPullRequest,
        listWorkPullRequests: () =>
          new Promise<WorkPullRequests>((resolve) => {
            release = resolve;
          }),
      }),
    });
    await until(() => text(preview(host)).includes("The body."));
    expect(getPullRequest).toHaveBeenCalledTimes(1);
    expect(getPullRequest).toHaveBeenCalledWith("acme/web", 77);
    // The list arrives and names the repo by its catalog id: the same item, no new read.
    release(list);
    await until(() => host.querySelector('a[href*="preview=acme%2Fweb%2F77"]') !== null);
    expect(getPullRequest).toHaveBeenCalledTimes(1);
    expect(text(preview(host))).toContain("The body.");
    expect(text(preview(host))).not.toContain("Loading…");
  });

  it("reads again with the catalog id when the read by owner/repo failed and the list arrives", async () => {
    let release: (value: WorkPullRequests) => void = () => undefined;
    const getPullRequest = vi.fn<Api["getPullRequest"]>((repo) =>
      repo === "web"
        ? Promise.resolve(makePullDetail(pull, { body: "By id." }))
        : Promise.reject(new Error("unknown repo")),
    );
    const { host } = await mountApp(PATH, {
      api: base({
        getPullRequest,
        listWorkPullRequests: () =>
          new Promise<WorkPullRequests>((resolve) => {
            release = resolve;
          }),
      }),
    });
    await until(() => getPullRequest.mock.calls.length === 1);
    release(list);
    await until(() => text(preview(host)).includes("By id."));
    expect(getPullRequest.mock.calls.map((call) => call[0])).toEqual(["acme/web", "web"]);
  });

  it("shows the last read at once when it opens again, and reads again behind it", async () => {
    let reads = 0;
    const getPullRequest = vi.fn<Api["getPullRequest"]>(() => {
      reads += 1;
      return reads === 1
        ? Promise.resolve(makePullDetail(pull, { body: "First read." }))
        : never<PullRequestDetail>();
    });
    const { host } = await mountApp(PATH, { api: base({ getPullRequest }) });
    await until(() => text(preview(host)).includes("First read."));
    find<HTMLElement>(preview(host), 'a[aria-label="Close"]').click();
    await until(() => host.querySelector('aside[aria-label="Preview"]') === null);
    find<HTMLElement>(host, 'a[href*="preview=acme%2Fweb%2F77"]').click();
    await until(() => host.querySelector('aside[aria-label="Preview"]') !== null);
    expect(text(preview(host))).toContain("First read.");
    expect(getPullRequest).toHaveBeenCalledTimes(2);
  });

  it("has the icon buttons GitHub, full size and close, each with its label", async () => {
    const { host } = await mountApp(PATH, { api: base() });
    await until(() => text(preview(host)).includes("The body."));
    const labels = [...preview(host).querySelectorAll("a[aria-label], button[aria-label]")].map(
      (one) => one.getAttribute("aria-label"),
    );
    expect(labels.filter((one) => one !== "Add a comment")).toEqual([
      "Open on GitHub",
      "Open at full size",
      "Close",
    ]);
    // The comment box has no "Open on GitHub" button of its own any more.
    expect(
      [...preview(host).querySelectorAll("button, a")].filter(
        (one) => text(one) === "Open on GitHub",
      ),
    ).toEqual([]);
    expect(find(preview(host), 'a[aria-label="Close"]').getAttribute("href")).toBe("/github/pulls");
  });

  it("draws the GitHub mark in the text colour", async () => {
    const { host } = await mountApp(PATH, { api: base() });
    await until(() => text(preview(host)).includes("The body."));
    const mark = find(preview(host), 'svg[data-icon="githubMark"]');
    expect(mark.getAttribute("fill")).toBe("currentColor");
  });
});

describe("the Files changed tab", () => {
  const tab = (host: HTMLElement, name: string) =>
    [...preview(host).querySelectorAll<HTMLElement>('[role="tab"]')].find((one) =>
      text(one).startsWith(name),
    )!;
  const diff = (patch: Partial<PullRequestDiff> = {}): PullRequestDiff => ({
    files: [
      makeFileDiff("src/main.rs"),
      makeFileDiff("docs/new.md", {
        status: "added",
        added: 2,
        removed: 0,
        patch: "@@ -0,0 +1,2 @@\n+one\n+two\n",
      }),
      makeFileDiff("logo.png", { binary: true, added: 0, removed: 0, patch: "" }),
    ],
    truncated: false,
    ...patch,
  });

  it("has Conversation and Files changed tabs for a pull request, in the sticky header", async () => {
    const { host } = await mountApp(PATH, { api: base() });
    await until(() => text(preview(host)).includes("The body."));
    const tabs = [...preview(host).querySelectorAll('[role="tab"]')].map((one) => text(one));
    expect(tabs).toEqual(["Conversation", "Files changed"]);
    expect(find(preview(host), ".sticky").querySelector('[role="tablist"]')).not.toBeNull();
    expect(tab(host, "Conversation").getAttribute("aria-selected")).toBe("true");
  });

  it("has no tabs and keeps images as links for an issue", async () => {
    const issue = makeWorkIssue("web", 5);
    const { host } = await mountApp("/github/issues?preview=acme%2Fweb%2F5", {
      api: {
        ...base(),
        listWorkIssues: () => Promise.resolve({ items: [issue], problems: [], updated_at: 1 }),
        getIssue: () =>
          Promise.resolve({
            issue: issue.issue,
            body: `The issue text. ![Diagram](${image})`,
            comments: [],
          }),
      },
    });
    await until(() => text(preview(host)).includes("The issue text."));
    expect(preview(host).querySelector('[role="tab"]')).toBeNull();
    expect(preview(host).querySelector("img")).toBeNull();
    expect(find(preview(host), `a[href="${image}"]`).textContent).toBe("Image: Diagram");
  });

  it("reads the diff only when the tab is opened, shows each file with its status and counts, and keeps it", async () => {
    const getPullRequestDiff = vi.fn<Api["getPullRequestDiff"]>(() => Promise.resolve(diff()));
    const { host } = await mountApp(PATH, { api: base({ getPullRequestDiff }) });
    await until(() => text(preview(host)).includes("The body."));
    expect(getPullRequestDiff).not.toHaveBeenCalled();
    tab(host, "Files changed").click();
    await until(() => text(preview(host)).includes("src/main.rs"));
    // The lists are read by now, so the repo goes by its catalog id.
    expect(getPullRequestDiff).toHaveBeenCalledWith("web", 77);
    const body = text(preview(host));
    expect(body).not.toContain("The body.");
    const headers = [...preview(host).querySelectorAll("button[aria-expanded]")].map((one) =>
      text(one),
    );
    expect(headers).toEqual(["src/main.rsmodified+1−1", "docs/new.mdadded+2", "logo.pngmodified"]);
    expect(body).toContain("A binary file: there are no lines to show.");
    // The lines are text, with their signs; nothing can be picked.
    expect(body).toContain("old");
    expect(preview(host).querySelector('button[class*="group"]')).toBeNull();
    // The tab says how many files, once known.
    expect(text(tab(host, "Files changed"))).toBe("Files changed3");

    // Back to the conversation and again: the kept diff shows at once, and it is read again.
    tab(host, "Conversation").click();
    await until(() => text(preview(host)).includes("The body."));
    getPullRequestDiff.mockImplementation(() => new Promise<PullRequestDiff>(() => undefined));
    tab(host, "Files changed").click();
    await until(() => getPullRequestDiff.mock.calls.length === 2);
    expect(text(preview(host))).toContain("src/main.rs");
    expect(text(preview(host))).not.toContain("Loading…");
  });

  it("says Loading… until the diff arrives, and shows the error when it cannot be read", async () => {
    let fail: (reason: Error) => void = () => undefined;
    const { host } = await mountApp(PATH, {
      api: base({
        getPullRequestDiff: () =>
          new Promise<PullRequestDiff>((_, reject) => {
            fail = reject;
          }),
      }),
    });
    await until(() => text(preview(host)).includes("The body."));
    tab(host, "Files changed").click();
    await until(() => text(preview(host)).includes("Loading…"));
    fail(new Error("GitHub said no."));
    await until(() => preview(host).querySelector('p[role="alert"]') !== null);
    expect(text(find(preview(host), 'p[role="alert"]'))).toBe("GitHub said no.");
  });

  it("folds a file with a very long patch, and a click opens it", async () => {
    const long = `@@ -1 +1 @@\n-a\n+${"b".repeat(FOLD_OVER)}\n`;
    const { host } = await mountApp(PATH, {
      api: base({
        getPullRequestDiff: () =>
          Promise.resolve(diff({ files: [makeFileDiff("big.txt", { patch: long })] })),
      }),
    });
    await until(() => text(preview(host)).includes("The body."));
    tab(host, "Files changed").click();
    await until(() => text(preview(host)).includes("big.txt"));
    const header = find<HTMLElement>(preview(host), "button[aria-expanded]");
    expect(header.getAttribute("aria-expanded")).toBe("false");
    expect(text(preview(host))).not.toContain("bbbbbbbb");
    header.click();
    await until(() => text(preview(host)).includes("bbbbbbbb"));
  });

  it("tells that the diff is too large to show in full, with a way out to GitHub", async () => {
    const { host } = await mountApp(PATH, {
      api: base({ getPullRequestDiff: () => Promise.resolve(diff({ truncated: true })) }),
    });
    await until(() => text(preview(host)).includes("The body."));
    tab(host, "Files changed").click();
    await until(() => text(preview(host)).includes("too large to show in full"));
    expect(text(preview(host))).toContain(
      "The diff is too large to show in full: open it on GitHub.",
    );
    const link = find(preview(host), 'a[href$="/pull/77/files"]');
    expect(text(link)).toBe("open it on GitHub");
  });
});

describe("the Reviews part", () => {
  const comment = (body: string, author = "copilot-pull-request-reviewer") => ({
    author,
    body,
    created_at: 1,
    url: null,
  });
  const detail = (patch: Partial<PullRequestDetail>) => () =>
    Promise.resolve(makePullDetail(pull, { body: "The body.", ...patch }));
  const section = (host: HTMLElement) => find(preview(host), 'section[aria-label="Reviews"]');

  it("is absent when nobody was asked, nothing was reviewed and there is no thread", async () => {
    const { host } = await mountApp(PATH, { api: base() });
    await until(() => text(preview(host)).includes("The body."));
    expect(preview(host).querySelector('section[aria-label="Reviews"]')).toBeNull();
  });

  it("names who was asked, Copilot as Copilot, and each review with its verdict and text", async () => {
    const { host } = await mountApp(PATH, {
      api: base({
        getPullRequest: detail({
          review_requests: ["octocat", "copilot-pull-request-reviewer"],
          reviews: [
            {
              author: "copilot-pull-request-reviewer",
              state: "commented",
              body: "## Overview\n\nTwo **things**.",
              submitted_at: 1,
              id: "PRR_1",
            },
            { author: "octocat", state: "approved", body: "", submitted_at: null },
            { author: "hubot", state: "changes_requested", body: "Not yet.", submitted_at: 1 },
          ],
        }),
      }),
    });
    await until(() => preview(host).querySelector('section[aria-label="Reviews"]') !== null);
    const reviews = section(host);
    expect(text(reviews)).toContain("Asked: octocat, Copilot");
    expect(text(reviews)).toContain("Copilot · Commented");
    expect(text(reviews)).toContain("Overview");
    expect(reviews.querySelector("strong")?.textContent).toBe("things");
    // An empty body is no card: one line with the verdict.
    expect(text(reviews)).toContain("octocat · Approved");
    expect(text(reviews)).toContain("hubot · Changes requested");
    expect(text(reviews)).toContain("Not yet.");
  });

  it("unfolds an open thread and folds a resolved and an outdated one, each by its path and line", async () => {
    const long = "crates/a/very/long/path/that/keeps/going/and/going/handler.rs";
    const { host } = await mountApp(PATH, {
      width: PHONE,
      api: base({
        getPullRequest: detail({
          reviews: [
            {
              author: "copilot-pull-request-reviewer",
              state: "commented",
              body: "",
              submitted_at: 1,
              id: "PRR_1",
            },
          ],
          review_threads: [
            {
              path: long,
              line: 42,
              resolved: false,
              outdated: false,
              review_id: "PRR_1",
              comments: [comment("Why this?"), comment("Fixed.", "octocat")],
            },
            {
              path: "Cargo.toml",
              line: 7,
              resolved: true,
              outdated: false,
              review_id: "PRR_1",
              comments: [comment("Pinned on purpose?")],
            },
            {
              path: "src/old.rs",
              line: null,
              resolved: false,
              outdated: true,
              comments: [comment("Gone now")],
            },
          ],
        }),
      }),
    });
    await until(() => preview(host).querySelector('section[aria-label="Reviews"]') !== null);
    const reviews = section(host);
    const heads = [...reviews.querySelectorAll("button[aria-expanded]")];
    expect(heads.map((one) => text(one))).toEqual([
      long + ":42",
      "Cargo.toml:7Resolved",
      "src/old.rsOutdated",
    ]);
    expect(heads.map((one) => one.getAttribute("aria-expanded"))).toEqual([
      "true",
      "false",
      "false",
    ]);
    expect(text(reviews)).toContain("Why this?");
    expect(text(reviews)).toContain("octocat");
    expect(text(reviews)).not.toContain("Pinned on purpose?");
    expect(text(reviews)).not.toContain("Gone now");
    expect(heads[0]?.querySelector("span")?.className).toContain("wrap-anywhere");
    expect((heads[0] as HTMLElement).className).toContain("min-h-11");
    (heads[1] as HTMLElement).click();
    await until(() => text(reviews).includes("Pinned on purpose?"));
  });

  it("shows the threads of no known review, and says when the threads could not be read", async () => {
    const { host } = await mountApp(PATH, {
      api: base({
        getPullRequest: detail({
          review_threads: [
            {
              path: "a.rs",
              line: 1,
              resolved: false,
              outdated: false,
              review_id: "PRR_gone",
              comments: [comment("Stray")],
            },
          ],
        }),
      }),
    });
    await until(() => text(preview(host)).includes("Stray"));
    const failed = await mountApp(PATH, {
      api: base({
        getPullRequest: detail({ review_threads_problem: "The line comments could not be read." }),
      }),
    });
    await until(() => text(preview(failed.host)).includes("The line comments could not be read."));
  });

  it("keeps open sections and images when only the checks or discussion change", async () => {
    const body = `<details><summary>Architecture</summary>![Diagram](${image})</details>`;
    let updated = false;
    const { host, socket } = await mountApp(PATH, {
      api: base({
        getPullRequest: () =>
          detail({
            body,
            comments: [comment(body), comment(updated ? "New text" : "Old text")],
            reviews: [{ id: "review", author: "user", state: "commented", body, submitted_at: 1 }],
          })(),
      }),
    });
    await until(() => text(preview(host)).includes("Old text"));
    const folds = [...preview(host).querySelectorAll("details")];
    expect(folds).toHaveLength(3);
    for (const fold of folds) fold.open = true;
    const images = [...preview(host).querySelectorAll("img")];
    updated = true;
    socket.emit(TOPIC_SESSIONS, { op: "work_changed", repo_id: "web" });
    await until(() => text(preview(host)).includes("New text"));
    expect(folds.every((fold) => fold.open && fold.isConnected)).toBe(true);
    expect(images).toHaveLength(3);
    expect(images.every((img) => img.isConnected)).toBe(true);
  });

  it("preserves table rows, headings, lists, links and quotes around rich text", async () => {
    const body = [
      "## **Review <code>x</code> now**",
      "",
      "| Before | After |",
      "| --- | --- |",
      `| <!-- hidden --> <img src="${image}"> | ![after](${dark}) |`,
      "| <sub>old</sub> | <b>new</b><br>line |",
      "",
      `- [![badge](${image})](https://example.com/report)`,
      "- [see <b>this</b>](https://example.com)",
      "",
      "> <details>",
      ">",
      "> <summary>Changes</summary>",
      `> ![quoted](${image})`,
      "> </details>",
    ].join("\n");
    const { host } = await mountApp(PATH, { api: base({ getPullRequest: detail({ body }) }) });
    await until(() => text(preview(host)).includes("Review"));
    const card = preview(host);
    expect(card.querySelectorAll("td img")).toHaveLength(2);
    expect(find(card, "td sub").textContent).toBe("old");
    expect(find(card, "td b + br")).toBeTruthy();
    expect(find(card, "h3 strong code").textContent).toBe("x");
    expect(find(card, "li a img").closest("a")?.href).toBe("https://example.com/report");
    expect(find(card, "li a b").textContent).toBe("this");
    expect(find(card, "blockquote details img").getAttribute("alt")).toBe("quoted");
    expect(card.querySelector("a a")).toBeNull();
  });

  it.each([
    ["list", "- a\n- b", "li", 2],
    ["table", `| Before | After |\n| --- | --- |\n| old | ![after](${image}) |`, "tbody tr", 1],
  ] as const)("closes a fold immediately after a %s", async (_, content, selector, count) => {
    const body = `<details>\n<summary>Changes</summary>\n\n${content}\n</details>\n\nAfter the fold`;
    const { host } = await mountApp(PATH, { api: base({ getPullRequest: detail({ body }) }) });
    await until(() => text(preview(host)).includes("After the fold"));
    const fold = find(preview(host), "details");
    expect(text(fold)).not.toContain("After the fold");
    expect(text(fold)).not.toContain("</details>");
    expect(fold.querySelectorAll(selector)).toHaveLength(count);
    if (selector === "tbody tr") expect(find(fold, "td img").getAttribute("src")).toBe(image);
  });

  it("keeps a single-line fold inside a list item", async () => {
    const body = "- <details><summary>More</summary>**Content**</details>\n- Next";
    const { host } = await mountApp(PATH, { api: base({ getPullRequest: detail({ body }) }) });
    await until(() => text(preview(host)).includes("Next"));
    expect(find(preview(host), "li details strong").textContent).toBe("Content");
    expect(text(find(preview(host), "li details"))).not.toContain("Next");
  });

  it("limits how far an image or badge can search for the end of its address", async () => {
    const long = image + "x".repeat(2048);
    const body = `![large](${long}) [![badge](${long})](https://example.com) End`;
    const { host } = await mountApp(PATH, { api: base({ getPullRequest: detail({ body }) }) });
    await until(() => text(preview(host)).includes("End"));
    expect(preview(host).querySelectorAll("img")).toHaveLength(0);
  });

  it("hides template comments across blocks and stops searching after an unmatched opener", async () => {
    const body = [
      "<!-- Describe",
      "",
      "# secret",
      "- item -->",
      "",
      "Visible",
      "",
      "<!--".repeat(16000),
    ].join("\n");
    const { host } = await mountApp(PATH, { api: base({ getPullRequest: detail({ body }) }) });
    await until(() => text(preview(host)).includes("Visible"));
    expect(text(preview(host))).not.toContain("secret");
    expect(text(preview(host))).toContain("<!--");
  });

  it("requests only the visible dark attachment and keeps the original link while loading", async () => {
    const id = "bbbbbbbb-2222-4333-8444-abcdef123456";
    const asset = "https://github.com/user-attachments/assets/";
    const light = asset + "aaaaaaaa-1111-4222-8333-123456789abc";
    const body = `<a href="${light}"><picture><source media="(prefers-color-scheme: dark)" srcset="${asset}${id}"><img alt="Design" src="${light}"></picture></a>`;
    const download = deferred<Blob>();
    const getGitHubAttachment = vi.fn<Api["getGitHubAttachment"]>(() => download.promise);
    let visible: (() => void) | undefined;
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        constructor(notify: (entries: { isIntersecting: boolean }[]) => void) {
          visible = () => notify([{ isIntersecting: true }]);
        }
        observe() {}
        disconnect() {}
      },
    );
    try {
      const { host } = await mountApp(PATH, {
        api: base({ getPullRequest: detail({ body }), getGitHubAttachment }),
      });
      await until(() => preview(host).querySelector(`a[href="${light}"]`) !== null);
      expect(getGitHubAttachment).not.toHaveBeenCalled();
      visible?.();
      expect(getGitHubAttachment).toHaveBeenCalledExactlyOnceWith(id, expect.any(AbortSignal));
      const link = find(preview(host), `a[href="${light}"]`);
      expect(link.textContent).toContain("Design");
      download.resolve(new Blob(["svg"], { type: "image/svg+xml" }));
      await until(() => link.querySelector("img") !== null);
      expect(find<HTMLImageElement>(link, "img").src).toBe("data:image/svg+xml;base64,c3Zn");
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("folds a linked diagram with its Markdown caption and formatted summary", async () => {
    const body = [
      "## Changes",
      "Diff: <code>origin/dev...fix_1</code> · <sub>Generated</sub>",
      "",
      "<details><summary><b>Booking</b></summary>",
      "",
      "Ghosted = `dev` today, **marked** = this PR.",
      "",
      `<a href="${image}"><picture><source media="(prefers-color-scheme: dark)" srcset="${dark}"><img width="2000" alt="Booking &amp; gifts" src="${image}"></picture></a>`,
      "</details>",
      "",
      "Outside.",
    ].join("\n");
    const { host } = await mountApp(PATH, { api: base({ getPullRequest: detail({ body }) }) });
    await until(() => text(preview(host)).includes("Outside."));
    const card = preview(host);
    expect(find(card, "h3").textContent).toBe("Changes");
    expect(find(card, "p code").textContent).toBe("origin/dev...fix_1");
    expect(find(card, "sub").textContent).toBe("Generated");
    const fold = find<HTMLDetailsElement>(card, "details");
    expect(fold.open).toBe(false);
    expect(find(fold, "summary b").textContent).toBe("Booking");
    expect(find(fold, "strong").textContent).toBe("marked");
    expect(text(fold)).not.toContain("Outside.");
    const diagram = find<HTMLImageElement>(fold, "a img");
    expect(diagram.alt).toBe("Booking & gifts");
    expect(diagram.closest("a")?.href).toBe(image);
    expect(diagram.getAttribute("referrerpolicy")).toBe("no-referrer");
    expect(diagram.src).toBe(dark);
    expect(text(card)).not.toMatch(/<\/?(a|picture|source|details|code|sub)\b/);
  });

  it("preserves code examples and renders the Markdown in an open fold", async () => {
    const example = "<details><summary>Example</summary></details>";
    const body = [
      `\`${example}\``,
      "",
      "<details open>",
      "<summary>**Tests**</summary>",
      "",
      "A <b>case</b><br>with <code>&lt;input&gt; &amp; **text**</code>.",
      "",
      "~~~",
      "<!-- example -->",
      "~~~",
      "",
      "</details>",
    ].join("\n");
    const { host } = await mountApp(PATH, { api: base({ getPullRequest: detail({ body }) }) });
    await until(() => text(preview(host)).includes("Tests"));
    const card = preview(host);
    expect(find(card, "p code").textContent).toBe(example);
    expect(card.querySelectorAll("details")).toHaveLength(1);
    const fold = find(card, "details[open]");
    expect(find(fold, "summary strong").textContent).toBe("Tests");
    expect(find(fold, "p b").textContent).toBe("case");
    expect(fold.querySelector("p br")).not.toBeNull();
    expect(find(fold, "p code").textContent).toBe("<input> & **text**");
    expect(find(fold, "pre code").textContent).toBe("<!-- example -->");
  });

  it("shows HTML and Markdown pictures in discussion and keeps a link if loading fails", async () => {
    const { host } = await mountApp(PATH, {
      api: base({
        getPullRequest: detail({
          comments: [comment(`![Diagram](${image})`)],
          reviews: [
            {
              author: "octocat",
              state: "commented",
              body: `<img src='${dark}' alt='Review'>`,
              submitted_at: 1,
            },
          ],
        }),
      }),
    });
    await until(() => text(preview(host)).includes("The body."));
    const card = preview(host);
    expect(find<HTMLAnchorElement>(card, `a:has(img[alt="Review"])`).href).toBe(dark);
    const diagram = find<HTMLImageElement>(card, 'img[alt="Diagram"]');
    expect(diagram.src).toBe(image);
    expect(diagram.closest("a")?.href).toBe(image);
    diagram.dispatchEvent(new Event("error"));
    await until(() => text(card).includes("Image: Diagram"));
    expect(find(card, `a[href="${image}"]`).textContent).toBe("Image: Diagram");
  });

  it("only loads GitHub images from exact HTTPS origins", async () => {
    const sources = [
      "https://user-images.githubusercontent.com/42/example.png",
      "https://private-user-images.githubusercontent.com/42/diagram.png?jwt=example",
      "https://raw.githubusercontent.com/acme/web/main/shot.png",
    ];
    const body = [
      ...sources.map((src) => `![Diagram](${src})`),
      "![fake](https://raw.githubusercontent.com.example.org/main.png)",
      "![fake](https://raw.githubusercontent.com@other.example.org/main.png)",
      "![fake](https://raw.githubusercontent.com:8443/main.png)",
      "![fake](http://user-images.githubusercontent.com/42/main.png)",
      "![fake](https://example.githubusercontent.com/main.png)",
      "Outside.",
    ].join("\n");
    const { host } = await mountApp(PATH, { api: base({ getPullRequest: detail({ body }) }) });
    await until(() => text(preview(host)).includes("Outside."));
    expect([...preview(host).querySelectorAll("img")].map((img) => img.src)).toEqual(sources);
  });

  it("keeps image syntax literal inside code and ignores untrusted elements and attributes", async () => {
    const sample = `<img src="${image}">`;
    const body = [
      `\`${sample}\``,
      `\`\`Example with \` and ${sample}\`\``,
      "~~~",
      `![example](${image})`,
      "~~~",
      '<iframe src="https://example.com"></iframe><svg onload="bad()"></svg>',
      `<a href="javascript:bad()"><picture><source media="(prefers-color-scheme: dark)" srcset="${dark} 1x, https://example.com/track 2x"><img src="${image}" onerror="bad()" style="display:none" alt="Good"></picture></a>`,
      `![fake](${image.replace(".com", ".com.example.com")})`,
      `![port](${image.replace(".com", ".com:8443")})`,
      `![http](${image.replace("https:", "http:")})`,
      '<img src="https://github.com/user-attachments/assets/not-an-id">',
      '<img src="https://github.com/logout">',
      '<img src="data:image/png;base64,abc">',
    ].join("\n");
    const { host } = await mountApp(PATH, { api: base({ getPullRequest: detail({ body }) }) });
    await until(() => text(preview(host)).includes("example"));
    const card = preview(host);
    expect(find(card, "p code").textContent).toBe(sample);
    expect(card.querySelectorAll("p code")[1]?.textContent).toBe(`Example with \` and ${sample}`);
    expect(find(card, "pre code").textContent).toBe(`![example](${image})`);
    expect([...card.querySelectorAll("img")].map((img) => img.src)).toEqual([image]);
    expect(
      card.querySelector(
        'iframe, svg[onload], [onerror], img[style], [srcset], a[href^="javascript:"]',
      ),
    ).toBeNull();
  });

  it("does not turn a review's event handler or relative image URL into markup", async () => {
    const { host } = await mountApp(PATH, {
      api: base({
        getPullRequest: detail({
          reviews: [
            {
              author: "octocat",
              state: "commented",
              body: "<img src=x onerror=alert(1)> hi",
              submitted_at: 1,
            },
          ],
        }),
      }),
    });
    await until(() => preview(host).querySelector('section[aria-label="Reviews"]') !== null);
    expect(preview(host).querySelector("img")).toBeNull();
  });
});
