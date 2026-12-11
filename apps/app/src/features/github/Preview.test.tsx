import type { Api } from "@calin/client/api/http";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { WorkPullRequests } from "@calin/client/gen/WorkPullRequests";
import { makeRepo } from "@calin/client/testing/fixtures";
import { makePullDetail, makeWorkPull } from "@calin/client/testing/work";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find } from "../../test/render";

const PATH = "/github/pulls?preview=acme%2Fweb%2F77";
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
