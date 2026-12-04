import { makeSession } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { pullSummary, repoNames } from "./model";

const name = (repoId: string | undefined) => `name of ${repoId}`;

describe("pullSummary", () => {
  it("says there is none", () => {
    expect(pullSummary(makeSession("s1"), name)).toEqual({ text: "No pull request" });
  });

  it("names the first pull request with its state and its colour, and counts the rest", () => {
    const session = makeSession("s1", 1, {
      pull_requests: [
        { repo_id: "api", number: 409, state: "merged", checks: "passing", review: "none" },
      ],
      linked_pull_requests: [{ repo_id: "web", kind: "pull_request", number: 7 }],
    });
    expect(pullSummary(session, name)).toEqual({
      text: "name of api #409 · Merged · +1 more",
      color: "var(--c-gh-merged)",
    });
  });

  it("names a pull request's repo as the task attached it", () => {
    const session = makeSession("s1", 1, {
      attached_repos: [
        { id: "1", repo_id: "api", name: "billing-api", mode: "write", primary: true },
      ],
      pull_requests: [{ repo_id: "api", number: 4, state: "open", checks: "none", review: "none" }],
    });
    expect(pullSummary(session, name).text).toBe("billing-api #4 · Open");
  });

  it("says linked for a pull request the task did not open", () => {
    const session = makeSession("s1", 1, {
      linked_pull_requests: [{ repo_id: "web", kind: "pull_request", number: 7 }],
    });
    expect(pullSummary(session, name)).toEqual({
      text: "name of web #7 · linked",
      color: undefined,
    });
  });
});

describe("repoNames", () => {
  it("lists the attached repos in order", () => {
    const session = makeSession("s1", 1, {
      attached_repos: [
        { id: "1", repo_id: "a", name: "api", mode: "write", primary: true },
        { id: "2", repo_id: "w", name: "web", mode: "write", primary: false },
      ],
    });
    expect(repoNames(session)).toBe("api, web");
  });
});
