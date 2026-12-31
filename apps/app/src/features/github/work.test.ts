import type { Api } from "@calin/client/api/http";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { WorkReview } from "@calin/client/gen/WorkReview";
import { deferred, fakeApi } from "@calin/client/testing/fixtures";
import { makePullDetail, makeWorkPull } from "@calin/client/testing/work";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { createWork } from "./work";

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
