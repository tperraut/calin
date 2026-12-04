import type { PullRequestState } from "@calin/client/gen/PullRequestState";
import type { SessionStatus } from "@calin/client/gen/SessionStatus";
import type { WorktreeInfo } from "@calin/client/gen/WorktreeInfo";
import { agentMayWrite } from "./status";
import { isSafe, unsavedWords } from "./worktrees";

// What Calin proposes once a session's pull requests are merged (GitHub work spec, section 3,
// "After a merge"). It proposes; it never does it on its own. Pure.

/** One of the two choices: ticked by default only when safe, else with why not. */
export type AfterMergeChoice = { offered: boolean; ticked: boolean; why?: string };

export type AfterMergeOffer = {
  sessionId: string;
  /** The worktrees deleting would remove: the session's, still on disk. */
  worktrees: WorktreeInfo[];
  deleteWorktrees: AfterMergeChoice;
  archive: AfterMergeChoice;
};

/** At least one merged, and every one merged or closed. */
export function allMergedOrClosed(pulls: readonly { state: PullRequestState }[]): boolean {
  return (
    pulls.some((pull) => pull.state === "merged") &&
    pulls.every((pull) => pull.state === "merged" || pull.state === "closed")
  );
}

/** A pull request merged from Calin a moment ago, before the poll has seen it. */
export type JustMerged = { repo_id: string; number: number; url: string };

const merged = { state: "merged" } as const;

const isIt = (
  pull: { state: PullRequestState; url?: string; repo_id?: string; number?: number },
  it: JustMerged,
): boolean => pull.url === it.url || (pull.repo_id === it.repo_id && pull.number === it.number);

const RUNNING = "The session is still at work.";

function deleteChoice(worktrees: readonly WorktreeInfo[], running: boolean): AfterMergeChoice {
  if (worktrees.length === 0) return { offered: false, ticked: false };
  if (running) return { offered: true, ticked: false, why: RUNNING };
  const unsafe = worktrees.find((one) => !isSafe(one));
  if (unsafe === undefined) return { offered: true, ticked: true };
  const lost = unsavedWords(unsafe);
  const why = lost === undefined ? "Not safe to delete yet." : `It holds ${lost}.`;
  return { offered: true, ticked: false, why };
}

function archiveChoice(archived: boolean, running: boolean): AfterMergeChoice {
  if (archived) return { offered: false, ticked: false };
  return running ? { offered: true, ticked: false, why: RUNNING } : { offered: true, ticked: true };
}

/**
 * The offer for one session, or `undefined` when there is none: not all its pull requests are
 * merged or closed (those it opened, and those its worktrees list with their last-known state),
 * it was dismissed, or nothing is left to do.
 */
export function afterMergeOffer(
  session: {
    id: string;
    status: SessionStatus;
    archived?: boolean;
    pull_requests: readonly { state: PullRequestState; repo_id?: string; number?: number }[];
  },
  worktrees: readonly WorktreeInfo[],
  dismissed: ReadonlySet<string>,
  mergedNow?: JustMerged,
): AfterMergeOffer | undefined {
  if (dismissed.has(session.id)) return undefined;
  const own = worktrees.filter((one) => one.session_id === session.id);
  const pulls = [...session.pull_requests, ...own.flatMap((one) => one.pull_requests)].map((pull) =>
    mergedNow !== undefined && isIt(pull, mergedNow) ? merged : pull,
  );
  if (!allMergedOrClosed(pulls)) return undefined;
  const running = agentMayWrite(session.status);
  const deleteWorktrees = deleteChoice(own, running);
  const archive = archiveChoice(session.archived === true, running);
  if (!deleteWorktrees.offered && !archive.offered) return undefined;
  return { sessionId: session.id, worktrees: own, deleteWorktrees, archive };
}
