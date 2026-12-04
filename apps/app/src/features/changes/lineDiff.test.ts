import { describe, expect, it } from "vite-plus/test";
import { anchorOf, diffLines, diffRows, splitLines } from "./lineDiff";

describe("diffLines", () => {
  it("matches lines, numbering each side", () => {
    const before = "fn a() {\n    todo!()\n}\n";
    const after = "fn a() {\n    let x = 1;\n    x\n}\n";
    expect(diffLines(before, after)).toEqual([
      { kind: "same", old: 1, new: 1, text: "fn a() {" },
      { kind: "removed", old: 2, text: "    todo!()" },
      { kind: "added", new: 2, text: "    let x = 1;" },
      { kind: "added", new: 3, text: "    x" },
      { kind: "same", old: 3, new: 4, text: "}" },
    ]);
  });

  it("shows a new file as added and a deleted one as removed", () => {
    expect(diffLines("", "a\nb\n").map((line) => line.kind)).toEqual(["added", "added"]);
    expect(diffLines("a\n", "").map((line) => line.kind)).toEqual(["removed"]);
  });

  it("does not count the last newline as a line", () => {
    expect(splitLines("a\nb\n")).toEqual(["a", "b"]);
    expect(splitLines("a\nb")).toEqual(["a", "b"]);
    expect(splitLines("")).toEqual([]);
  });
});

describe("diffRows", () => {
  it("keeps three lines around a change and folds the rest", () => {
    const before = Array.from({ length: 20 }, (_, at) => `line ${at + 1}`).join("\n");
    const after = before.replace("line 10", "line ten");
    const rows = diffRows(diffLines(before, after));
    expect(
      rows.map((row) => (row.kind === "gap" ? `gap ${row.lines.length}` : row.line.kind)),
    ).toEqual([
      "gap 6",
      "same",
      "same",
      "same",
      "removed",
      "added",
      "same",
      "same",
      "same",
      "gap 7",
    ]);
  });
});

describe("anchorOf", () => {
  it("names a removed line by its old number, any other by its new one", () => {
    expect(anchorOf({ kind: "removed", old: 4, text: "" })).toEqual({ side: "old", line: 4 });
    expect(anchorOf({ kind: "same", old: 4, new: 6, text: "" })).toEqual({ side: "new", line: 6 });
  });
});
