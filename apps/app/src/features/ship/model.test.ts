import { makePullDetail, makeWorkPull } from "@calin/client/testing/work";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { describe, expect, it } from "vite-plus/test";
import {
  allowedMethods,
  defaultMethod,
  isReviewer,
  mergeOrder,
  planOf,
  reviewLook,
  reviewerChoices,
  stepStates,
  type ShipPull,
} from "./model";

const repoName = (pull: WorkPullRequest) => pull.repo_id;
const plan = (pulls: ShipPull[], skipReview = false) => planOf(pulls, { skipReview, repoName });
const one = (
  repo: string,
  number: number,
  patch: Partial<WorkPullRequest> = {},
  asked: string[] = [],
): ShipPull => {
  const pull = makeWorkPull(repo, number, { checks: "passing", ...patch });
  return { pull, detail: makePullDetail(pull, { review_requests: asked }) };
};

describe("the next action of a task", () => {
  it("is nothing, and says why, when there is no pull request", () => {
    expect(plan([])).toMatchObject({ at: "none", tone: "waiting" });
    expect(plan([]).action).toBeUndefined();
    expect(plan([]).text).toContain("Changes");
  });

  it("is to mark the drafts ready when their CI passes", () => {
    const result = plan([one("api", 1, { state: "draft" }), one("web", 2, { state: "draft" })]);
    expect(result).toMatchObject({ at: "ready", action: "ready", tone: "info" });
    expect(result.text).toContain("2 pull requests are drafts. CI passes.");
  });

  it("offers no button while a draft's CI fails or runs, and names the pull request", () => {
    const failing = plan([one("api", 1, { state: "draft", checks: "failing" })]);
    expect(failing).toMatchObject({ at: "ready", tone: "waiting" });
    expect(failing.action).toBeUndefined();
    expect(failing.text).toContain("api #1");
    const running = plan([one("api", 1, { state: "draft", checks: "pending" })]);
    expect(running.action).toBeUndefined();
    expect(running.text).toContain("still running");
  });

  it("is a second review once nothing is a draft, asked of someone", () => {
    expect(plan([one("api", 1), one("web", 2)])).toMatchObject({ at: "review", action: "review" });
  });

  it("waits, with no button, when the review is asked and not given", () => {
    const result = plan([one("api", 1, {}, ["octocat"])]);
    expect(result).toMatchObject({ at: "review", tone: "waiting" });
    expect(result.action).toBeUndefined();
    expect(result.text).toContain("octocat");
  });

  it("stops at changes requested, whatever else", () => {
    const result = plan([one("api", 1, { review: "changes_requested" })], true);
    expect(result.action).toBeUndefined();
    expect(result.title).toBe("Changes requested");
  });

  it("is to merge once every review approves and CI passes", () => {
    const result = plan([
      one("infra", 1, { review: "approved" }),
      one("api", 2, { review: "approved" }),
    ]);
    expect(result).toMatchObject({ at: "merge", action: "merge", tone: "info" });
    expect(result.text).toContain(
      "CI passes. The second review approves. Merge order: infra, api.",
    );
  });

  it("never says CI passes for a pull request with no check", () => {
    const quiet = plan([one("api", 1, { checks: "none", review: "approved" })]);
    expect(quiet.text).toContain("No CI is reported on api #1.");
    expect(quiet.text).not.toContain("CI passes");
    const drafts = plan([one("api", 1, { state: "draft", checks: "none" })]);
    expect(drafts.action).toBe("ready");
    expect(drafts.text).toContain("No CI is reported on api #1.");
  });

  it("lets the user skip the review, but never the CI", () => {
    expect(plan([one("api", 1)], true)).toMatchObject({ at: "merge", action: "merge" });
    const failing = plan([one("api", 1, { checks: "failing" })], true);
    expect(failing).toMatchObject({ at: "merge" });
    expect(failing.action).toBeUndefined();
    expect(failing.text).toContain("api #1");
  });

  it("offers no merge when the repos share no merge method", () => {
    const a = one("api", 1, { review: "approved" });
    const b = one("web", 2, { review: "approved" });
    a.detail = makePullDetail(a.pull, { allowed_merge_methods: ["squash"] });
    b.detail = makePullDetail(b.pull, { allowed_merge_methods: ["rebase"] });
    expect(plan([a, b]).action).toBeUndefined();
  });

  it("is to clean up once everything is merged, and says deploying is not available", () => {
    const result = plan([one("api", 1, { state: "merged" })]);
    expect(result).toMatchObject({ at: "deploy", action: "cleanup", tone: "done" });
    expect(result.text).toContain("not available yet");
  });

  it("has nothing to merge when every pull request is closed", () => {
    expect(plan([one("api", 1, { state: "closed" })])).toMatchObject({
      at: "none",
      action: "cleanup",
    });
  });
});

