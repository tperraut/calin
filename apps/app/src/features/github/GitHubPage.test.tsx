import type { Api } from "@calin/client/api/http";
import { makeRepo, makeSession } from "@calin/client/testing/fixtures";
import {
  makeCiCheck,
  makeCiRun,
  makeLinkedSession,
  makePullDetail,
  makeWorkIssue,
  makeWorkPull,
} from "@calin/client/testing/work";
import { flush } from "solid-js";
import { beforeEach, describe, expect, it, onTestFinished, vi } from "vite-plus/test";
import { UI_KEY } from "../../app/ui";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle } from "../../test/render";
import { chooseSortBy, clickHeader, flipDirection } from "../../test/sorting";
import { RERUN_POLL_MS } from "./Preview";
import { REFRESH_MS } from "./work";

// Most tests here read whole lists: they start on All, as a user who chose it. The default,
// Mine, has its own test.
const ALL = { mine: false, picked: true };
const chooseAll = () =>
  localStorage.setItem(UI_KEY, JSON.stringify({ lists: { issues: ALL, pulls: ALL } }));
beforeEach(chooseAll);

const task = makeLinkedSession("s1", { title: "Export invoices as PDF" });
const sessions = () => [
  makeSession("s1", 1000, { title: "Export invoices as PDF", status: "waiting" }),
];

const pulls = () => [
  makeWorkPull("api", 412, { title: "Export invoices as PDF", state: "draft", sessions: [task] }),
  makeWorkPull("web", 77, {
    title: "Add the Export button",
    state: "draft",
    checks: "failing",
    sessions: [task],
  }),
  makeWorkPull("infra", 31, {
    title: "Move the config loader",
    checks: "pending",
    review: "approved",
  }),
  makeWorkPull("api", 9, { title: "A quiet one", checks: "none" }),
];

const issues = () => [
  makeWorkIssue("api", 401, { title: "Export invoices as PDF", labels: ["feature"] }, [task]),
  makeWorkIssue("infra", 33, { title: "Rotate the certificates", labels: ["chore"] }),
];

const lists = (): Partial<Api> => ({
  listWorkPullRequests: () => Promise.resolve({ items: pulls(), problems: [], updated_at: 1 }),
  listWorkIssues: () => Promise.resolve({ items: issues(), problems: [], updated_at: 1 }),
  listRepos: () => Promise.resolve([makeRepo("api"), makeRepo("web"), makeRepo("infra")]),
  getPullRequest: (repo, number) =>
    Promise.resolve(
      makePullDetail(
        // The server takes the catalog id or `owner/repo`.
        pulls().find(
          (one) => (one.repo_id === repo || one.repository === repo) && one.number === number,
        ) ?? pulls()[0],
        {
          checks: [makeCiCheck("lint"), makeCiCheck("e2e", "failure")],
        },
      ),
    ),
});

const text = (element: Element) => (element.textContent ?? "").replace(/\s+/g, " ").trim();
const rows = (host: HTMLElement) => [...host.querySelectorAll('[role="row"]')].slice(1);

describe("the pull requests table", () => {
  it("shows repo, title, state, CI, review, task and an honest empty deployed", async () => {
    const { host } = await mountApp("/github/pulls", { sessions: sessions(), api: lists() });
    await until(() => rows(host).length === 4 && text(host).includes("e2e"));
    const [first, second, third, fourth] = rows(host);
    expect(text(first)).toContain("api");
    expect(text(first)).toContain("Export invoices as PDF #412");
    expect(text(first)).toContain("Draft");
    expect(find(first, 'a[href^="/tasks/s1"]').textContent).toBe("Export invoices as PDF");
    // The CI cell is the mark alone, plus the failing check's name.
    expect(text(second)).toContain("❌e2e");
    expect(text(third)).toContain("⏳");
    expect(text(third)).toContain("Approved");
    expect(text(third)).toContain("No task");
    expect(text(fourth)).not.toMatch(/[✅❌⏳]/);
    // The server has no deployments: the cell says so instead of inventing a value.
    expect(text(first)).toContain("Deployments are not available yet");
    expect(text(first)).not.toMatch(/live|deployed to/i);
  });

  it("opens the preview from the title, in the address", async () => {
    const { host } = await mountApp("/github/pulls", { sessions: sessions(), api: lists() });
    await until(() => rows(host).length === 4);
    expect(find(rows(host)[0], 'a[href*="preview"]').getAttribute("href")).toBe(
      "/github/pulls?preview=acme%2Fapi%2F412",
    );
  });

  it("opens the pull request on GitHub from its row, with no preview", async () => {
    const { host } = await mountApp("/github/pulls", { sessions: sessions(), api: lists() });
    await until(() => rows(host).length === 4);
    const out = find(rows(host)[0], 'a[aria-label="Open #412 on GitHub"]');
    expect(out.getAttribute("href")).toBe("https://github.com/acme/api/pull/412");
    expect(out.getAttribute("target")).toBe("_blank");
    expect(out.getAttribute("rel")).toBe("noopener noreferrer");
  });

  it("counts both lists in the left panel", async () => {
    const { host } = await mountApp("/github/pulls", { sessions: sessions(), api: lists() });
    await until(() => text(find(host, 'nav[aria-label="Work"]')).includes("My issues2"));
    expect(text(find(host, 'nav[aria-label="Work"]'))).toContain("Pull requests4");
  });

  it("says why when GitHub cannot be read", async () => {
    const { host } = await mountApp("/github/pulls", {
      api: {
        ...lists(),
        listWorkPullRequests: () => Promise.reject(new Error("gh is not signed in")),
      },
    });
    await until(() => text(find(host, "main")).includes("gh is not signed in"));
  });
});

describe("how old the lists are", () => {
  it("takes the null the server sends for a field that is absent", async () => {
    // The generated types say `undefined`; the JSON says `null`.
    const absent = { github_limit: null, viewer: null, next_read_at: null } as unknown as object;
    const answer = { updated_at: Date.now(), ...absent };
    const problems = [{ repo_id: "web", name: "web", problem: "HTTP 502", kept_at: null as never }];
    const { host } = await mountApp("/github/pulls", {
      api: {
        ...lists(),
        listWorkPullRequests: () => Promise.resolve({ items: pulls(), problems, ...answer }),
        listWorkIssues: () => Promise.resolve({ items: issues(), problems: [], ...answer }),
      },
    });
    await until(() => rows(host).length === 4);
    const main = text(find(host, "main"));
    expect(main).toContain("Read from GitHub at ");
    expect(main).not.toContain("Next read");
    expect(main).not.toContain("showing what was read");
    const mine = [...host.querySelectorAll("button")].find((one) => text(one) === "Mine");
    expect(mine?.disabled).toBe(true);
  });

  it("says it for the list on screen, and keeps the rows when a refresh fails", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    onTestFinished(() => void vi.useRealTimers());
    const next = Date.now() + 5 * 60_000;
    let fails = false;
    const { host } = await mountApp("/github/pulls", {
      api: {
        ...lists(),
        listWorkPullRequests: () =>
          fails
            ? Promise.reject(new Error("no answer"))
            : Promise.resolve({
                items: pulls(),
                problems: [],
                updated_at: Date.now(),
                next_read_at: next,
              }),
      },
    });
    const main = () => text(find(host, "main"));
    await until(() => rows(host).length === 4);
    expect(main()).toMatch(/Read from GitHub at .+ Next read at /);
    expect(main()).not.toContain("could not be refreshed");
    fails = true;
    vi.advanceTimersByTime(REFRESH_MS);
    await until(() => main().includes("The lists could not be refreshed: no answer"));
    expect(rows(host).length).toBe(4);
  });
});

