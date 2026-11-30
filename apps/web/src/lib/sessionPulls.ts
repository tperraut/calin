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

/** What the chip shows of its pull requests: the most urgent state, as a tone and words. */
export type ChipLook = {
  tone: Tone;
  label: string;
  /** A mark beside the count, so what needs the reader does not rest on color alone. */
  dot: boolean;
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

/**
 * The most urgent state of `pulls`: failing checks on one still open (danger),
 * then changes requested (attention), then any open or draft (neutral), then
 * all merged (success), else neutral.
 */
export function chipLook(pulls: readonly PullRequestBrief[]): ChipLook {
  const open = pulls.filter(isOpen);
  if (open.some((pull) => pull.checks === "failing")) {
    return { tone: "danger", label: "checks failing", dot: true };
  }
  if (open.some((pull) => pull.review === "changes_requested")) {
    return { tone: "attention", label: "changes requested", dot: true };
  }
  if (open.length > 0) return { tone: "neutral", label: inPlayLabel(open), dot: false };
  const allMerged = count(pulls, "merged") === pulls.length;
  return { tone: allMerged ? "success" : "neutral", label: overLabel(pulls), dot: false };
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
