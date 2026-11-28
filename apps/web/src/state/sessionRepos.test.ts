import { describe, expect, it } from "vite-plus/test";
import type { SessionRepoSummary } from "../gen/SessionRepoSummary";
import { listedRepos, primaryFirst } from "./sessionRepos";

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