describe("the issues table", () => {
  it("starts a task from the issue by passing its link in the new-task address", async () => {
    const { host } = await mountApp("/github/issues", { sessions: sessions(), api: lists() });
    await until(() => rows(host).length === 2);
    const [withTask, without] = rows(host);
    // No Action column: the New task icon opens the row, before the repo's name.
    expect(find(host, '[role="table"]').querySelector('[data-column="Action"]')).toBeNull();
    const first = without.querySelector('[role="cell"]')!;
    const start = find(first, 'a[href^="/new"]');
    const name = find(first, '[title="infra"]');
    expect(start.compareDocumentPosition(name) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(start.getAttribute("aria-label")).toBe("Start a task from this issue");
    expect(find(start, "[data-icon]").dataset.icon).toBe("newTask");
    expect(first.textContent).toContain("infra");
    const address = new URL(start.getAttribute("href") ?? "", "http://calin.test");
    expect(address.searchParams.get("text")).toBe("https://github.com/acme/infra/issues/33\n");
    expect(find(withTask, 'a[href^="/new"]').getAttribute("aria-label")).toBe(
      "New task from this issue",
    );
  });

  it("names the pull requests and the task that share a task with the issue", async () => {
    const { host } = await mountApp("/github/issues", { sessions: sessions(), api: lists() });
    await until(() => rows(host).length === 2);
    const first = text(rows(host)[0]);
    expect(first).toContain("api #412Draft");
    expect(first).toContain("web #77Draft❌");
    expect(first).toContain("Export invoices as PDF");
    expect(first).toContain("Question");
    expect(text(rows(host)[1])).toContain("No pull request");
  });

  it("also names the pull requests that refer to the issue, once each", async () => {
    const referring = [
      ...pulls(),
      makeWorkPull("web", 90, { issues: [{ repository: "acme/infra", number: 33 }] }),
      // Shares the task and refers to the issue: one line.
      makeWorkPull("api", 413, {
        sessions: [task],
        issues: [{ repository: "acme/api", number: 401 }],
      }),
    ];
    const api = {
      ...lists(),
      listWorkPullRequests: () =>
        Promise.resolve({ items: referring, problems: [], updated_at: 1 }),
    };
    const { host } = await mountApp("/github/issues", { sessions: sessions(), api });
    await until(() => rows(host).length === 2);
    expect(text(rows(host)[1])).toContain("web #90");
    expect(text(rows(host)[1])).not.toContain("No pull request");
    expect(text(rows(host)[0]).match(/api #413/g)).toHaveLength(1);
  });
});

describe("the Issue column of the pull requests table", () => {
  const referring = () => [
    makeWorkPull("api", 412, {
      issues: [
        { repository: "acme/api", number: 401 },
        { repository: "acme/core", number: 9737 },
      ],
    }),
    makeWorkPull("web", 77),
    makeWorkPull("infra", 31, { issues: [{ repository: "acme/infra", number: 12 }] }),
  ];
  const api = (): Partial<Api> => ({
    ...lists(),
    listWorkPullRequests: () =>
      Promise.resolve({ items: referring(), problems: [], updated_at: 1 }),
  });

  it("follows the pull request column, with each issue as a link to its preview", async () => {
    const { host } = await mountApp("/github/pulls", { api: api() });
    await until(() => rows(host).length === 3);
    const heads = [...host.querySelectorAll('[role="columnheader"]')].map(text);
    expect(heads.indexOf("Issue")).toBe(heads.indexOf("Pull request") + 1);
    const [first, second, third] = rows(host);
    expect(text(first)).toContain("#401core#9737");
    expect(
      [...first.querySelectorAll('a[href*="list=issues"], a[href^="/github/issues"]')].map((a) =>
        a.getAttribute("href"),
      ),
    ).toEqual([
      "/github/issues?preview=acme%2Fapi%2F401",
      "/github/issues?preview=acme%2Fcore%2F9737",
    ]);
    expect(text(second)).toContain("None");
    expect(text(third)).toContain("#12");
  });

  it("sorts by the first issue number", async () => {
    const { host } = await mountApp("/github/pulls", { api: api() });
    await until(() => rows(host).length === 3);
    await clickHeader(host, "Issue");
    await until(() => text(rows(host)[0]).includes("#12"));
    expect(text(rows(host)[1])).toContain("#401");
  });
});

describe("the preview", () => {
  const detail = (extra: Partial<Api> = {}): Partial<Api> => ({
    ...lists(),
    listWorkRuns: () =>
      Promise.resolve({
        items: [makeCiRun("web", 55, { branch: "fix/77" })],
        problems: [],
        updated_at: 1,
      }),
    ...extra,
  });

  it("draws the description and the comments as Markdown, as GitHub does, and never as HTML", async () => {
    const body = [
      "<!-- a template's hint, not shown -->",
      "## Why",
      "",
      "- [x] tested",
      "- [ ] documented",
      "",
      "![a screenshot](https://example.com/shot.png)",
      '<img width="300" alt="another" src="https://example.com/b.png">',
      "<script>window.hacked = true</script>",
    ].join("\n");
    const { host } = await mountApp("/github/pulls?preview=acme%2Fweb%2F77", {
      sessions: sessions(),
      api: detail({
        getPullRequest: () =>
          Promise.resolve(
            makePullDetail(pulls()[1], {
              body,
              comments: [
                { author: "reviewer", body: "**Must** fix `this`.", created_at: 1, url: null },
              ],
            }),
          ),
      }),
    });
    await until(() => text(host).includes("Must fix"));
    const preview = find(host, 'aside[aria-label="Preview"]');
    // A real heading, a task list, and a comment with its emphasis and code.
    expect(preview.querySelector("h3")?.textContent).toBe("Why");
    const ticks = [...preview.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')];
    expect(ticks.map((tick) => tick.checked)).toEqual([true, false]);
    expect(preview.querySelector("strong")?.textContent).toBe("Must");
    expect(preview.querySelector("code")?.textContent).toBe("this");
    // A template's comment is not shown; a picture is a link, never loaded from here.
    expect(text(preview)).not.toContain("a template's hint");
    expect(preview.querySelector("img")).toBeNull();
    const links = [...preview.querySelectorAll("a")].map((a) => [a.textContent, a.href]);
    expect(links).toContainEqual(["Image: a screenshot", "https://example.com/shot.png"]);
    expect(links).toContainEqual(["Image: another", "https://example.com/b.png"]);
    // Anything else that looks like HTML stays text.
    expect(preview.querySelector("script")).toBeNull();
    expect((window as unknown as { hacked?: boolean }).hacked).toBeUndefined();
  });

  it("shows a pull request with its body, checks, comments and a comment box", async () => {
    const { host } = await mountApp("/github/pulls?preview=acme%2Fweb%2F77", {
      sessions: sessions(),
      api: detail({
        getPullRequest: () =>
          Promise.resolve(
            makePullDetail(pulls()[1], {
              body: "Closes api#401.",
              comments: [{ author: "reviewer", body: "Must fix.", created_at: 1, url: null }],
              checks: [makeCiCheck("lint"), makeCiCheck("e2e", "failure")],
            }),
          ),
      }),
    });
    await until(
      () =>
        host.querySelector('aside[aria-label="Preview"]') !== null &&
        text(host).includes("Must fix."),
    );
    const preview = find(host, 'aside[aria-label="Preview"]');
    expect(text(preview)).toContain("Add the Export button #77");
    expect(text(preview)).toContain("Draft");
    expect(text(preview)).toContain("web");
    expect(text(preview)).toContain("Closes api#401.");
    expect(text(preview)).toContain("lint");
    expect(text(preview)).toContain("failed");
    expect(find(preview, 'a[href="/github/pulls"]').getAttribute("aria-label")).toBe("Close");
    expect(preview.querySelector('textarea[aria-label="Add a comment"]')).not.toBeNull();
    // A pull request has no "start a task" in its preview.
    expect(text(preview)).not.toContain("Start a task");
  });

  it("posts a comment as the user, then shows it", async () => {
    const comments: string[] = [];
    const commentWork = vi.fn<Api["commentWork"]>((_repo, _kind, _number, body) => {
      comments.push(body);
      return Promise.resolve({ author: "me", body, created_at: 1, url: null });
    });
    const { host } = await mountApp("/github/pulls?preview=acme%2Fweb%2F77", {
      api: detail({
        commentWork,
        getPullRequest: () =>
          Promise.resolve(
            makePullDetail(pulls()[1], {
              comments: comments.map((body) => ({ author: "me", body, created_at: 1, url: null })),
            }),
          ),
      }),
    });
    await until(() => host.querySelector('textarea[aria-label="Add a comment"]') !== null);
    const box = find<HTMLTextAreaElement>(host, 'textarea[aria-label="Add a comment"]');
    const post = [...host.querySelectorAll("button")].find(
      (one) => one.textContent === "Comment",
    ) as HTMLButtonElement;
    expect(post.disabled).toBe(true);
    box.value = "Looks good";
    box.dispatchEvent(new Event("input", { bubbles: true }));
    flush();
    post.click();
    await until(() => text(find(host, 'aside[aria-label="Preview"]')).includes("me · "));
    expect(commentWork).toHaveBeenCalledWith("web", "pull_request", 77, "Looks good");
    expect(box.value).toBe("");
  });

  it("starts a task from an issue, and comments on it as an issue", async () => {
    const commentWork = vi
      .fn<Api["commentWork"]>()
      .mockResolvedValue({ author: "me", body: "x", created_at: 1, url: null });
    const { host } = await mountApp("/github/issues?preview=acme%2Finfra%2F33", {
      api: detail({
        commentWork,
        getIssue: (_repo, number) =>
          Promise.resolve({ issue: issues()[1].issue, body: `Body of ${number}`, comments: [] }),
      }),
    });
    await until(() => text(host).includes("Body of 33"));
    const start = find(host, 'aside[aria-label="Preview"] a[href^="/new"]');
    expect(start.textContent).toBe("Start a task from this issue");
    expect(
      new URL(start.getAttribute("href") ?? "", "http://calin.test").searchParams.get("text"),
    ).toBe("https://github.com/acme/infra/issues/33\n");
    const box = find<HTMLTextAreaElement>(host, 'textarea[aria-label="Add a comment"]');
    box.value = "On it";
    box.dispatchEvent(new Event("input", { bubbles: true }));
    flush();
    // The comment button is the preview's one green button, as GitHub's.
    find<HTMLButtonElement>(host, "button.bg-gh-button-primary").click();
    await until(() => commentWork.mock.calls.length === 1);
    expect(commentWork).toHaveBeenCalledWith("infra", "issue", 33, "On it");
  });

  it("re-runs the failed runs, greys the button until the checks change, then offers it again", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    const rerunFailed = vi.fn<Api["rerunFailed"]>().mockResolvedValue();
    let checks = [makeCiCheck("lint"), makeCiCheck("e2e", "failure")];
    const { host } = await mountApp("/github/pulls?preview=acme%2Fweb%2F77", {
      api: detail({
        rerunFailed,
        getPullRequest: () => Promise.resolve(makePullDetail(pulls()[1], { checks })),
      }),
    });
    const button = () =>
      [...host.querySelectorAll<HTMLButtonElement>("aside button")].find((one) =>
        /Re-run/.test(one.textContent ?? ""),
      );
    await until(() => button() !== undefined);
    expect(button()?.textContent).toBe("Re-run CI");
    button()?.click();
    await until(() => button()?.textContent === "Re-run asked");
    expect(rerunFailed).toHaveBeenCalledWith("web", 55);
    expect(button()?.disabled).toBe(true);
    // Nothing changed yet: still waiting.
    vi.advanceTimersByTime(RERUN_POLL_MS);
    await settle();
    expect(button()?.textContent).toBe("Re-run asked");
    // The checks change: the wait is over.
    checks = [makeCiCheck("lint"), makeCiCheck("e2e", "in_progress")];
    vi.advanceTimersByTime(RERUN_POLL_MS);
    await until(() => button() === undefined || button()?.textContent === "Re-run CI");
    vi.useRealTimers();
  });

  it("offers Re-run CI again when the failed run is running again, though its checks are not listed anew", async () => {
    vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
    let runs = [makeCiRun("web", 55, { branch: "fix/77" })];
    const { host } = await mountApp("/github/pulls?preview=acme%2Fweb%2F77", {
      api: detail({
        rerunFailed: () => Promise.resolve(),
        listWorkRuns: () => Promise.resolve({ items: runs, problems: [], updated_at: 1 }),
      }),
    });
    const button = () =>
      [...host.querySelectorAll<HTMLButtonElement>("aside button")].find((one) =>
        /Re-run/.test(one.textContent ?? ""),
      );
    await until(() => button()?.textContent === "Re-run CI");
    button()?.click();
    await until(() => button()?.textContent === "Re-run asked");
    vi.advanceTimersByTime(RERUN_POLL_MS);
    await settle();
    expect(button()?.textContent).toBe("Re-run asked");
    runs = [makeCiRun("web", 55, { branch: "fix/77", state: "in_progress" })];
    vi.advanceTimersByTime(RERUN_POLL_MS);
    await until(() => button()?.textContent === "Re-run CI");
    vi.useRealTimers();
  });

  it.each([
    ["desk", undefined],
    ["phone", PHONE],
  ])(
    "sends the failing CI to an agent and links to the task that got it (%s)",
    async (_, width) => {
      const sendFailingCi = vi.fn(() =>
        Promise.resolve({ session_id: "s1", started: false, run_id: 5 }),
      );
      const { host } = await mountApp("/github/pulls?preview=acme%2Fweb%2F77", {
        sessions: sessions(),
        api: { ...lists(), sendFailingCi },
        width,
      });
      const send = () =>
        [...host.querySelectorAll<HTMLButtonElement>("aside button")].find(
          (one) => one.textContent === "Send the failing CI to an agent",
        );
      await until(() => send() !== undefined);
      send()!.click();
      await until(() => host.querySelector('aside [role="status"]') !== null);
      expect(sendFailingCi).toHaveBeenCalledWith("web", 77, {});
      const said = find(host, 'aside [role="status"]');
      expect(text(said)).toBe("Sent to “Export invoices as PDF”");
      expect(find<HTMLAnchorElement>(said, "a").getAttribute("href")).toBe("/tasks/s1");
    },
  );

  it("says a new task was started for the CI, and why a send was refused", async () => {
    let answer: Promise<{ session_id: string; started: boolean; run_id: number }> = Promise.reject(
      new Error("no run of the branch failed"),
    );
    answer.catch(() => undefined);
    const { host } = await mountApp("/github/pulls?preview=acme%2Fweb%2F77", {
      sessions: sessions(),
      api: { ...lists(), sendFailingCi: () => answer },
    });
    const send = () =>
      [...host.querySelectorAll<HTMLButtonElement>("aside button")].find(
        (one) => one.textContent === "Send the failing CI to an agent",
      );
    await until(() => send() !== undefined);
    send()!.click();
    await until(() => text(host).includes("Not sent: no run of the branch failed"));
    answer = Promise.resolve({ session_id: "s9", started: true, run_id: 5 });
    send()!.click();
    await until(() => host.querySelector('aside [role="status"]') !== null);
    expect(text(find(host, 'aside [role="status"]'))).toBe(
      "Started a new task to fix it: the task",
    );
  });

  it("offers no CI to send when the pull request's CI does not fail", async () => {
    const { host } = await mountApp("/github/pulls?preview=acme%2Fapi%2F412", { api: lists() });
    await until(() => text(host).includes("Checks"));
    expect(text(host)).not.toContain("Send the failing CI");
  });

  it("says the preview is gone when the address names nothing", async () => {
    const { host } = await mountApp("/github/pulls?preview=nonsense", { api: lists() });
    await until(() => text(host).includes("Nothing to preview."));
  });

  it("is only for issues and pull requests: Deployments ignores it", async () => {
    const { host } = await mountApp("/github/deployments?preview=acme%2Fapi%2F1", { api: lists() });
    await settle();
    expect(host.querySelector('aside[aria-label="Preview"]')).toBeNull();
  });
});

describe("deployments", () => {
  it("says it is not available yet, what will be shown, and shows no row", async () => {
    const { host } = await mountApp("/github/deployments", { api: lists() });
    const main = find(host, "main");
    expect(text(main)).toContain("Deployments are not available yet");
    expect(text(main)).toContain("The deployments of a task, in order");
    expect(text(main)).toContain("The last merges, with their branches");
    expect(main.querySelector('[role="row"]')).toBeNull();
  });
});

describe("on a phone", () => {
  it("shows two foldable sections of cards and no table", async () => {
    const { host } = await mountApp("/github/pulls", {
      sessions: sessions(),
      api: lists(),
      width: PHONE,
    });
    await until(
      () =>
        host.querySelector('section[aria-label="My issues"]') !== null &&
        text(host).includes("Rotate the certificates"),
    );
    expect(host.querySelector('[role="table"]')).toBeNull();
    const pullsSection = find(host, 'section[aria-label="Pull requests"]');
    expect(text(pullsSection)).toContain("Add the Export button");
    expect(text(pullsSection)).toContain("❌ CI");
    find(pullsSection, "button[aria-expanded]").click();
    flush();
    expect(text(find(host, 'section[aria-label="Pull requests"]'))).not.toContain(
      "Add the Export button",
    );
    expect(text(find(host, 'section[aria-label="My issues"]'))).toContain(
      "Rotate the certificates",
    );
  });

  it("shows the preview as a whole page, with the checks and the comment box", async () => {
    const { host } = await mountApp("/github/pulls?preview=acme%2Fweb%2F77", {
      api: lists(),
      width: PHONE,
    });
    await until(() => text(host).includes("e2e"));
    expect(host.querySelector('section[aria-label="Pull requests"]')).toBeNull();
    expect(host.querySelector('textarea[aria-label="Add a comment"]')).not.toBeNull();
    expect(text(find(host, "main"))).toContain("Re-run CI");
  });
});

describe("filtering and sorting the tables", () => {
  const DAY = 86_400_000;
  const mixed = (): Partial<Api> => ({
    ...lists(),
    listWorkIssues: () =>
      Promise.resolve({
        viewer: "me",
        problems: [],
        updated_at: 1,
        items: [
          makeWorkIssue("api", 1, { title: "Mine by author", author: "me", created_at: 10 * DAY }),
          makeWorkIssue("api", 2, {
            title: "Mine by assignment",
            author: "other",
            assignees: ["me"],
            labels: ["feature"],
            created_at: 30 * DAY,
            updated_at: 5 * DAY,
          }),
          makeWorkIssue("api", 3, { title: "Not mine", author: "other", created_at: 20 * DAY }),
        ],
      }),
    listWorkPullRequests: () =>
      Promise.resolve({
        viewer: "me",
        problems: [],
        updated_at: 1,
        items: [
          makeWorkPull("api", 7, { title: "Old pull", author: "me", created_at: 1 * DAY }),
          makeWorkPull("api", 8, {
            title: "New pull",
            author: "other",
            assignees: ["me"],
            labels: ["bug"],
            created_at: 9 * DAY,
          }),
          makeWorkPull("api", 9, { title: "Stranger pull", author: "other", created_at: 5 * DAY }),
        ],
      }),
  });
  const titles = (host: HTMLElement) => rows(host).map((row) => text(row));
  const press = async (host: HTMLElement, group: string, name: string) => {
    const button = [
      ...find(host, `[role="group"][aria-label="${group}"]`).querySelectorAll("button"),
    ].find((one) => one.textContent === name);
    button?.click();
    await settle();
  };

  it("shows a created and an updated date in both tables", async () => {
    const issuesPage = await mountApp("/github/issues", { api: mixed() });
    await until(() => rows(issuesPage.host).length === 3);
    const head = text(find(issuesPage.host, '[role="row"]'));
    expect(head).toContain("Created");
    expect(head).toContain("Updated");
    expect(text(rows(issuesPage.host)[0])).toContain("1970-01-31");
    expect(text(rows(issuesPage.host)[0])).toContain("1970-01-06");
    const pullsPage = await mountApp("/github/pulls", { api: mixed() });
    await until(() => rows(pullsPage.host).length === 3);
    expect(text(find(pullsPage.host, '[role="row"]'))).toContain("Created");
    expect(text(rows(pullsPage.host)[0])).toContain("1970-01-02");
  });

  it("opens on Mine by default, for issues and for pull requests", async () => {
    localStorage.clear();
    const { host } = await mountApp("/github/issues", { api: mixed() });
    await until(() => rows(host).length === 2);
    expect(titles(host).join()).not.toContain("Not mine");
    const chosen = () =>
      find(host, '[role="group"][aria-label="Show"] button[aria-pressed="true"]').textContent;
    expect(chosen()).toBe("Mine");
    // A choice an older build kept without being asked is not a choice.
    localStorage.setItem(UI_KEY, JSON.stringify({ lists: { issues: { mine: false } } }));
    const again = await mountApp("/github/issues", { api: mixed() });
    await until(() => again.host.querySelectorAll('[role="row"]').length > 0);
    expect(
      find(again.host, '[role="group"][aria-label="Show"] button[aria-pressed="true"]').textContent,
    ).toBe("Mine");
  });

  it("keeps only my issues, assigned to me or written by me", async () => {
    const { host } = await mountApp("/github/issues", { api: mixed() });
    await until(() => rows(host).length === 3);
    await press(host, "Show", "Mine");
    expect(rows(host).length).toBe(2);
    expect(titles(host).join()).not.toContain("Not mine");
    await press(host, "Show", "All");
    expect(rows(host).length).toBe(3);
  });

  const header = (host: HTMLElement, name: string) =>
    [...host.querySelectorAll<HTMLElement>('[role="columnheader"]')].find((one) =>
      one.textContent.startsWith(name),
    )!;
  const sortBy = async (host: HTMLElement, name: string) => {
    header(host, name).querySelector("button")?.click();
    await settle();
  };

  it("narrows by All or Mine only: no label and no sort buttons", async () => {
    const { host } = await mountApp("/github/pulls", { api: mixed() });
    await until(() => rows(host).length === 3);
    const groups = [...host.querySelectorAll('[role="group"]')].map((one) =>
      one.getAttribute("aria-label"),
    );
    expect(groups).toContain("Show");
    expect(groups).not.toContain("Label");
    expect(groups).not.toContain("Sort");
    await press(host, "Show", "Mine");
    expect(titles(host).join()).not.toContain("Stranger pull");
    expect(rows(host).length).toBe(2);
  });

  it("sorts by a column from its header: ascending, descending, then the first order", async () => {
    const { host } = await mountApp("/github/issues", { api: mixed() });
    await until(() => rows(host).length === 3);
    const order = () =>
      titles(host).map((row) =>
        ["by author", "Not mine", "by assignment"].findIndex((part) => row.includes(part)),
      );
    const first = order();
    expect(header(host, "Created").getAttribute("aria-sort")).toBe("none");
    await sortBy(host, "Created");
    expect(order()).toEqual([0, 1, 2]);
    expect(header(host, "Created").getAttribute("aria-sort")).toBe("ascending");
    await sortBy(host, "Created");
    expect(order()).toEqual([2, 1, 0]);
    expect(header(host, "Created").getAttribute("aria-sort")).toBe("descending");
    await sortBy(host, "Created");
    expect(order()).toEqual(first);
    // Text sorts too, and the header of another column takes the order over.
    await sortBy(host, "Issue");
    expect(order()).toEqual([2, 0, 1]);
    expect(header(host, "Created").getAttribute("aria-sort")).toBe("none");
  });

  it("sorts the cards on a phone from Sort by, and its direction button flips the order", async () => {
    const { host } = await mountApp("/github/pulls", { api: mixed(), width: PHONE });
    const cards = () =>
      host.querySelectorAll("section[aria-label='Pull requests'] a.items-baseline");
    await until(() => cards().length === 3);
    const order = () => [...cards()].map((link) => text(link));
    const original = order();
    expect(host.querySelector('[role="columnheader"]')).toBeNull();
    const direction = () => find(host, 'button[aria-label^="Direction"]');
    expect(direction().hasAttribute("disabled")).toBe(true);
    await chooseSortBy(host, "Pull request");
    expect(order().map((one) => one.replace(/^.*?(New|Old|Stranger).*$/, "$1"))).toEqual([
      "New",
      "Old",
      "Stranger",
    ]);
    expect(direction().getAttribute("aria-label")).toBe("Direction: ascending");
    expect(direction().textContent).toBe("↑");
    await flipDirection(host);
    expect(order().map((one) => one.replace(/^.*?(New|Old|Stranger).*$/, "$1"))).toEqual([
      "Stranger",
      "Old",
      "New",
    ]);
    expect(direction().textContent).toBe("↓");
    await chooseSortBy(host, "Default order");
    expect(order()).toEqual(original);
    expect(direction().hasAttribute("disabled")).toBe(true);
  });

  it("sorts the pull requests the same way", async () => {
    const { host } = await mountApp("/github/pulls", { api: mixed() });
    await until(() => rows(host).length === 3);
    await sortBy(host, "Pull request");
    expect(titles(host)[0]).toContain("New pull");
    expect(titles(host)[2]).toContain("Stranger pull");
  });

  it("keeps the choice when the page is left and opened again", async () => {
    const { host } = await mountApp("/github/issues", { api: mixed() });
    await until(() => rows(host).length === 3);
    await press(host, "Show", "Mine");
    await sortBy(host, "Created");
    const again = await mountApp("/github/issues", { api: mixed() });
    await until(() => rows(again.host).length === 2);
    expect(titles(again.host)[0]).toContain("Mine by author");
  });

  it("resizes a column from its header border and keeps it when the page is opened again", async () => {
    const { host } = await mountApp("/github/issues", { api: mixed() });
    await until(() => rows(host).length === 3);
    const table = find(host, '[role="table"]');
    const columns = () => (table.style.getPropertyValue("--grid-columns") as string).split(" ");
    // A track is the column's width (64) plus the cell padding on both sides (24).
    expect(columns()[2]).toBe("88px");
    const state = find(table, '[role="separator"][aria-label="Resize State and Label"]');
    expect(state.getAttribute("aria-valuenow")).toBe("64");
    // The border after State sizes State: to the right, it widens.
    state.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true }));
    flush();
    expect(columns()[2]).toBe("104px");
    // The table is the same element: a drag in progress is never cut by a rebuild.
    expect(table.isConnected).toBe(true);
    const again = await mountApp("/github/issues", { api: mixed() });
    await until(() => rows(again.host).length === 3);
    expect(
      find(again.host, '[role="table"]').style.getPropertyValue("--grid-columns").split(" ")[2],
    ).toBe("104px");
    // A double click on the border brings the first width back.
    find(again.host, '[role="separator"][aria-label="Resize State and Label"]').dispatchEvent(
      new MouseEvent("dblclick", { bubbles: true }),
    );
    flush();
    expect(
      find(again.host, '[role="table"]').style.getPropertyValue("--grid-columns").split(" ")[2],
    ).toBe("88px");
  });

  it("sizes the wide title column from its own right border, not the column after it", async () => {
    const { host } = await mountApp("/github/issues", { api: mixed() });
    await until(() => rows(host).length === 3);
    const table = find(host, '[role="table"]');
    const columns = () => (table.style.getPropertyValue("--grid-columns") as string).split(" ");
    const before = columns();
    // Issue takes the rest of the row until it is sized.
    expect(before[1]).toContain("1fr");
    const border = find(table, '[role="separator"][aria-label="Resize Issue and State"]');
    // The test page has no layout: the column measures 0 on screen, so its width starts at the
    // smallest one (32), and one step to the right is 16 px more.
    border.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true }));
    flush();
    expect(columns()[1]).toBe("72px");
    // State, after the border, keeps its width; the last column takes the rest of the row.
    expect(columns()[2]).toBe(before[2]);
    expect(columns().at(-1)).toContain("1fr");
    expect(columns().slice(2, -1)).toEqual(before.slice(2, -1));
    // A double click gives the column the rest of the row again.
    border.dispatchEvent(new MouseEvent("dblclick", { bubbles: true }));
    flush();
    expect(columns()).toEqual(before);
  });

  it("sizes the column on the left of a border, the others only move, with no sort", async () => {
    const { host } = await mountApp("/github/issues", { api: mixed() });
    await until(() => rows(host).length === 3);
    const table = find(host, '[role="table"]');
    const columns = () => (table.style.getPropertyValue("--grid-columns") as string).split(" ");
    const before = columns();
    // State (64) and Label (96).
    const border = find(table, '[role="separator"][aria-label="Resize State and Label"]');
    const at = (type: string, clientX: number) =>
      border.dispatchEvent(new MouseEvent(type, { clientX, button: 0, bubbles: true }));
    at("pointerdown", 500);
    at("pointermove", 520);
    flush();
    expect(columns().slice(2, 4)).toEqual(["108px", "120px"]);
    // State goes on with the pointer; Label and the columns after it keep their widths.
    at("pointermove", 900);
    flush();
    expect(columns().slice(2, 4)).toEqual(["488px", "120px"]);
    expect(columns().slice(3)).toEqual(before.slice(3));
    at("pointerup", 900);
    expect(table.querySelector('[aria-sort="ascending"], [aria-sort="descending"]')).toBeNull();
  });

  it("has a separator between every two columns, and none after the last", async () => {
    const { host } = await mountApp("/github/issues", { api: mixed() });
    await until(() => rows(host).length === 3);
    const names = [...host.querySelectorAll('[role="separator"]')]
      .map((one) => one.getAttribute("aria-label"))
      .filter((label) => label?.startsWith("Resize "));
    expect(names).toEqual([
      "Resize Repo and Issue",
      "Resize Issue and State",
      "Resize State and Label",
      "Resize Label and Created",
      "Resize Created and Updated",
      "Resize Updated and Pull requests",
      "Resize Pull requests and Task",
    ]);
  });

  it("stripes every second row, and a click on a separator does not sort", async () => {
    const { host } = await mountApp("/github/issues", { api: mixed() });
    await until(() => rows(host).length === 3);
    const body = find(host, '[role="rowgroup"]');
    expect(body.className).toContain("nth-of-type(even)]:bg-stripe");
    expect([...body.children].filter((one) => one.getAttribute("role") === "row")).toHaveLength(3);
    find(host, '[role="separator"][aria-label="Resize Repo and Issue"]').click();
    flush();
    expect(host.querySelector('[aria-sort="ascending"], [aria-sort="descending"]')).toBeNull();
  });

  it("says so when nothing matches, and offers no Mine without a known viewer", async () => {
    const { host } = await mountApp("/github/issues", {
      api: {
        ...mixed(),
        listWorkPullRequests: () => Promise.resolve({ items: [], problems: [], updated_at: 1 }),
        listWorkIssues: () =>
          Promise.resolve({
            problems: [],
            updated_at: 1,
            items: [makeWorkIssue("api", 3, { title: "Not mine", author: "other" })],
          }),
      },
    });
    await until(() => rows(host).length === 1);
    const mine = [
      ...find(host, '[role="group"][aria-label="Show"]').querySelectorAll("button"),
    ].find((one) => one.textContent === "Mine");
    expect(mine?.disabled).toBe(true);
  });

  it("shows the same controls above the cards on a phone", async () => {
    const { host } = await mountApp("/github/pulls", { api: mixed(), width: PHONE });
    await until(() => text(host).includes("New pull"));
    await press(host, "Show", "Mine");
    expect(text(host)).toContain("New pull");
    expect(text(host)).not.toContain("Stranger pull");
  });
});

