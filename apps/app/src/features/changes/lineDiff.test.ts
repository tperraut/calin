import { describe, expect, it } from "vite-plus/test";
import { anchorOf, diffLines, diffRows, patchRows, splitLines } from "./lineDiff";

describe("patchRows", () => {
  it("numbers each side from the hunk headers, and keeps a line that looks like a header", () => {
    const patch = [
      "@@ -10,3 +10,3 @@ fn a() {",
      " keep",
      "-- looks like a header",
      "+added",
      "\\ No newline at end of file",
      "@@ -40 +40,2 @@",
      " tail",
      "+more",
      "",
    ].join("\n");
    expect(patchRows(patch).map((row) => (row.kind === "line" ? row.line : row))).toEqual([
      { kind: "same", old: 10, new: 10, text: "keep" },
      { kind: "removed", old: 11, text: "- looks like a header" },
      { kind: "added", new: 11, text: "added" },
      { kind: "same", old: 40, new: 40, text: "tail" },
      { kind: "added", new: 41, text: "more" },
    ]);
  });

  it("keeps an empty context line and has no rows for no patch", () => {
    expect(patchRows("@@ -1,2 +1,2 @@\n\n-a\n+b\n")).toHaveLength(3);
    expect(patchRows("")).toEqual([]);
  });
});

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
