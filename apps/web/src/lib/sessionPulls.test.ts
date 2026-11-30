import { describe, expect, it } from "vite-plus/test";
import type { CheckState } from "../gen/CheckState";
import type { PullRequestBrief } from "../gen/PullRequestBrief";
import type { PullRequestState } from "../gen/PullRequestState";
import type { ReviewState } from "../gen/ReviewState";
import type { Session } from "../gen/Session";
import type { SessionNode } from "../state/sessionsList";
import { makeSession } from "../test/fakes";
import { cardOrder, chipLook, chipName, treePulls } from "./sessionPulls";

const brief = (
  repo: string | undefined,
  number: number,
  state: PullRequestState = "open",
  checks: CheckState = "none",
  review: ReviewState = "none",
): PullRequestBrief => ({ repo_id: repo, number, state, checks, review });

const node = (
  id: string,
  pulls: PullRequestBrief[],
  children: SessionNode[] = [],
): SessionNode => ({
  session: { ...makeSession(id), pull_requests: pulls } satisfies Session,
  children,
});

describe("treePulls", () => {
  it("counts a session's pull requests and those of the sessions under it, each once", () => {
    const tree = node(
      "root",
      [brief("api", 1), brief("web", 1)],
      [
        node(
          "child",
          [brief("api", 1, "merged"), brief("api", 2)],
          [node("grand", [brief("cli", 9)])],
        ),
      ],
    );
    expect(treePulls(tree).map((one) => `${one.repo_id}#${one.number}`)).toEqual([
      "api#1",
      "web#1",
      "api#2",
      "cli#9",
    ]);
    // The session's own record wins over a child's copy of the same one.
    expect(treePulls(tree)[0]?.state).toBe("open");
  });

  it("keeps two pull requests of one number apart when their repo is unknown", () => {
    const tree = node("root", [brief(undefined, 3)], [node("child", [brief(undefined, 3)])]);
    expect(treePulls(tree)).toHaveLength(2);
  });

  it("is empty for a session tree that opened none", () => {
    expect(treePulls(node("root", [], [node("child", [])]))).toEqual([]);
  });
});

describe("chipLook", () => {
  it("says failing checks on an open or draft one first, with a danger dot", () => {
    const pulls = [brief("a", 1, "merged"), brief("a", 2, "draft", "failing"), brief("a", 3)];
    expect(chipLook(pulls)).toEqual({ state: "open", label: "checks failing", need: "danger" });
  });

  it("ignores failing checks on a pull request that is over", () => {
    const pulls = [brief("a", 1, "merged", "failing"), brief("a", 2, "closed", "failing")];
    expect(chipLook(pulls).need).toBeUndefined();
  });

  it("says requested changes next, with an attention dot", () => {
    const pulls = [brief("a", 1, "open", "passing", "changes_requested"), brief("a", 2)];
    expect(chipLook(pulls)).toEqual({
      state: "open",
      label: "changes requested",
      need: "attention",
    });
  });

  it("takes the open color while any is open, the draft one when all in play are drafts", () => {
    expect(chipLook([brief("a", 1, "merged"), brief("a", 2, "draft")])).toEqual({
      state: "draft",
      label: "1 draft",
      need: undefined,
    });
    expect(chipLook([brief("a", 1), brief("a", 2, "open", "pending")]).label).toBe("2 open");
    const mixed = [brief("a", 1), brief("a", 2, "draft"), brief("a", 3, "draft")];
    expect(chipLook(mixed)).toEqual({ state: "open", label: "1 open, 2 drafts", need: undefined });
    expect(chipLook([brief("a", 2, "draft", "failing")]).state).toBe("draft");
  });

  it("takes the merged color when every one is merged", () => {
    expect(chipLook([brief("a", 1, "merged"), brief("b", 1, "merged")])).toEqual({
      state: "merged",
      label: "all merged",
      need: undefined,
    });
    expect(chipLook([brief("a", 1, "merged")]).label).toBe("merged");
  });

  it("takes the closed color when every one is closed, none when they are over in mixed states", () => {
    expect(chipLook([brief("a", 1, "merged"), brief("a", 2, "closed")])).toEqual({
      state: undefined,
      label: "1 merged, 1 closed",
      need: undefined,
    });
    expect(chipLook([brief("a", 2, "closed")])).toEqual({
      state: "closed",
      label: "closed",
      need: undefined,
    });
  });
});

describe("chipName", () => {
  it("says the count and the state in words", () => {
    expect(chipName([brief("a", 1), brief("a", 2, "open", "failing")])).toBe(
      "2 pull requests, checks failing",
    );
    expect(chipName([brief("a", 1, "merged")])).toBe("1 pull request, merged");
  });
});

describe("cardOrder", () => {
  it("puts open ones first (failing checks first), then drafts, merged and closed", () => {
    const entries = [
      { number: 1, state: "closed", checks: "none", updated_at: 9 },
      { number: 2, state: "merged", checks: "passing", updated_at: 9 },
      { number: 3, state: "draft", checks: "failing", updated_at: 1 },
      { number: 4, state: "open", checks: "passing", updated_at: 9 },
      { number: 5, state: "draft", checks: "none", updated_at: 5 },
      { number: 6, state: "open", checks: "failing", updated_at: 1 },
      { number: 7, state: "open", checks: "pending", updated_at: 3 },
    ] as const;
    expect(cardOrder(entries).map((one) => one.number)).toEqual([6, 4, 7, 3, 5, 2, 1]);
  });

  it("leaves the list it was given as it was", () => {
    const entries = [
      { number: 1, state: "merged", checks: "none", updated_at: 1 },
      { number: 2, state: "open", checks: "none", updated_at: 1 },
    ] as const;
    cardOrder(entries);
    expect(entries.map((one) => one.number)).toEqual([1, 2]);
  });
});