describe("the Status, Sprint and Priority columns", () => {
  const withFields = (extra: Partial<Awaited<ReturnType<Api["listWorkIssues"]>>> = {}) => {
    const sprint = (title: string, start_date: string) => ({ title, start_date });
    return {
      problems: [],
      updated_at: 1,
      project_fields: true,
      items: [
        makeWorkIssue("api", 1, { title: "Early sprint, low" }),
        makeWorkIssue("api", 2, { title: "No fields" }),
        makeWorkIssue("api", 3, { title: "Late sprint, urgent" }),
      ].map((item, at) => ({
        ...item,
        // Titles that sort the other way round than their dates, so a sort by title shows.
        ...(at === 0
          ? {
              sprint: sprint("Sprint B", "2026-12-07"),
              priority: { name: "Low", rank: 2, color: "green" as const },
              status: { name: "In progress", rank: 1, color: "yellow" as const },
            }
          : at === 2
            ? {
                sprint: sprint("Sprint A", "2026-12-21"),
                priority: { name: "Urgent", rank: 0 },
                status: { name: "Backlog", rank: 0 },
              }
            : {}),
      })),
      ...extra,
    };
  };
  const api = (answer: ReturnType<typeof withFields>): Partial<Api> => ({
    ...lists(),
    listWorkIssues: () => Promise.resolve(answer),
  });
  const heads = (host: HTMLElement) =>
    [...host.querySelectorAll('[role="columnheader"]')].map((one) => text(one));
  const header = (host: HTMLElement, name: string) =>
    [...host.querySelectorAll<HTMLElement>('[role="columnheader"]')].find((one) =>
      one.textContent.startsWith(name),
    )!;
  const order = (host: HTMLElement) =>
    rows(host).map((row) => ["Early", "No fields", "Late"].findIndex((p) => text(row).includes(p)));
  const sortBy = async (host: HTMLElement, name: string) => {
    header(host, name).querySelector("button")?.click();
    await settle();
  };

  const cells = (row: Element) => [...row.querySelectorAll('[role="cell"]')];

  it("puts Priority second, Status and Sprint after Task, with their values", async () => {
    const { host } = await mountApp("/github/issues", { api: api(withFields()) });
    await until(() => rows(host).length === 3);
    const names = heads(host);
    expect(names.slice(0, 3)).toEqual(["Repo", "Priority", "Issue"]);
    expect(names.slice(-3)).toEqual(["Task", "Status", "Sprint"]);
    // The issue's own State column stays where it was.
    expect(names).toContain("State");
    const values = (row: Element) => [1, -2, -1].map((at) => text(cells(row).at(at)!));
    expect(values(rows(host)[0])).toEqual(["Low", "In progress", "Sprint B"]);
    expect(values(rows(host)[1])).toEqual(["None", "None", "None"]);
    expect(values(rows(host)[2])).toEqual(["Urgent", "Backlog", "Sprint A"]);
  });

  it("shows Status and Priority as chips in GitHub's colours, and None as muted text", async () => {
    const { host } = await mountApp("/github/issues", { api: api(withFields()) });
    await until(() => rows(host).length === 3);
    const chip = (row: Element, at: number) => cells(row).at(at)!.querySelector("span")!;
    expect(chip(rows(host)[0], 1).style.color).toBe("var(--c-choice-green)");
    expect(chip(rows(host)[0], -2).style.color).toBe("var(--c-choice-yellow)");
    // A choice without a colour is the neutral chip: no colour of its own.
    expect(chip(rows(host)[2], 1).getAttribute("style")).toBeNull();
    expect(chip(rows(host)[2], 1).className).toContain("border");
    expect(chip(rows(host)[1], 1).className).not.toContain("border");
  });

  it("gives every header and body cell the same side padding as the first column", async () => {
    const { host } = await mountApp("/github/issues", { api: api(withFields()) });
    await until(() => rows(host).length === 3);
    const head = [...host.querySelectorAll('[role="row"] > [role="presentation"]')];
    expect(head.length).toBeGreaterThan(5);
    for (const one of head) expect(one.className).toContain("px-3");
    for (const row of rows(host))
      for (const cell of cells(row)) expect(cell.className).toContain("px-3");
    // The row itself has none, so the first column's margin is its cell's, as every column's.
    expect(rows(host)[0]!.className).not.toMatch(/(^| )px-3/);
  });

  it("show on a phone's cards too: the priority beside the state, the status under", async () => {
    const { host } = await mountApp("/github/issues", { api: api(withFields()), width: PHONE });
    await until(() => text(host).includes("Early sprint, low"));
    expect(text(host)).toContain("OpenLowbug");
    expect(text(host)).toContain("In progressSprint B");
    expect(text(host)).toContain("No statusNo sprint");
  });

  it("are not there without a project, or when it could not be read", async () => {
    for (const answer of [
      withFields({ project_fields: undefined }),
      withFields({ project_fields: false }),
    ]) {
      const { host } = await mountApp("/github/issues", { api: api(answer) });
      await until(() => rows(host).length === 3);
      expect(heads(host)).not.toContain("Status");
      expect(heads(host)).not.toContain("Sprint");
      expect(heads(host)).not.toContain("Priority");
      expect(find(host, "main").querySelector('[role="alert"]')).toBeNull();
      expect(text(host)).not.toContain("are hidden");
    }
  });

  it("say why they are missing, in one muted line that is no alert", async () => {
    const cases = [
      {
        problem: {
          kind: "scope" as const,
          message: "the GitHub token cannot read projects",
          command: "gh auth refresh -s read:project",
        },
        words: [
          "Status, Sprint and Priority are hidden: the GitHub token cannot read projects.",
          "on the server's machine",
        ],
      },
      {
        problem: {
          kind: "not_found" as const,
          message: "the project `acme/1` was not found with this GitHub login",
        },
        words: [
          "Status, Sprint and Priority are hidden: the project `acme/1` was not found with this GitHub login.",
          "Check it in Settings, Behaviour.",
        ],
      },
    ];
    for (const { problem, words } of cases) {
      const answer = withFields({ project_fields: undefined, project_problem: problem });
      const { host } = await mountApp("/github/issues", { api: api(answer) });
      await until(() => rows(host).length === 3);
      expect(heads(host)).not.toContain("Status");
      const line = [...host.querySelectorAll("p")].find((one) => text(one).includes("are hidden"))!;
      for (const word of words) expect(text(line)).toContain(word);
      expect(line.getAttribute("role")).toBeNull();
      expect(find(host, "main").querySelector('[role="alert"]')).toBeNull();
      expect(line.className).toContain("text-muted");
      // The command is in the code font, with a button that copies it.
      expect(line.querySelector("code")?.textContent ?? "").toBe(problem.command ?? "");
      expect([...line.querySelectorAll("button")].some((one) => text(one) === "Copy command")).toBe(
        problem.command !== undefined,
      );
      expect(line.querySelector("a")?.getAttribute("href") ?? "").toBe(
        problem.kind === "not_found" ? "/settings/behaviour" : "",
      );
    }
  });

  it("sort by status in the board's order, the issues without one last", async () => {
    const { host } = await mountApp("/github/issues", { api: api(withFields()) });
    await until(() => rows(host).length === 3);
    await sortBy(host, "Status");
    expect(order(host)).toEqual([2, 0, 1]);
    await sortBy(host, "Status");
    expect(order(host)).toEqual([0, 2, 1]);
  });

  it("sort by start date and by the priority's place, the issues without a value last", async () => {
    const { host } = await mountApp("/github/issues", { api: api(withFields()) });
    await until(() => rows(host).length === 3);
    await sortBy(host, "Sprint");
    expect(order(host)).toEqual([0, 2, 1]);
    await sortBy(host, "Sprint");
    expect(order(host)).toEqual([2, 0, 1]);
    await sortBy(host, "Sprint");
    await sortBy(host, "Priority");
    expect(order(host)).toEqual([2, 0, 1]);
    await sortBy(host, "Priority");
    expect(order(host)).toEqual([0, 2, 1]);
  });

  it("sort by name when the server could not tell the order of the options", async () => {
    const answer = withFields();
    for (const item of answer.items) {
      if (item.priority !== undefined) item.priority = { name: item.priority.name };
    }
    const { host } = await mountApp("/github/issues", { api: api(answer) });
    await until(() => rows(host).length === 3);
    await sortBy(host, "Priority");
    expect(order(host)).toEqual([0, 2, 1]);
  });
});

