import type { CheckState } from "@calin/client/gen/CheckState";
import type { PullRequestBrief } from "@calin/client/gen/PullRequestBrief";
import type { PullRequestState } from "@calin/client/gen/PullRequestState";
import type { SessionNode } from "../state/sessionsList";
import { counted } from "./format";
import type { Tone } from "./status";

// The chip of a session row and the card it opens (GitHub work spec, section 4).

/**
 * A pull request of a session row's tree: one it opened, with its state as
 * recorded, or one it is linked to, whose state is not stored (GitHub work
 * spec, section 4).
 */
export type TreePull = Pick<PullRequestBrief, "repo_id" | "number"> &
  Partial<Pick<PullRequestBrief, "state" | "checks" | "review">>;

type Known = TreePull & Pick<PullRequestBrief, "state" | "checks" | "review">;

const isKnown = (pull: TreePull): pull is Known => pull.state !== undefined;

/**
 * The pull requests a session and every session under it opened, then those
 * they are linked to, each once (by repo and number): a record of one opened
 * wins over a link to it. One whose repo is unknown is never taken for another.
 */
export function treePulls(node: SessionNode): TreePull[] {
  const found = new Map<string, TreePull>();
  const visit = (one: SessionNode, pulls: (session: SessionNode["session"]) => TreePull[]) => {
    for (const pull of pulls(one.session)) {
      const key = `${pull.repo_id ?? `session ${one.session.id}`}#${pull.number}`;
      if (!found.has(key)) found.set(key, pull);
    }
    one.children.forEach((child) => visit(child, pulls));
  };
  visit(node, (session) => session.pull_requests);
  visit(node, (session) => session.linked_pull_requests);
  return [...found.values()];
}

/** What the chip shows of its pull requests: the state whose color it takes, and the words. */
export type ChipLook = {
  /** GitHub's color of this state (DESIGN.md "Pull request states"); none, Pencil, when no one state stands for them. */
  state: PullRequestState | undefined;
  label: string;
  /** What needs the reader, as a dot in its tone beside the count, so it does not rest on color alone. */
  need: Extract<Tone, "danger" | "attention"> | undefined;
};

const isOpen = (pull: { state: PullRequestState }): boolean =>
  pull.state === "open" || pull.state === "draft";

const count = (pulls: readonly Known[], state: PullRequestState): number =>
  pulls.filter((pull) => pull.state === state).length;

/** "2 open, 1 draft": the pull requests still in play. */
function inPlayLabel(open: readonly Known[]): string {
  return countParts(open).join(", ");
}

const stateWords: [PullRequestState, (n: number) => string][] = [
  ["open", (n) => `${n} open`],
  ["draft", (n) => counted(n, "draft", "drafts")],
  ["merged", (n) => `${n} merged`],
  ["closed", (n) => `${n} closed`],
];

/** How many of each state, in the card's order, leaving out the states none is in. */
function countParts(pulls: readonly Known[]): string[] {
  return stateWords.flatMap(([state, say]) => {
    const n = count(pulls, state);
    return n > 0 ? [say(n)] : [];
  });
}

/** The words for pull requests that are all over: merged, closed, or how many of each. */
function overLabel(pulls: readonly Known[]): string {
  const merged = count(pulls, "merged");
  if (merged === pulls.length) return pulls.length === 1 ? "merged" : "all merged";
  if (merged === 0) return pulls.length === 1 ? "closed" : "all closed";
  return countParts(pulls).join(", ");
}

/** The color of pull requests that are all over: merged or closed when they agree. */
function overState(pulls: readonly Known[]): PullRequestState | undefined {
  const merged = count(pulls, "merged");
  if (merged === pulls.length) return "merged";
  return merged === 0 ? "closed" : undefined;
}

/**
 * The most urgent state of pull requests whose state is known. Any still in
 * play: open (a draft when all are drafts), with a danger dot for failing
 * checks, else an attention dot for requested changes. All over: merged or
 * closed when they agree.
 */
function knownLook(pulls: readonly Known[]): ChipLook {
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

/**
 * The chip's look. Linked pull requests count without a state: what needs the
 * reader still shows, the color stays open or draft while one known is in play
 * and is Pencil otherwise (a linked one may be in play), and the words count them
 * as linked: "2 open, 1 linked".
 */
export function chipLook(pulls: readonly TreePull[]): ChipLook {
  const known = pulls.filter(isKnown);
  const linked = pulls.length - known.length;
  const look = knownLook(known);
  if (linked === 0 || look.need !== undefined) return look;
  const inPlay = look.state === "open" || look.state === "draft";
  const label = [...countParts(known), `${linked} linked`].join(", ");
  return { state: inPlay ? look.state : undefined, label, need: undefined };
}

/** The chip's accessible name: "5 pull requests, checks failing". */
export const chipName = (pulls: readonly TreePull[]): string =>
  `${counted(pulls.length, "pull request", "pull requests")}, ${chipLook(pulls).label}`;

const stateRank: Record<PullRequestState, number> = { open: 0, draft: 1, merged: 2, closed: 3 };

type Ranked = {
  state: PullRequestState;
  checks: CheckState;
  updated_at: number;
  unread?: boolean | null;
};

/** Within a state, failing checks first; one whose state is not read yet last. */
const rank = (pull: Ranked): number =>
  pull.unread === true
    ? 10
    : (stateRank[pull.state] ?? stateRank.closed) * 2 + (pull.checks === "failing" ? 0 : 1);

/**
 * The card's order: open first, then drafts, merged and closed, then those not
 * read yet; failing checks first within each; then the most recently changed. A new list.
 */
export function cardOrder<T extends Ranked>(pulls: readonly T[]): T[] {
  return pulls.toSorted((a, b) => rank(a) - rank(b) || b.updated_at - a.updated_at);
}
