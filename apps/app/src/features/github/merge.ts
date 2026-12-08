// What a pull request needs before it is marked ready or merged, and the methods it can be merged
// with. Pure. The Ship tool (a task's pull requests) and the pull request preview share it, so
// both say the same words for the same reason.
import type { MergeMethod } from "@calin/client/gen/MergeMethod";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { MERGE_ORDER, preselectedMethod } from "@calin/client/work";
import { isInFlight } from "./model";

/** A pull request, and its detail once read (the head commit, the allowed merge methods). */
export type ShipPull = { pull: WorkPullRequest; detail?: PullRequestDetail };

/** Why a pull request cannot take its next step yet, and at which step of a ship it waits. */
export type Blocker = { at: "ready" | "review" | "merge"; title: string; text: string };

type RepoName = (pull: WorkPullRequest) => string;

export const names = (pulls: readonly ShipPull[], repoName: RepoName): string =>
  pulls.map((one) => `${repoName(one.pull)} #${one.pull.number}`).join(", ");

const failing = (list: readonly ShipPull[]) => list.filter((one) => one.pull.checks === "failing");
const running = (list: readonly ShipPull[]) => list.filter((one) => one.pull.checks === "pending");

/** Why these drafts are not marked ready yet: a draft is marked ready once its CI passes. */
export function readyBlock(drafts: readonly ShipPull[], repoName: RepoName): Blocker | undefined {
  const bad = failing(drafts);
  if (bad.length > 0) {
    return {
      at: "ready",
      title: "Fix the CI first",
      text: `CI is failing on ${names(bad, repoName)}. A draft is marked ready once its CI passes.`,
    };
  }
  const slow = running(drafts);
  if (slow.length > 0) {
    return {
      at: "ready",
      title: "Wait for the CI",
      text: `CI is still running on ${names(slow, repoName)}. A draft is marked ready once its CI passes.`,
    };
  }
  return undefined;
}

/** Changes a reviewer asked for stop a merge until they are made and reviewed again. */
export function changesBlock(active: readonly ShipPull[], repoName: RepoName): Blocker | undefined {
  const changes = active.filter((one) => one.pull.review === "changes_requested");
  if (changes.length === 0) return undefined;
  return {
    at: "review",
    title: "Changes requested",
    text: `A reviewer asked for changes on ${names(changes, repoName)}. Fix them, then ask for a review again.`,
  };
}

/** Why these ready pull requests cannot merge: CI, or no merge method all their repos allow. */
export function mergeBlock(active: readonly ShipPull[], repoName: RepoName): Blocker | undefined {
  const bad = failing(active);
  if (bad.length > 0) {
    return {
      at: "merge",
      title: "Fix the CI before merging",
      text: `CI is failing on ${names(bad, repoName)}.`,
    };
  }
  const slow = running(active);
  if (slow.length > 0) {
    return {
      at: "merge",
      title: "Wait for the CI",
      text: `CI is still running on ${names(slow, repoName)}. Merging waits for it.`,
    };
  }
  if (allowedMethods(active).length === 0) {
    return {
      at: "merge",
      title: "No merge method in common",
      text: `The repos of ${names(active, repoName)} allow no one merge method in common. Merge them one by one from their pull request.`,
    };
  }
  return undefined;
}

/**
 * The order the pull requests are merged in. The server has no merge order yet (the planner will
 * give one), so it is the order the server lists them: the task's repos, primary first.
 */
export function mergeOrder(pulls: readonly ShipPull[]): ShipPull[] {
  return pulls.filter((one) => isInFlight(one.pull.state));
}

/**
 * The merge methods every pull request to merge allows, merge commit first. A repo whose methods
 * are unknown (empty) allows all of them.
 */
export function allowedMethods(pulls: readonly ShipPull[]): MergeMethod[] {
  return MERGE_ORDER.filter((method) =>
    pulls.every((one) => {
      const allowed = one.detail?.allowed_merge_methods;
      return allowed === undefined || allowed.length === 0 || allowed.includes(method);
    }),
  );
}

/** The method the buttons start on: a merge commit when every repo allows it. */
export function defaultMethod(allowed: readonly MergeMethod[]): MergeMethod {
  return preselectedMethod(allowed).method;
}

export const METHOD_LABEL: Readonly<Record<MergeMethod, string>> = {
  merge: "Merge commit",
  squash: "Squash",
  rebase: "Rebase",
};
