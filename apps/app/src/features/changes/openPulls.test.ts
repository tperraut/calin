import { makePullRequest } from "@calin/client/testing/fixtures";
import type { TranscriptEntry } from "@calin/client/sessionView";
import { describe, expect, it } from "vite-plus/test";
import { shipFailures, shipOutcome, type ShipRepo } from "./openPulls";

const error = (message: string): TranscriptEntry => ({
  kind: "error",
  key: message,
  ts: 0,
  agentId: null,
  message,
});

const repos: ShipRepo[] = [
  { id: "r-api", name: "api", changed: true },
  { id: "r-web", name: "web", changed: true },
  { id: "r-docs", name: "docs", changed: false },
];

describe("shipFailures", () => {
  it("keeps the ship's own errors since the click, and no other", () => {
    const entries = [
      error("could not ship api: push failed: old"),
      error("the agent crashed"),
      error("could not ship web: pull request failed: 422"),
      error("nothing to ship: no repository attached for writing differs from its base"),
    ];
    expect(shipFailures(entries, 1)).toEqual([
      "could not ship web: pull request failed: 422",
      "nothing to ship: no repository attached for writing differs from its base",
    ]);
  });
});

describe("shipOutcome", () => {
  it("shows each repo's pull request, its failure, or that it is on its way", () => {
    const opened = makePullRequest("r-api", 12);
    const outcome = shipOutcome(
      repos,
      [opened],
      ["could not ship web: push failed: rejected"],
      true,
    );
    expect(outcome.lines).toEqual([
      { repo: "api", kind: "opened", pull: opened },
      { repo: "web", kind: "failed", text: "could not ship web: push failed: rejected" },
    ]);
    expect(outcome.others).toEqual([]);
  });

  it("says a changed repo is on its way only while a ship runs", () => {
    expect(shipOutcome(repos, [], [], true).lines).toEqual([
      { repo: "api", kind: "pending" },
      { repo: "web", kind: "pending" },
    ]);
    expect(shipOutcome(repos, [], [], false).lines).toEqual([]);
  });

  it("shows a failure of this ship before the pull request a repo already had", () => {
    const old = makePullRequest("r-api", 3);
    const failed = "could not ship api: push failed: rejected";
    expect(shipOutcome(repos, [old], [failed], true).lines[0]).toEqual({
      repo: "api",
      kind: "failed",
      text: failed,
    });
  });

  it("keeps a failure that names no repo apart, and waits on nothing after it", () => {
    const nothing = "nothing to ship: no repository attached for writing differs from its base";
    expect(shipOutcome(repos, [], [nothing], true)).toEqual({ lines: [], others: [nothing] });
  });

  it("does not take one repo's failure for another whose name it starts with", () => {
    const named = [
      { id: "r-a", name: "app", changed: true },
      { id: "r-b", name: "app-web", changed: true },
    ];
    const outcome = shipOutcome(named, [], ["could not ship app-web: push failed: x"], true);
    expect(outcome.lines).toEqual([
      { repo: "app", kind: "pending" },
      { repo: "app-web", kind: "failed", text: "could not ship app-web: push failed: x" },
    ]);
  });
});
