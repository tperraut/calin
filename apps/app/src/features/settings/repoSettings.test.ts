import { makeRepo } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { commandsText, currentOf, draftOf, settingsOf } from "./repoSettings";

describe("a repo's settings in the editor", () => {
  it("edits one check per line and sends blank values as none", () => {
    const repo = makeRepo("api", {
      declared: true,
      prod_branch: "main",
      setup: "cargo fetch",
      checks: ["cargo test", "cargo clippy"],
    });
    expect(draftOf(repo)).toEqual({
      default_branch: "",
      dev_branch: "",
      prod_branch: "main",
      setup: "cargo fetch",
      checks: "cargo test\ncargo clippy",
      clean: "",
    });
    expect(
      settingsOf({
        default_branch: "dev",
        dev_branch: "",
        prod_branch: "main",
        setup: "  ",
        checks: " make test \n\n make lint",
        clean: " rm -rf target ",
      }),
    ).toEqual({
      default_branch: "dev",
      dev_branch: null,
      prod_branch: "main",
      setup: null,
      checks: ["make test", "make lint"],
      clean: "rm -rf target",
    });
  });

  it("starts on the declared default branch, or on the clone's for a repo not declared", () => {
    const branches = { default_branch: "main", declared_default_branch: "dev" };
    expect(draftOf(makeRepo("api", { ...branches, declared: true })).default_branch).toBe("dev");
    expect(draftOf(makeRepo("api", { default_branch: "main" })).default_branch).toBe("main");
  });

  it("compares a proposal with the value the repo has today", () => {
    const repo = makeRepo("web", { setup: "bun install", checks: [] });
    expect(currentOf(repo, "setup")).toEqual(["bun install"]);
    expect(currentOf(repo, "clean")).toEqual([]);
    expect(commandsText(currentOf(repo, "checks"))).toBe("none");
    expect(commandsText(["a", "b"])).toBe("a\nb");
  });
});
