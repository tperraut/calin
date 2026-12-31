// What a clean-up of merged work does, in words, and the request that carries out exactly what
// the dialog showed (workspace spec, section 2, "Cleaning up merged work"). Pure. Archiving a task
// and Settings, Worktrees share it.
import type { CleanupContainer } from "@calin/client/gen/CleanupContainer";
import type { CleanupContainerOutcome } from "@calin/client/gen/CleanupContainerOutcome";
import type { CleanupItem } from "@calin/client/gen/CleanupItem";
import type { CleanupMerged } from "@calin/client/gen/CleanupMerged";
import type { CleanupOutcome } from "@calin/client/gen/CleanupOutcome";
import type { CleanupPlan } from "@calin/client/gen/CleanupPlan";
import type { CleanupRequest } from "@calin/client/gen/CleanupRequest";
import type { CleanupResult } from "@calin/client/gen/CleanupResult";
import type { CleanupScope } from "@calin/client/gen/CleanupScope";
import type { WorktreeInfo } from "@calin/client/gen/WorktreeInfo";
import type { Toast } from "../../app/toasts";

/** What the user picked in the dialog. */
export type CleanupChoice = {
  items: readonly CleanupItem[];
  containers: readonly CleanupContainer[];
};

export const isEmpty = (choice: CleanupChoice): boolean =>
  choice.items.length === 0 && choice.containers.length === 0;

/** All that a plan offers to choose from. */
export const offeredBy = (plan: CleanupPlan): CleanupChoice => ({
  items: plan.items,
  containers: plan.containers ?? [],
});

export const isUnsaved = (item: CleanupItem): boolean =>
  item.uncommitted > 0 || item.unsaved_commits > 0;

/** How many worktrees and branches the items remove. */
export function counts(items: readonly CleanupItem[]): { worktrees: number; branches: number } {
  return {
    worktrees: items.filter((item) => item.worktree).length,
    branches: items.filter((item) => item.merged !== undefined).length,
  };
}

const plural = (count: number, one: string, many: string) => `${count} ${count === 1 ? one : many}`;

/** "2 worktrees and 1 branch", "1 worktree", "1 worktree, 1 branch and 2 containers". */
export function countWords({ items, containers }: CleanupChoice): string {
  const { worktrees, branches } = counts(items);
  const parts = [];
  if (worktrees > 0) parts.push(plural(worktrees, "worktree", "worktrees"));
  if (branches > 0) parts.push(plural(branches, "branch", "branches"));
  if (containers.length > 0) parts.push(plural(containers.length, "container", "containers"));
  const last = parts.pop();
  if (last === undefined) return "nothing";
  return parts.length === 0 ? last : `${parts.join(", ")} and ${last}`;
}

/** What is known of a container, and what goes with it. */
export function containerWords(container: CleanupContainer): string[] {
  const state = container.running ? "running (stopped first)" : "stopped";
  const lines = [`${container.engine}, ${state}, id ${container.id.slice(0, 12)}`];
  if (container.auto_remove)
    lines.push("Started with --rm: its anonymous volumes may be deleted with it.");
  return lines;
}

/** Why a branch may go. */
export function mergedWords(merged: CleanupMerged): string {
  switch (merged.kind) {
    case "pull_request":
      return `pull request #${merged.number} is merged`;
    case "target":
      return `merged into ${merged.target}`;
    case "parent":
      return "merged by its parent task";
    case "empty":
      return "empty: nothing was committed on it";
  }
}

/** Exactly what goes, as the dialog says it: the folder, the branch here, the branch on origin. */
export function deletesWords(item: CleanupItem): string[] {
  const lines: string[] = [];
  if (item.worktree) {
    lines.push(
      item.ignored > 0
        ? `Deletes the worktree folder on this machine, with ${plural(item.ignored, "ignored file or folder", "ignored files or folders")} (such as .env or build output).`
        : "Deletes the worktree folder on this machine.",
    );
  }
  if (item.merged !== undefined) {
    const where =
      item.remote_tip === undefined ? "on this machine" : "on this machine and on origin";
    const kept = item.remote_kept === undefined ? "" : ` Origin keeps it: ${item.remote_kept}.`;
    lines.push(`Deletes the branch ${item.branch} ${where} (${mergedWords(item.merged)}).${kept}`);
  } else if (item.branch_kept !== undefined) {
    lines.push(`Keeps the branch ${item.branch}: ${item.branch_kept}.`);
  }
  if (item.other_branch !== undefined) {
    lines.push(
      `Keeps the branch ${item.other_branch.branch}, which Calin did not create: ${item.other_branch.state}.`,
    );
  }
  return lines;
}

