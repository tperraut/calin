import { describe, expect, it } from "vite-plus/test";
import { entryParam, parseEntryParam, splitFrontMatter } from "./catalogEntry";

describe("the address of a catalog entry", () => {
  it("writes kind, source and name, and reads them back", () => {
    const entry = { kind: "agent", source: "plugin", name: "tools:reviewer" } as const;
    expect(entryParam(entry)).toBe("agent/plugin/tools:reviewer");
    expect(parseEntryParam("agent/plugin/tools:reviewer")).toEqual(entry);
  });

  it.each([
    "",
    "agent",
    "agent/user",
    "agent/user/",
    "nope/user/x",
    "agent/nope/x",
    "agent/user/a/b",
  ])("reads %j as no entry", (text) => {
    expect(parseEntryParam(text)).toBeUndefined();
  });
});

describe("splitFrontMatter", () => {
  it("splits the front matter from the body", () => {
    expect(splitFrontMatter("---\nname: a\ndescription: b\n---\n\n# Title\ntext\n")).toEqual({
      front: "name: a\ndescription: b",
      body: "# Title\ntext\n",
    });
  });

  it("keeps a body that holds a rule", () => {
    expect(splitFrontMatter("---\nname: a\n---\nx\n---\ny").body).toBe("x\n---\ny");
  });

  it.each(["no front matter\n", "---\nnever closed\n", "text\n---\nname: a\n---\n"])(
    "treats %j as all body",
    (text) => {
      expect(splitFrontMatter(text)).toEqual({ front: undefined, body: text });
    },
  );
});
