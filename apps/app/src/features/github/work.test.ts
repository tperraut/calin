import type { Api } from "@calin/client/api/http";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { WorkReview } from "@calin/client/gen/WorkReview";
import { deferred, fakeApi } from "@calin/client/testing/fixtures";
import { makePullDetail, makeWorkIssue, makeWorkPull } from "@calin/client/testing/work";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { createWork, withRowsKept } from "./work";

const COPILOT = "copilot-pull-request-reviewer";
const pull = makeWorkPull("web", 77);
const listed = makePullDetail(pull, { review_requests: [COPILOT] });
const unlisted = makePullDetail(pull);
const review: WorkReview = { author: COPILOT, state: "commented", body: "", submitted_at: 1 };

function store() {
  const getPullRequest = vi.fn<Api["getPullRequest"]>();
  const work = createWork(fakeApi({ getPullRequest }));
  const begin = () => {
    const answer = deferred<PullRequestDetail>();
    getPullRequest.mockReturnValueOnce(answer.promise);
    const read = work.readPull("web", 77);
    return async (detail: PullRequestDetail) => {
      answer.resolve(detail);
      await read;
      flush();
    };
  };
  const start = () => {
    work.startCopilotWait(pull);
    flush();
  };
  return { begin, start, reviewing: () => work.copilotReviewing(pull) };
}

describe("the Copilot wait of the store", () => {
  it("follows the read that began last, in whichever order they land", async () => {
    const { begin, reviewing } = store();
    const [older, newer] = [begin(), begin()];
    await newer(listed);
    await older(unlisted);
    expect(reviewing()).toBe(true);
    await begin()(unlisted);
    expect(reviewing()).toBe(false);
  });

  it("is not ended by a read that began before GitHub took the request", async () => {
    const { begin, start, reviewing } = store();
    await begin()(unlisted);
    const before = begin();
    start();
    await before(makePullDetail(pull, { reviews: [review] }));
    expect(reviewing()).toBe(true);
    await begin()(listed);
    await begin()(unlisted);
    expect(reviewing()).toBe(false);
  });

  it("does not take a review it once read for the new one, though a later read left it out", async () => {
    const { begin, start, reviewing } = store();
    const reviewed = makePullDetail(pull, { reviews: [review] });
    await begin()(reviewed);
    await begin()(unlisted);
    start();
    await begin()(reviewed);
    expect(reviewing()).toBe(true);
    await begin()(makePullDetail(pull, { reviews: [review, { ...review, submitted_at: 2 }] }));
    expect(reviewing()).toBe(false);
  });

  it.each(["merged", "closed"] as const)("does not start on a %s pull request", async (state) => {
    const { begin, start, reviewing } = store();
    await begin()(makePullDetail({ ...pull, state }));
    start();
    expect(reviewing()).toBe(false);
  });
});

describe("rows the server has nothing of", () => {
  const api = makeWorkPull("api", 1);
  const web = makeWorkPull("web", 2);
  const failed = (repo: string, kept_at?: number) => ({
    repo_id: repo,
    name: repo,
    problem: "HTTP 502",
    kept_at,
  });

  it("keeps those of a repo that failed, dated, and drops those of a repo that answered", () => {
    const list = { items: [], problems: [failed("api")], updated_at: 50 };
    expect(withRowsKept(list, [api, web], 10)).toEqual({
      items: [api],
      problems: [failed("api", 10)],
      updated_at: 10,
    });
  });

  it("leaves a repo alone whose rows the server kept, even when it has none", () => {
    const list = { items: [], problems: [failed("api", 40)], updated_at: 40 };
    expect(withRowsKept(list, [api], 10)).toBe(list);
  });

  it("keeps every row at the limit, when the server restarted", () => {
    const list = {
      items: [],
      problems: [],
      updated_at: 0,
      github_limit: { reached: true, resumes_at: 99 },
    };
    expect(withRowsKept(list, [api, web], 10)).toMatchObject({ items: [api, web], updated_at: 10 });
  });

  it("keeps the viewer's issues when every issue cannot be read", async () => {
    const mine = makeWorkIssue("api", 7, {});
    const listWorkIssues = vi
      .fn<Api["listWorkIssues"]>()
      .mockResolvedValueOnce({ items: [mine], problems: [], updated_at: 10, viewer: "me" })
      .mockResolvedValue({ items: [], problems: [failed("api")], updated_at: 0 });
    const work = createWork(
      fakeApi({
        listWorkIssues,
        listWorkPullRequests: () => Promise.resolve({ items: [], problems: [], updated_at: 10 }),
        listRepos: () => Promise.resolve([]),
      }),
    );
    await work.refresh();
    work.needEveryIssue("test", true);
    await work.refresh();
    flush();
    expect(work.issues()).toEqual([mine]);
    expect(work.readTimes("issues")?.at).toBe(10);
  });
});

describe("the failing check's name", () => {
  const failing = makeWorkPull("api", 1, { checks: "failing" });
  const read = async (listing: object) => {
    const getPullRequest = vi
      .fn<Api["getPullRequest"]>()
      .mockResolvedValue(makePullDetail(failing));
    const work = createWork(
      fakeApi({
        getPullRequest,
        listWorkIssues: () => Promise.resolve({ items: [], problems: [], updated_at: 1 }),
        listWorkPullRequests: () =>
          Promise.resolve({ items: [failing], problems: [], updated_at: 1, ...listing }),
        listRepos: () => Promise.resolve([]),
      }),
    );
    await work.refresh();
    return { asked: getPullRequest.mock.calls.length, work };
  };

  it("comes with the list, with no request of its own", async () => {
    const named = { ...failing, failing_check: "lint" };
    const { asked, work } = await read({ items: [named] });
    expect(asked).toBe(0);
    expect(work.failingCheck(named)).toBe("lint");
  });

  it("is asked for when the list lacks it, but never while GitHub's budget is short", async () => {
    expect((await read({})).asked).toBe(1);
    expect((await read({ github_limit: { reached: true, resumes_at: 9 } })).asked).toBe(0);
  });
});
