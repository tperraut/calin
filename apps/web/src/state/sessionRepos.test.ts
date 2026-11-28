import { describe, expect, it } from "vite-plus/test";
import type { RepoChanges } from "../gen/RepoChanges";
import type { SessionRepoSummary } from "../gen/SessionRepoSummary";
import { makePullRequest, makeSessionRepo } from "../test/fakes";
import {
  inScope,
  listedRepos,
  primaryFirst,
  repoStrip,
  scopeOf,
  scopedRepos,
} from "./sessionRepos";

const summary = (name: string, patch: Partial<SessionRepoSummary> = {}): SessionRepoSummary => ({
  id: `sr-${name}`,
  repo_id: `r-${name}`,
  name,
  mode: "write",
  primary: false,
  ...patch,
});

const names = (list: readonly { name: string }[]): string[] => list.map((one) => one.name);

describe("primaryFirst", () => {
  it("puts the primary repo first and keeps the others in their order", () => {
    const repos = [summary("b"), summary("home", { primary: true }), summary("a")];
    expect(names(primaryFirst(repos))).toEqual(["home", "b", "a"]);
  });

  it("leaves a list without a primary repo as it is", () => {
    expect(names(primaryFirst([summary("b"), summary("a")]))).toEqual(["b", "a"]);
  });
});

describe("listedRepos", () => {
  it("shows every repo when they fit", () => {
    const listed = listedRepos([summary("home", { primary: true }), summary("api")], 3);
    expect(names(listed.shown)).toEqual(["home", "api"]);
    expect(listed.more).toEqual([]);
  });

  it("shows the first ones, primary first, and counts the rest", () => {
    const listed = listedRepos(
      [summary("web"), summary("api"), summary("home", { primary: true }), summary("docs")],
      2,
    );
    expect(names(listed.shown)).toEqual(["home", "web"]);
    expect(names(listed.more)).toEqual(["api", "docs"]);
  });

  it("counts a single repo that does not fit", () => {
    const listed = listedRepos([summary("home", { primary: true }), summary("a"), summary("b")], 2);
    expect(names(listed.shown)).toEqual(["home", "a"]);
    expect(names(listed.more)).toEqual(["b"]);
  });
});

const changes = (id: string, added: number, removed: number, files = 1): RepoChanges => ({
  session_repo_id: id,
  name: id,
  branch: null,
  base_ref: null,
  files: Array.from({ length: files }, (_, index) => ({
    path: `f${index}`,
    old_path: null,
    status: "modified",
    added: 0,
    removed: 0,
    binary: false,
  })),
  added,
  removed,
});

describe("repoStrip", () => {
  const repos = [
    makeSessionRepo("web"),
    makeSessionRepo("home", { primary: true, mode: "live" }),
    makeSessionRepo("api", { branch: "calin/x" }),
  ];

  it("has one entry per repo, the primary first, with its lines and its pull request", () => {
    const strip = repoStrip(
      repos,
      [changes("api", 12, 3, 2), changes("home", 1, 0)],
      [makePullRequest("api", 7)],
    );
    expect(strip.map((entry) => entry.repo.name)).toEqual(["home", "web", "api"]);
    const api = strip[2];
    expect([api.added, api.removed, api.files]).toEqual([12, 3, 2]);
    expect(api.pullRequest?.number).toBe(7);
    expect(strip[0].pullRequest).toBeUndefined();
  });

  it("says nothing of lines before the changes are read, and zero for a repo they leave out", () => {
    expect(repoStrip(repos, undefined, [])[0].added).toBeUndefined();
    const web = repoStrip(repos, [changes("api", 1, 1)], []).find((one) => one.repo.id === "web");
    expect([web?.added, web?.removed, web?.files]).toEqual([0, 0, 0]);
  });
});

describe("the repo scope", () => {
  const repos = [makeSessionRepo("home", { primary: true }), makeSessionRepo("api")];

  it("is the repo the address names, by name", () => {
    expect(scopeOf("api", repos)?.id).toBe("api");
  });

  it("is every repo without a name, or with one the session does not have", () => {
    expect(scopeOf(undefined, repos)).toBeUndefined();
    expect(scopeOf("gone", repos)).toBeUndefined();
  });

  it("keeps what belongs to the scope, or everything without one", () => {
    expect(inScope(undefined, "api")).toBe(true);
    expect(inScope("api", "api")).toBe(true);
    expect(inScope("api", "home")).toBe(false);
    expect(inScope("api", undefined)).toBe(false);
    expect(scopedRepos(repos, "api").map((one) => one.id)).toEqual(["api"]);
    expect(scopedRepos(repos, undefined)).toEqual(repos);
  });
});
