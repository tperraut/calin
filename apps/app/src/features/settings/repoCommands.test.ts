import { makeRepo } from "@calin/client/testing/fixtures";
import { describe, expect, it } from "vite-plus/test";
import { commandsOf, commandsText, currentOf, draftOf } from "./repoCommands";

describe("a repo's commands in the editor", () => {
  it("edits one check per line and sends blank commands as none", () => {
    const repo = makeRepo("api", { setup: "cargo fetch", checks: ["cargo test", "cargo clippy"] });
    expect(draftOf(repo)).toEqual({
      setup: "cargo fetch",
      checks: "cargo test\ncargo clippy",
      clean: "",
    });
    expect(
      commandsOf({ setup: "  ", checks: " make test \n\n make lint", clean: " rm -rf target " }),
    ).toEqual({ setup: null, checks: ["make test", "make lint"], clean: "rm -rf target" });
  });

  it("compares a proposal with the value the repo has today", () => {
    const repo = makeRepo("web", { setup: "bun install", checks: [] });
    expect(currentOf(repo, "setup")).toEqual(["bun install"]);
    expect(currentOf(repo, "clean")).toEqual([]);
    expect(commandsText(currentOf(repo, "checks"))).toBe("none");
    expect(commandsText(["a", "b"])).toBe("a\nb");
  });
});
