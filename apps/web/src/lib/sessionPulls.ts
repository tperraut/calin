import type { CheckState } from "../gen/CheckState";
import type { PullRequestBrief } from "../gen/PullRequestBrief";
import type { PullRequestState } from "../gen/PullRequestState";
import type { SessionNode } from "../state/sessionsList";
import { counted } from "./format";
import type { Tone } from "./status";

// The chip of a session row and the card it opens (GitHub work spec, section 4).

/**
 * The pull requests a session and every session under it opened, each once
 * (by repo and number), the session's own first. One whose repo is unknown is
 * never taken for another.
 */
export function treePulls(node: SessionNode): PullRequestBrief[] {
  const found = new Map<string, PullRequestBrief>();
  const visit = (one: SessionNode): void => {
    for (const pull of one.session.pull_requests) {
      const key = `${pull.repo_id ?? `session ${one.session.id}`}#${pull.number}`;
      if (!found.has(key)) found.set(key, pull);
    }
    one.children.forEach(visit);
  };
  visit(node);
  return [...found.values()];
}

/** What the chip shows of its pull requests: the state whose color it takes, and the words. */
export type ChipLook = {
  /** GitHub's color of this state (DESIGN.md "Pull request states"); none, Pencil, when they are over in mixed states. */
  state: PullRequestState | undefined;
  label: string;
  /** What needs the reader, as a dot in its tone beside the count, so it does not rest on color alone. */
  need: Extract<Tone, "danger" | "attention"> | undefined;
};

const isOpen = (pull: { state: PullRequestState }): boolean =>
  pull.state === "open" || pull.state === "draft";

const count = (pulls: readonly PullRequestBrief[], state: PullRequestState): number =>
  pulls.filter((pull) => pull.state === state).length;

/** "2 open, 1 draft": the pull requests still in play. */
function inPlayLabel(open: readonly PullRequestBrief[]): string {
  const drafts = count(open, "draft");
  const parts = [
    ...(open.length > drafts ? [`${open.length - drafts} open`] : []),
    ...(drafts > 0 ? [counted(drafts, "draft", "drafts")] : []),
  ];
  return parts.join(", ");
}

/** The words for pull requests that are all over: merged, closed, or how many of each. */
function overLabel(pulls: readonly PullRequestBrief[]): string {
  const merged = count(pulls, "merged");
  if (merged === pulls.length) return pulls.length === 1 ? "merged" : "all merged";
  if (merged === 0) return pulls.length === 1 ? "closed" : "all closed";
  return `${merged} merged, ${pulls.length - merged} closed`;
}

/** The color of pull requests that are all over: merged or closed when they agree. */
function overState(pulls: readonly PullRequestBrief[]): PullRequestState | undefined {
  const merged = count(pulls, "merged");
  if (merged === pulls.length) return "merged";
  return merged === 0 ? "closed" : undefined;
}

/**
 * The most urgent state of `pulls`. Any still in play: open (a draft when all
 * are drafts), with a danger dot for failing checks, else an attention dot for
 * requested changes. All over: merged or closed when they agree.
 */
export function chipLook(pulls: readonly PullRequestBrief[]): ChipLook {
  const open = pulls.filter(isOpen);
  if (open.length === 0) {
    return { state: overState(pulls), label: overLabel(pulls), need: undefined };
  }
  const state = open.some((pull) => pull.state === "open") ? "open" : "draft";
  if (open.some((pull) => pull.checks === "failing")) {
    return { state, label: "checks failing", need: "danger" };
  }
  if (open.some((pull) => pull.review === "changes_requested")) {
    return { state, label: "changes requested", need: "attention" };
  }
  return { state, label: inPlayLabel(open), need: undefined };
}

/** The chip's accessible name: "5 pull requests, checks failing". */
export const chipName = (pulls: readonly PullRequestBrief[]): string =>
  `${counted(pulls.length, "pull request", "pull requests")}, ${chipLook(pulls).label}`;

const stateRank: Record<PullRequestState, number> = { open: 0, draft: 1, merged: 2, closed: 3 };

type Ranked = { state: PullRequestState; checks: CheckState; updated_at: number };

/** Within a state, failing checks first. */
const rank = (pull: Ranked): number =>
  (stateRank[pull.state] ?? stateRank.closed) * 2 + (pull.checks === "failing" ? 0 : 1);

/**
 * The card's order: open first, then drafts, merged and closed; failing checks
 * first within each; then the most recently changed. A new list.
 */
export function cardOrder<T extends Ranked>(pulls: readonly T[]): T[] {
  return pulls.toSorted((a, b) => rank(a) - rank(b) || b.updated_at - a.updated_at);
}
