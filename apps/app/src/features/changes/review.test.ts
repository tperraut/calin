import { makeSession } from "@calin/client/testing/fixtures";
import { createRoot, flush } from "solid-js";
import { describe, expect, it } from "vite-plus/test";
import { createReview, loadReview, reviewKey, reviewTargets } from "./review";

describe("reviewTargets", () => {
  it("offers the planner, then each dispatched session's lead, and says which take a message", () => {
    const sessions = [
      makeSession("t1", 1000, { status: "review" }),
      makeSession("c2", 3000, { title: "tester", status: "done", root_session_id: "t1" }),
      makeSession("c1", 2000, { title: "coder api", status: "running", root_session_id: "t1" }),
      makeSession("other", 4000, { status: "running" }),
    ];
    expect(reviewTargets("t1", sessions)).toEqual([
      { session: "t1", name: "planner", ready: true },
      { session: "c1", name: "coder api", ready: true },
      { session: "c2", name: "tester", ready: false },
    ]);
    expect(reviewTargets("missing", sessions)).toEqual([]);
  });
});

describe("a task's review", () => {
  const where = { repo: "api", path: "a.rs", code: "x", side: "new" as const, line: 3 };

  it("keeps one unsent comment per line, and remembers it", () => {
    const review = createRoot(() => createReview("t1"));
    review.write(where, "first");
    review.write(where, "second");
    flush();
    expect(review.comments().map((c) => c.text)).toEqual(["second"]);
    expect(loadReview("t1").comments.map((c) => c.text)).toEqual(["second"]);
  });

  it("marks sent comments, and a new one on the same line starts again", () => {
    const review = createRoot(() => createReview("t1"));
    review.write(where, "first");
    flush();
    review.markSent([review.comments()[0].id], "planner");
    review.write(where, "again");
    flush();
    expect(review.comments().map((c) => [c.text, c.sentTo])).toEqual([
      ["first", "planner"],
      ["again", undefined],
    ]);
    expect(review.unsent()).toHaveLength(1);
  });

  it("drops what it cannot read back", () => {
    localStorage.setItem(
      reviewKey("t1"),
      JSON.stringify({ comments: [{ id: 1 }, { ...where, id: "a", text: "ok" }], target: 4 }),
    );
    expect(loadReview("t1")).toEqual({
      comments: [{ ...where, id: "a", text: "ok", sentTo: undefined }],
      target: undefined,
    });
  });
});
