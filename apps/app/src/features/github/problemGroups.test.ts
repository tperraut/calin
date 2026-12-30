import type { RepoProblem } from "@calin/client/gen/RepoProblem";
import { describe, expect, it } from "vite-plus/test";
import { groupProblems, groupSummary, limitSummary, readSummary } from "./problemGroups";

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
    expect(groupSummary({ reason: "no access", repos: ["web"] }, 0)).toBe("web: no access");
    expect(groupSummary({ reason: "HTTP 502", repos: ["api", "web", "cli"] }, 0)).toBe(
      "Could not read 3 repos: HTTP 502",
    );
  });
});

describe("what is kept on screen", () => {
  const read = new Date(2026, 11, 8, 14, 5).getTime();
  const minute = 60_000;

  it("says from when the rows of repos that failed are, by the oldest", () => {
    const [group] = groupProblems([
      { ...problem("api", "HTTP 502"), kept_at: read + minute },
      { ...problem("web", "HTTP 502"), kept_at: read },
      problem("cli", "HTTP 502"),
    ]);
    expect(group.keptAt).toBe(read);
    expect(groupSummary(group, read)).toMatch(/HTTP 502 \(showing what was read at .*05.*\)$/);
  });

  it("says when a list was read and when it is read again", () => {
    const times = { at: read, next: read + 5 * minute };
    expect(readSummary(times, read)).toMatch(
      /^Read from GitHub at .*05.*\. Next read at .*10.*\.$/,
    );
    expect(readSummary(times, read + 6 * minute)).toMatch(/Next read: due now\.$/);
    expect(readSummary({ at: read, next: undefined }, read)).not.toContain("Next read");
  });
});

describe("limitSummary", () => {
  const at = new Date(2026, 11, 8, 14, 5).getTime();
  const resumes = new Date(2026, 11, 8, 15, 30).getTime();
  const now = new Date(2026, 11, 8, 14, 10).getTime();
  const next = new Date(2026, 11, 8, 14, 20).getTime();
  const clock = /\d{1,2}[:.h ]?\d{2}/;

  it("says both times when the limit is reached", () => {
    const line = limitSummary(
      { reached: true, resumes_at: resumes, remaining: 0 },
      { at, next: resumes },
      now,
    );
    expect(line).toMatch(/^GitHub's hourly limit is reached\. The lists show what was read at /);
    expect(line).toMatch(/; reads resume at /);
    expect(line.match(new RegExp(clock.source, "g"))?.length).toBeGreaterThanOrEqual(2);
  });

  it("says only when reads resume when nothing was read", () => {
    const line = limitSummary({ reached: true, resumes_at: resumes }, undefined, now);
    expect(line).toMatch(/^GitHub's hourly limit is reached\. Reads resume at /);
  });

  it("says a low budget softer, with what is left", () => {
    const line = limitSummary(
      { reached: false, resumes_at: resumes, remaining: 120 },
      { at, next },
      now,
    );
    expect(line).toMatch(/the next read is at .*20.*\.$/);
    expect(line).toContain("nearly spent (120 left)");
    expect(line).not.toContain("is reached");
  });
});
