import { describe, expect, it } from "vite-plus/test";
import type { RepoChanges } from "@calin/client/gen/RepoChanges";
import type { SessionRepoSummary } from "@calin/client/gen/SessionRepoSummary";
import type { WorkLink } from "@calin/client/gen/WorkLink";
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

  it("puts the issues the session is linked to on the entry of their repo", () => {
    const link = (repo: string, kind: "issue" | "pull_request", number: number): WorkLink => ({
      session_id: "s1",
      repo_id: repo,
      kind,
      number,
      url: `https://github.com/acme/${repo}/issues/${number}`,
      title: `Item ${number}`,
      origin: "user",
      branch: null,
      linked_at: number,
    });
    // `makeSessionRepo("api")` is attached from the catalog repo `repo-api`.
    const strip = repoStrip(
      repos,
      undefined,
      [],
      [
        link("repo-api", "issue", 4),
        link("repo-api", "pull_request", 9),
        link("repo-home", "issue", 2),
        link("api", "issue", 1),
      ],
    );
    const numbers = (name: string) =>
      strip.find((one) => one.repo.name === name)?.issues.map((issue) => issue.number);
    expect(numbers("api")).toEqual([4]);
    expect(numbers("home")).toEqual([2]);
    expect(numbers("web")).toEqual([]);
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