describe("loading the issues", () => {
  const mine = () => [makeWorkIssue("api", 401, { title: "Assigned to me", assignees: ["me"] })];
  const everyone = () => [
    ...mine(),
    makeWorkIssue("infra", 33, { title: "Somebody else's", author: "other" }),
  ];
  const answer = (items: ReturnType<typeof mine>) => ({
    items,
    problems: [],
    updated_at: 1,
    viewer: "me",
  });
  const choose = async (host: HTMLElement, label: "Mine" | "All") => {
    [...find(host, '[role="group"][aria-label="Show"]').querySelectorAll("button")]
      .find((one) => one.textContent === label)
      ?.click();
    await settle();
  };

  it("reads only the viewer's issues in the Mine view, which is one cheap search", async () => {
    localStorage.removeItem(UI_KEY);
    const asked: unknown[] = [];
    const { host } = await mountApp("/github/issues", {
      api: {
        ...lists(),
        listWorkIssues: (query) => {
          asked.push(query);
          return Promise.resolve(answer(mine()));
        },
      },
    });
    await until(() => rows(host).length === 1);
    await settle();
    expect(text(rows(host)[0])).toContain("Assigned to me");
    expect(asked.length).toBeGreaterThan(0);
    expect(asked.every((query) => (query as { assignee?: string })?.assignee === "me")).toBe(true);
    expect(text(host)).not.toContain("Loading the others…");
  });

  it("reads every issue only when All is chosen, the viewer's rows staying meanwhile", async () => {
    localStorage.removeItem(UI_KEY);
    const asked: unknown[] = [];
    let release: (value: ReturnType<typeof answer>) => void = () => undefined;
    const { host } = await mountApp("/github/issues", {
      api: {
        ...lists(),
        listWorkIssues: (query) => {
          asked.push(query);
          return query?.assignee === "me"
            ? Promise.resolve(answer(mine()))
            : new Promise((resolve) => (release = resolve));
        },
      },
    });
    await until(() => rows(host).length === 1);
    expect(asked).toEqual([{ assignee: "me" }]);
    await choose(host, "All");
    await until(() => text(host).includes("Loading the others…"));
    expect(asked).toEqual([{ assignee: "me" }, undefined]);
    expect(rows(host).length).toBe(1);
    release(answer(everyone()));
    await until(() => rows(host).length === 2);
    expect(text(host)).not.toContain("Loading the others…");
    // Rows already shown are never covered by a loading note.
    expect(text(host)).not.toContain("Loading…");
  });

  it("says why when the first read fails and nothing is shown yet", async () => {
    localStorage.removeItem(UI_KEY);
    const { host } = await mountApp("/github/issues", {
      api: {
        ...lists(),
        listWorkIssues: () => Promise.reject(new Error("gh is slow")),
      },
    });
    await until(() => text(find(host, "main")).includes("gh is slow"));
  });

  it("keeps the viewer's rows when the full read fails", async () => {
    localStorage.removeItem(UI_KEY);
    const { host } = await mountApp("/github/issues", {
      api: {
        ...lists(),
        listWorkIssues: (query) =>
          query?.assignee === "me"
            ? Promise.resolve(answer(mine()))
            : Promise.reject(new Error("gh is slow")),
      },
    });
    await until(() => rows(host).length === 1);
    await choose(host, "All");
    await settle();
    expect(rows(host).length).toBe(1);
    expect(text(host)).not.toContain("Loading the others…");
  });
});

