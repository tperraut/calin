import { describe, expect, it } from "vite-plus/test";
import {
  codePath,
  editorUrl,
  externalEditorGap,
  knownFile,
  linkPaths,
  splitPosition,
  type PathIndex,
} from "./externalEditor";

const index: PathIndex = {
  roots: ["/code/api/.worktrees/x"],
  files: new Set(["/code/api/.worktrees/x/src/foo.rs", "/code/api/.worktrees/x/Makefile"]),
};

describe("editorUrl", () => {
  it("builds both URLs from an absolute path, with line and column", () => {
    const target = { path: "/a/b c/d.rs", line: 42, col: 7 };
    expect(editorUrl("vscode", target)).toBe("vscode://file/a/b%20c/d.rs:42:7");
    expect(editorUrl("zed", target)).toBe("zed://file/a/b%20c/d.rs:42:7");
  });
  it("puts a relative path under its worktree root", () => {
    expect(editorUrl("zed", { path: "./src/a.ts", root: "/w/r", line: 3 })).toBe(
      "zed://file/w/r/src/a.ts:3",
    );
  });
  it("gives no URL for a relative path without a root, or one that leaves the root's filesystem", () => {
    expect(editorUrl("zed", { path: "src/a.ts" })).toBeUndefined();
    expect(editorUrl("zed", { path: "../../../../x", root: "/w" })).toBeUndefined();
  });
  it("encodes what could end the URL or add a scheme", () => {
    const url = editorUrl("vscode", { path: "/a/b?c#d%e:f.txt" })!;
    expect(url).toBe("vscode://file/a/b%3Fc%23d%25e%3Af.txt");
    expect(editorUrl("vscode", { path: "/a/b.txt", line: 0 })).toBe("vscode://file/a/b.txt");
  });
});

describe("splitPosition", () => {
  it("reads a line, a column and a GitHub style anchor", () => {
    expect(splitPosition("a.rs:42:7")).toEqual({ path: "a.rs", line: 42, col: 7 });
    expect(splitPosition("a.rs:42")).toEqual({ path: "a.rs", line: 42 });
    expect(splitPosition("a.rs#L9")).toEqual({ path: "a.rs", line: 9 });
    expect(splitPosition("a.rs")).toEqual({ path: "a.rs" });
  });
});

describe("externalEditorGap", () => {
  it("is none on the server's own computer and a reason elsewhere", () => {
    expect(externalEditorGap("localhost")).toBeUndefined();
    expect(externalEditorGap("127.0.0.2")).toBeUndefined();
    expect(externalEditorGap("calin.tail1234.ts.net")).toContain("not on the computer");
  });
});

describe("linkPaths", () => {
  it("links a known file with its line, relative or absolute", () => {
    const parts = linkPaths("See src/foo.rs:42 and /code/api/.worktrees/x/Makefile.", index);
    expect(parts).toEqual([
      { text: "See " },
      {
        text: "src/foo.rs:42",
        target: { path: "/code/api/.worktrees/x/src/foo.rs", line: 42, col: undefined },
      },
      { text: " and " },
      {
        text: "/code/api/.worktrees/x/Makefile",
        target: { path: "/code/api/.worktrees/x/Makefile", line: undefined, col: undefined },
      },
      { text: "." },
    ]);
  });
  it("does not link what only looks like a path", () => {
    for (const text of [
      "and/or the client/server split",
      "version 1.2.3 of src/other.rs",
      "https://example.com/src/foo.rs",
      "xsrc/foo.rs and ../src/foo.rs",
      "e.g. a/b",
    ]) {
      expect(linkPaths(text, index).every((part) => !("target" in part))).toBe(true);
    }
  });
});

describe("codePath", () => {
  it("links a known file, and any path with an extension relative to the worktree", () => {
    expect(codePath("src/foo.rs:5", index)).toMatchObject({
      path: "/code/api/.worktrees/x/src/foo.rs",
      line: 5,
    });
    expect(codePath("src/new.ts", index)).toMatchObject({
      path: "src/new.ts",
      root: "/code/api/.worktrees/x",
    });
    expect(codePath("Makefile", index)).toBeDefined();
  });
  it("does not link a command, a URL, a version or a bare word", () => {
    for (const text of [
      "cargo test",
      "https://a.b/c.rs",
      "1.5",
      "e.g",
      "foo",
      "a/b",
      "vscode://file/x.rs",
      "$HOME/x.rs",
    ]) {
      expect(codePath(text, index)).toBeUndefined();
    }
  });
  it("links nothing relative when the session has no worktree", () => {
    expect(codePath("src/a.ts", { roots: [], files: new Set() })).toBeUndefined();
    expect(codePath("/tmp/a.ts", { roots: [], files: new Set() })).toBeDefined();
  });
  it("knows a file only inside the listing", () => {
    expect(knownFile("src/nope.rs", index)).toBeUndefined();
  });
});
