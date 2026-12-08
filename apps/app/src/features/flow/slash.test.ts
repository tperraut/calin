import { describe, expect, it } from "vite-plus/test";
import { completeSlash, filterSlash, slashQueryAt, type SlashEntry } from "./slash";

const entry = (name: string, kind: SlashEntry["kind"] = "skill"): SlashEntry => ({
  kind,
  name,
  description: `${name} does things`,
  source: "user",
  path: null,
});

describe("slashQueryAt", () => {
  it("finds a / at the start of the text or of a line, with the word typed after it", () => {
    expect(slashQueryAt("/", 1)).toEqual({ start: 0, query: "" });
    expect(slashQueryAt("/rev", 4)).toEqual({ start: 0, query: "rev" });
    expect(slashQueryAt("Fix it\n  /sec", 13)).toEqual({ start: 9, query: "sec" });
  });

  it("finds nothing in the middle of a line, a path, or after a space in the word", () => {
    expect(slashQueryAt("see /rev", 8)).toBeUndefined();
    expect(slashQueryAt("a/b", 3)).toBeUndefined();
    expect(slashQueryAt("/rev now", 8)).toBeUndefined();
    expect(slashQueryAt("", 0)).toBeUndefined();
  });
});

describe("filterSlash", () => {
  const all = [
    entry("security-review"),
    entry("review", "command"),
    entry("init"),
    entry("code:review"),
  ];

  it("lists everything for an empty word, by name", () => {
    expect(filterSlash(all, "").map((one) => one.name)).toEqual([
      "code:review",
      "init",
      "review",
      "security-review",
    ]);
  });

  it("puts names that start with the word before those that contain it, and drops the rest", () => {
    expect(filterSlash(all, "REV").map((one) => one.name)).toEqual([
      "review",
      "code:review",
      "security-review",
    ]);
    expect(filterSlash(all, "zzz")).toEqual([]);
  });
});

describe("completeSlash", () => {
  it("replaces the word with the name and a space, and puts the caret after it", () => {
    expect(completeSlash("/re", { start: 0, query: "re" }, 3, "review")).toEqual({
      text: "/review ",
      caret: 8,
    });
    expect(completeSlash("a\n/re tail", { start: 2, query: "re" }, 5, "review")).toEqual({
      text: "a\n/review  tail",
      caret: 10,
    });
  });
});