describe("GitHub's budget and the repos that could not be read", () => {
  const readAt = new Date(2026, 11, 8, 14, 5).getTime();
  const limit = {
    reached: true,
    resumes_at: new Date(2026, 11, 8, 15, 30).getTime(),
    remaining: 0,
    limit: 5000,
  };
  const mainOf = (host: HTMLElement) => find(host, "main");

  it("says a reached limit once, muted, with both times, and keeps the rows", async () => {
    const { host } = await mountApp("/github/issues", {
      api: {
        ...lists(),
        listWorkPullRequests: () =>
          Promise.resolve({
            items: pulls(),
            problems: [],
            updated_at: readAt,
            github_limit: limit,
          }),
        listWorkIssues: () =>
          Promise.resolve({
            items: issues(),
            problems: [],
            updated_at: readAt,
            github_limit: limit,
          }),
      },
    });
    await until(() => rows(host).length > 0);
    const lines = [...host.querySelectorAll("p")].filter((one) =>
      text(one).includes("hourly limit"),
    );
    expect(lines.length).toBe(1);
    expect(text(lines[0])).toMatch(
      /^GitHub's hourly limit is reached\. The lists show what was read at .+; reads resume at .+\.$/,
    );
    expect(lines[0].getAttribute("role")).toBeNull();
    expect(lines[0].className).toContain("text-muted");
    expect(lines[0].className).not.toContain("text-error");
    expect(mainOf(host).querySelector('[role="alert"]')).toBeNull();
    expect(rows(host).length).toBeGreaterThan(0);
  });

  it("groups the repos that failed alike into one line with their names in a fold", async () => {
    const reason = "GitHub could not be asked: `gh pr list` failed: HTTP 502";
    const names = Array.from({ length: 12 }, (_, index) => `repo${index}`);
    const { host } = await mountApp("/github/issues", {
      api: {
        ...lists(),
        listWorkPullRequests: () =>
          Promise.resolve({
            items: [],
            problems: names.map((name) => ({ repo_id: name, name, problem: reason })),
            updated_at: 1,
          }),
        listWorkIssues: () =>
          Promise.resolve({
            items: issues(),
            problems: [{ repo_id: "web", name: "web", problem: "no clone" }],
            updated_at: 1,
          }),
      },
    });
    await until(() => mainOf(host).querySelectorAll('[role="alert"]').length === 2);
    const [many, one] = [...mainOf(host).querySelectorAll('[role="alert"]')];
    expect(text(many.querySelector("summary")!)).toBe(`Could not read 12 repos: ${reason}`);
    expect(text(many.querySelector("details p")!)).toBe(names.join(", "));
    // A repo's own problem names it, once.
    expect(text(one)).toBe("web: no clone");
    expect(text(mainOf(host)).match(/web: web/)).toBeNull();
  });
});