describe("the step chips", () => {
  it("tick the steps before the one the task is at", () => {
    const pulls = [one("api", 1)];
    expect(stepStates(plan(pulls), pulls)).toEqual({
      ready: "done",
      review: "now",
      merge: "next",
      deploy: "next",
    });
  });

  it("tick everything but Deploy once merged", () => {
    const pulls = [one("api", 1, { state: "merged" })];
    expect(stepStates(plan(pulls), pulls)).toEqual({
      ready: "done",
      review: "done",
      merge: "done",
      deploy: "now",
    });
  });

  it("have no current step without a pull request", () => {
    expect(Object.values(stepStates(plan([]), []))).toEqual(["next", "next", "next", "next"]);
  });
});

describe("what the buttons offer", () => {
  it("merges the pull requests still open, in the order given", () => {
    const pulls = [one("a", 1, { state: "merged" }), one("b", 2), one("c", 3, { state: "draft" })];
    expect(mergeOrder(pulls).map((entry) => entry.pull.repo_id)).toEqual(["b", "c"]);
  });

  it("allows the methods every repo allows, and starts on a merge commit", () => {
    const a = one("a", 1);
    const b = one("b", 2);
    expect(allowedMethods([a, b])).toEqual(["merge", "squash", "rebase"]);
    b.detail = makePullDetail(b.pull, { allowed_merge_methods: ["squash", "rebase"] });
    expect(allowedMethods([a, b])).toEqual(["squash", "rebase"]);
    expect(defaultMethod(["squash", "rebase"])).toBe("squash");
    expect(defaultMethod(["merge", "squash"])).toBe("merge");
    // A repo whose methods could not be read allows everything.
    b.detail = makePullDetail(b.pull, { allowed_merge_methods: [] });
    expect(allowedMethods([a, b])).toEqual(["merge", "squash", "rebase"]);
  });

  it("offers the people already named on the pull requests as reviewers", () => {
    const a = one("a", 1, {}, ["octocat"]);
    a.detail = makePullDetail(a.pull, {
      review_requests: ["octocat"],
      reviews: [
        { author: "mona", state: "commented", body: "", submitted_at: null },
        { author: null, state: "commented", body: "", submitted_at: null },
        { author: "octocat", state: "approved", body: "", submitted_at: null },
      ],
    });
    expect(reviewerChoices([a, one("b", 2)])).toEqual(["octocat", "mona"]);
  });

  it("reads the review of a pull request", () => {
    expect(reviewLook(one("a", 1)).label).toBe("Not asked");
    expect(reviewLook(one("a", 1, {}, ["octocat"])).label).toBe("Asked: octocat");
    expect(reviewLook(one("a", 1, { review: "approved" })).label).toBe("Approved");
  });

  it.each([
    ["octocat", true],
    ["mona-lisa", true],
    ["acme/core", true],
    ["acme/web_team.v2", true],
    ["", false],
    ["-x", false],
    ["x-", false],
    ["a b", false],
    ["acme/", false],
    ["/core", false],
    ["a/b/c", false],
    ["x".repeat(40), false],
  ])("%j is a reviewer: %s", (text, ok) => {
    expect(isReviewer(text)).toBe(ok);
  });
});

describe("what the plan says of CI", () => {
  it("says which pull requests have no CI, and only they, when some have it", () => {
    const mixed = plan([
      one("api", 1, { state: "draft" }),
      one("web", 2, { state: "draft", checks: "none" }),
    ]);
    expect(mixed.text).toContain("CI passes on api #1.");
    expect(mixed.text).toContain("No CI is reported on web #2.");
    expect(mixed.text).not.toMatch(/CI passes\./);
  });

  it("never says CI passes when no pull request has any", () => {
    const none = plan([
      one("api", 1, { state: "draft", checks: "none" }),
      one("web", 2, { state: "draft", checks: "none" }),
    ]);
    expect(none.text).toContain("No CI is reported on api #1, web #2.");
    expect(none.text).not.toContain("CI passes");
  });
});
