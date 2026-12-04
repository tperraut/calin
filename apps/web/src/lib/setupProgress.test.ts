import { describe, expect, it } from "vite-plus/test";
import type { ItemStatus } from "@calin/client/gen/ItemStatus";
import type { TranscriptEntry } from "@calin/client/sessionView";
import { lastLines, setupNotices } from "./setupProgress";

function setup(
  id: string,
  repo: string,
  status: ItemStatus,
  output: string | null,
  ts = 1000,
  name = "setup",
): TranscriptEntry {
  return {
    kind: "item",
    key: id,
    ts,
    agentId: null,
    interrupted: false,
    item: {
      id,
      status,
      content: {
        kind: "tool",
        name,
        tool_kind: "execute",
        title: "npm ci",
        input: { command: "npm ci", repo },
        output,
        locations: [],
      },
    },
  };
}

describe("setup progress", () => {
  it("tells each repo whose latest setup runs or failed, with its log", () => {
    const notices = setupNotices([
      setup("s1", "api", "running", "installing\n", 5000),
      setup("s2", "web", "failed", "npm ERR!\n"),
      setup("s3", "docs", "completed", "ok\n"),
      setup("c1", "api", "failed", "a check", 1000, "check"),
    ]);
    expect(notices).toEqual([
      { key: "s1", repo: "api", state: "running", startedAt: 5000, log: "installing\n" },
      { key: "s2", repo: "web", state: "failed", startedAt: 1000, log: "npm ERR!\n" },
    ]);
  });

  it("forgets a failure once a later setup of the same repo passed, and one that will not end", () => {
    const retried = [setup("s1", "api", "failed", "x"), setup("s2", "api", "completed", "ok")];
    expect(setupNotices(retried)).toEqual([]);
    const cut = { ...setup("s3", "web", "running", null), interrupted: true };
    expect(setupNotices([cut])).toEqual([]);
    expect(setupNotices([setup("s4", "web", "running", null)])[0].log).toBe("");
  });

  it("shows the last lines that hold something", () => {
    expect(lastLines("a\n\nb\nc\nd\n", 2)).toBe("c\nd");
    expect(lastLines("")).toBe("");
  });
});

describe("a long setup log", () => {
  it("is read from its end only", () => {
    const long = `${"x".repeat(100_000)}\nlast line\n`;
    expect(lastLines(long, 1)).toBe("last line");
  });
});
