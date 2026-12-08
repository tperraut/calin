import type { RepoProblem } from "@calin/client/gen/RepoProblem";
import { describe, expect, it } from "vite-plus/test";
import { groupProblems, groupSummary, limitSummary } from "./problemGroups";

const problem = (name: string, reason: string): RepoProblem => ({
  repo_id: name,
  name,
  problem: reason,
});

describe("groupProblems", () => {
  it("makes one group per reason, in order, with each repo once", () => {
    const groups = groupProblems([
      problem("api", "HTTP 502"),
      problem("web", "no access"),
      problem("web", "HTTP 502"),
      problem("api", "HTTP 502"),
    ]);
    expect(groups).toEqual([
      { reason: "HTTP 502", repos: ["api", "web"] },
      { reason: "no access", repos: ["web"] },
    ]);
  });

  it("names a lone repo and counts several", () => {
    expect(groupSummary({ reason: "no access", repos: ["web"] })).toBe("web: no access");
    expect(groupSummary({ reason: "HTTP 502", repos: ["api", "web", "cli"] })).toBe(
      "Could not read 3 repos: HTTP 502",
    );
  });
});

describe("limitSummary", () => {
  const at = new Date(2026, 11, 8, 14, 5).getTime();
  const resumes = new Date(2026, 11, 8, 15, 30).getTime();
  const now = new Date(2026, 11, 8, 14, 10).getTime();
  const clock = /\d{1,2}[:.h ]?\d{2}/;

  it("says both times when the limit is reached", () => {
    const line = limitSummary({ reached: true, resumes_at: resumes, remaining: 0 }, at, now);
    expect(line).toMatch(/^GitHub's hourly limit is reached\. The lists show what was read at /);
    expect(line).toMatch(/; reads resume at /);
    expect(line.match(new RegExp(clock.source, "g"))?.length).toBeGreaterThanOrEqual(2);
  });

  it("says only when reads resume when nothing was read", () => {
    const line = limitSummary({ reached: true, resumes_at: resumes }, undefined, now);
    expect(line).toMatch(/^GitHub's hourly limit is reached\. Reads resume at /);
  });

  it("says a low budget softer, with what is left", () => {
    const line = limitSummary({ reached: false, resumes_at: resumes, remaining: 120 }, at, now);
    expect(line).toContain("nearly spent (120 left)");
    expect(line).not.toContain("is reached");
  });
});