describe("the preview panel", () => {
  const open = () =>
    mountApp("/github/pulls?preview=acme%2Fweb%2F77", { sessions: sessions(), api: lists() });
  const panel = (host: HTMLElement) => find<HTMLElement>(host, 'aside[aria-label="Preview"]');
  const press = (host: HTMLElement, key: string) => {
    find(host, '[role="separator"][aria-label="Preview panel"]').dispatchEvent(
      new KeyboardEvent("keydown", { key, bubbles: true }),
    );
    flush();
  };

  it("is resized from its left border, and the width is saved", async () => {
    const { host } = await open();
    await until(() => text(panel(host)).includes("#77"));
    expect(panel(host).style.width).toBe("480px");
    // The panel is on the right of the separator: a drag to the left grows it.
    press(host, "ArrowLeft");
    expect(panel(host).style.width).toBe("496px");
    expect(localStorage.getItem(UI_KEY)).toContain('"panels":{"preview":496}');
    find(host, '[role="separator"][aria-label="Preview panel"]').dispatchEvent(
      new MouseEvent("dblclick", { bubbles: true }),
    );
    flush();
    expect(panel(host).style.width).toBe("480px");
  });

  it("opens with the saved width", async () => {
    localStorage.setItem(UI_KEY, JSON.stringify({ panels: { preview: 640 } }));
    const { host } = await open();
    await until(() => text(panel(host)).includes("#77"));
    expect(panel(host).style.width).toBe("640px");
  });

  it("opens at full size in a dialog with the same item, and closing keeps the panel", async () => {
    const { host } = await open();
    await until(() => text(panel(host)).includes("#77"));
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    find(host, '[aria-label="Open at full size"]').click();
    await until(
      () => document.querySelector('[role="dialog"][aria-label="Pull request"]') !== null,
    );
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!;
    expect(new URLSearchParams(location.search).get("full")).toBe("1");
    await until(() => text(dialog).includes("#77"));
    // The user is on the GitHub page already, and the dialog has no button of its own to open it.
    expect(text(dialog)).not.toContain("Open in the GitHub page");
    expect(dialog.querySelector('[aria-label="Open at full size"]')).toBeNull();
    find<HTMLButtonElement>(dialog, 'button[aria-label="Close"]').click();
    await until(() => document.querySelector('[role="dialog"]') === null);
    expect(new URLSearchParams(location.search).get("preview")).toBe("acme/web/77");
    expect(new URLSearchParams(location.search).get("full")).toBeNull();
    expect(panel(host).textContent).toContain("#77");
  });

  it("closes the dialog on Escape, keeping the preview panel", async () => {
    const { host } = await mountApp("/github/pulls?preview=acme%2Fweb%2F77&full=1", {
      sessions: sessions(),
      api: lists(),
    });
    await until(() => document.querySelector('[role="dialog"]') !== null);
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    await until(() => document.querySelector('[role="dialog"]') === null);
    expect(new URLSearchParams(location.search).get("preview")).toBe("acme/web/77");
    expect(panel(host)).not.toBeNull();
  });

  it("has no full size button on a phone", async () => {
    const { host } = await mountApp("/github/pulls?preview=acme%2Fweb%2F77", {
      sessions: sessions(),
      api: lists(),
      width: PHONE,
    });
    await until(() => text(panel(host)).includes("#77"));
    expect(host.querySelector('[aria-label="Open at full size"]')).toBeNull();
    expect(host.querySelector('[role="separator"][aria-label="Preview panel"]')).toBeNull();
  });
});