export function unsavedWords(item: CleanupItem | WorktreeInfo): string | undefined {
  const commits = "unsaved_commits" in item ? item.unsaved_commits : item.unpushed;
  const parts = [];
  if (item.uncommitted > 0)
    parts.push(plural(item.uncommitted, "uncommitted file", "uncommitted files"));
  if (commits > 0) parts.push(plural(commits, "unpushed commit", "unpushed commits"));
  return parts.length === 0 ? undefined : parts.join(" and ");
}

/**
 * The request for this choice, each item and container as shown: the confirmation the server checks
 * is bound to this, so a tip that moved, or unsaved work that grew, since is refused there.
 */
export function requestFor(
  scope: CleanupScope,
  { items, containers }: CleanupChoice,
): CleanupRequest {
  return {
    scope,
    discard_unsaved: items.some(isUnsaved),
    items: items.map((item) => ({
      session_id: item.session_id,
      session_repo_id: item.session_repo_id,
      branch: item.branch,
      worktree: item.worktree,
      ...(item.local_tip === undefined ? {} : { local_tip: item.local_tip }),
      ...(item.remote_tip === undefined ? {} : { remote_tip: item.remote_tip }),
      // What this item showed: the server never discards more than that.
      uncommitted: item.uncommitted,
      unsaved_commits: item.unsaved_commits,
    })),
    containers: containers.map(({ id, engine, session_id }) => ({ id, engine, session_id })),
  };
}

/** What an archive with its clean-up came to, for the notice shown when it ends. */
export function archiveNotice(
  title: string,
  choice: CleanupChoice,
  result: CleanupResult,
): Omit<Toast, "id"> {
  const outcomeOf = (item: CleanupItem) =>
    result.items.find(
      (one) => one.session_id === item.session_id && one.session_repo_id === item.session_repo_id,
    );
  const refusalOf = (container: CleanupContainer) =>
    result.containers?.find((one) => one.id === container.id)?.refused;
  const cleaned = {
    items: choice.items.filter((item) => outcomeOf(item)?.refused === undefined),
    containers: choice.containers.filter((one) => refusalOf(one) === undefined),
  };
  const lines = choice.items.flatMap((item) => {
    const outcome = outcomeOf(item);
    return outcome?.refused === undefined
      ? []
      : [`${item.repo_name} ${outcome.branch}: ${outcomeWords(outcome)}`];
  });
  for (const container of choice.containers) {
    const refused = refusalOf(container);
    if (refused !== undefined)
      lines.push(`Container ${container.name}: ${containerOutcomeWords({ refused })}`);
  }
  return {
    tone: lines.length === 0 ? "done" : "error",
    text: isEmpty(cleaned)
      ? `Archived “${title}”.`
      : `Archived “${title}”. Cleaned up ${countWords(cleaned)}.`,
    lines,
  };
}

/**
 * What archiving a task offers to clean up, or nothing: its worktrees and branches only when every
 * repo is merged or empty, its containers always.
 */
export function archiveOffer(plan: CleanupPlan): CleanupPlan | undefined {
  const offer = plan.all_merged ? plan : { ...plan, items: [], skipped: [] };
  return isEmpty(offeredBy(offer)) ? undefined : offer;
}

/** What became of one container, in one line. */
export const containerOutcomeWords = ({
  refused,
}: Pick<CleanupContainerOutcome, "refused">): string =>
  refused === undefined ? "removed" : `not removed: ${refused}`;

/** What became of one item, in one line. */
export function outcomeWords(outcome: CleanupOutcome): string {
  const done = [];
  if (outcome.worktree_removed) done.push("worktree deleted");
  if (outcome.local_deleted)
    done.push(
      outcome.remote_deleted
        ? `branch ${outcome.branch} deleted here and on origin`
        : `branch ${outcome.branch} deleted here`,
    );
  const what = done.length === 0 ? "nothing done" : done.join(", ");
  return outcome.refused === undefined ? what : `${what}. Refused: ${outcome.refused}`;
}
