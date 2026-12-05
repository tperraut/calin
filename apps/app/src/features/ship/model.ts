// What the Ship tool decides: where a task's pull requests stand, and the one next thing the user
// can do. Pure. The screen draws it and runs the action; nothing here talks to the server.
import type { MergeMethod } from "@calin/client/gen/MergeMethod";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { MERGE_ORDER, preselectedMethod } from "@calin/client/work";
import { REVIEW_LOOK, isInFlight } from "../github/model";

/** A pull request of the task, and its detail once read (the head commit, the review requests). */
export type ShipPull = { pull: WorkPullRequest; detail?: PullRequestDetail };

/** The steps of a ship, in order. Deploy is shown, but Calin cannot do it yet. */
export const STEPS = ["ready", "review", "merge", "deploy"] as const;
export type Step = (typeof STEPS)[number];

export const STEP_LABEL: Readonly<Record<Step, string>> = {
  ready: "Ready",
  review: "Second review",
  merge: "Merge",
  deploy: "Deploy",
};

/** What the user can click next. Nothing runs without that click. */
export type Action = "ready" | "review" | "merge" | "cleanup";

export type Plan = {
  /** The step the task is at: the steps before it are done. `none` when there is nothing to do. */
  at: Step | "none";
  title: string;
  /** What the next action does, or why there is none. */
  text: string;
  /** info: act now. waiting: something else must happen first. done: nothing is left. */
  tone: "info" | "waiting" | "done";
  /** The one thing to offer now; absent when the user must wait or fix something first. */
  action?: Action;
};

const name = (one: ShipPull): string => `#${one.pull.number}`;
const names = (pulls: readonly ShipPull[], repoName: (pull: WorkPullRequest) => string): string =>
  pulls.map((one) => `${repoName(one.pull)} ${name(one)}`).join(", ");

/** What CI says of these pull requests, in a sentence: only "passes" when every one has checks that pass. */
function ciSentence(
  list: readonly ShipPull[],
  repoName: (pull: WorkPullRequest) => string,
): string {
  const silent = list.filter((one) => one.pull.checks === "none");
  if (silent.length === 0) return "CI passes.";
  const none = `No CI is reported on ${names(silent, repoName)}.`;
  if (silent.length === list.length) return none;
  return `CI passes on ${names(
    list.filter((one) => one.pull.checks === "passing"),
    repoName,
  )}. ${none}`;
}

/** Who was asked to review, from the pull request in full. */
export const askedOf = (one: ShipPull): readonly string[] => one.detail?.review_requests ?? [];

/** The review of one pull request, as a few words in its colour. */
export function reviewLook(one: ShipPull): { label: string; color: string } {
  const decided = REVIEW_LOOK[one.pull.review];
  if (one.pull.review !== "none") return decided;
  const asked = askedOf(one);
  return asked.length === 0
    ? { label: "Not asked", color: decided.color }
    : { label: `Asked: ${asked.join(", ")}`, color: "var(--c-state-question)" };
}

export type PlanOptions = {
  /** The user chose to merge without a second review. */
  skipReview: boolean;
  repoName: (pull: WorkPullRequest) => string;
};

/** Where the task stands and the one next thing to do. */
export function planOf(pulls: readonly ShipPull[], options: PlanOptions): Plan {
  const { repoName } = options;
  if (pulls.length === 0) {
    return {
      at: "none",
      title: "No pull request yet",
      text: "Open them as drafts once the task is in review, here or from Changes. Then ready, review and merge them here.",
      tone: "waiting",
    };
  }
  const active = pulls.filter((one) => isInFlight(one.pull.state));
  if (active.length === 0) {
    const merged = pulls.some((one) => one.pull.state === "merged");
    return merged
      ? {
          at: "deploy",
          title: "Merged",
          text: "Every pull request is merged. Deploying is not available yet: Calin does not know when a deployment starts or is live.",
          tone: "done",
          action: "cleanup",
        }
      : {
          at: "none",
          title: "Every pull request is closed",
          text: "Nothing is left to merge.",
          tone: "done",
          action: "cleanup",
        };
  }

  const drafts = active.filter((one) => one.pull.state === "draft");
  const failing = (list: readonly ShipPull[]) =>
    list.filter((one) => one.pull.checks === "failing");
  const running = (list: readonly ShipPull[]) =>
    list.filter((one) => one.pull.checks === "pending");

  if (drafts.length > 0) {
    const bad = failing(drafts);
    if (bad.length > 0) {
      return {
        at: "ready",
        title: "Fix the CI first",
        text: `CI is failing on ${names(bad, repoName)}. A draft is marked ready once its CI passes.`,
        tone: "waiting",
      };
    }
    const slow = running(drafts);
    if (slow.length > 0) {
      return {
        at: "ready",
        title: "Wait for the CI",
        text: `CI is still running on ${names(slow, repoName)}. A draft is marked ready once its CI passes.`,
        tone: "waiting",
      };
    }
    return {
      at: "ready",
      title: "Next: mark the pull requests ready",
      text: `${drafts.length === 1 ? "1 pull request is a draft." : `${drafts.length} pull requests are drafts.`} ${ciSentence(drafts, repoName)}`,
      tone: "info",
      action: "ready",
    };
  }

  const changes = active.filter((one) => one.pull.review === "changes_requested");
  if (changes.length > 0) {
    return {
      at: "review",
      title: "Changes requested",
      text: `A reviewer asked for changes on ${names(changes, repoName)}. Fix them, then ask for a review again.`,
      tone: "waiting",
    };
  }
  const unapproved = active.filter((one) => one.pull.review !== "approved");
  if (unapproved.length > 0 && !options.skipReview) {
    const unasked = unapproved.filter((one) => askedOf(one).length === 0);
    if (unasked.length > 0) {
      return {
        at: "review",
        title: "Next: second review",
        text: `Ask someone other than the author to review ${names(unasked, repoName)}.`,
        tone: "info",
        action: "review",
      };
    }
    const who = [...new Set(unapproved.flatMap(askedOf))].join(", ");
    return {
      at: "review",
      title: "Second review: waiting",
      text: `The review is pending: ${who} has not approved ${names(unapproved, repoName)} yet.`,
      tone: "waiting",
    };
  }

  const bad = failing(active);
  if (bad.length > 0) {
    return {
      at: "merge",
      title: "Fix the CI before merging",
      text: `CI is failing on ${names(bad, repoName)}.`,
      tone: "waiting",
    };
  }
  const slow = running(active);
  if (slow.length > 0) {
    return {
      at: "merge",
      title: "Wait for the CI",
      text: `CI is still running on ${names(slow, repoName)}. Merging waits for it.`,
      tone: "waiting",
    };
  }
  if (allowedMethods(active).length === 0) {
    return {
      at: "merge",
      title: "No merge method in common",
      text: `The repos of ${names(active, repoName)} allow no one merge method in common. Merge them one by one from their pull request.`,
      tone: "waiting",
    };
  }
  const reviewed = unapproved.length === 0 ? "The second review approves." : "No second review.";
  return {
    at: "merge",
    title: "Ready to merge",
    text: `${ciSentence(active, repoName)} ${reviewed} Merge order: ${active.map((one) => repoName(one.pull)).join(", ")}.`,
    tone: "info",
    action: "merge",
  };
}

/** How each step shows in its chip: done, the one the task is at, or still ahead. */
export function stepStates(
  plan: Plan,
  pulls: readonly ShipPull[],
): Record<Step, "done" | "now" | "next"> {
  const at = plan.at === "none" ? -1 : STEPS.indexOf(plan.at);
  const merged = pulls.length > 0 && pulls.every((one) => !isInFlight(one.pull.state));
  const states = {} as Record<Step, "done" | "now" | "next">;
  STEPS.forEach((step, index) => {
    // A merged task has been through ready, review and merge; Deploy is the one still ahead.
    const passed = merged ? step !== "deploy" : index < at;
    states[step] = passed ? "done" : index === at ? "now" : "next";
  });
  return states;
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

/** The people who can be asked for a review: those already named on the task's pull requests. */
export function reviewerChoices(pulls: readonly ShipPull[]): string[] {
  const seen = new Set<string>();
  for (const one of pulls) {
    for (const login of askedOf(one)) seen.add(login);
    for (const review of one.detail?.reviews ?? []) {
      if (review.author !== null) seen.add(review.author);
    }
  }
  return [...seen];
}

/**
 * Whether the server's `/reviewers` accepts this text: a GitHub login (letters, digits and inner
 * hyphens, at most 39) or `org/team`. The server checks again; this saves a round trip.
 */
export function isReviewer(text: string): boolean {
  const login = (part: string) =>
    part.length > 0 &&
    part.length <= 39 &&
    !part.startsWith("-") &&
    !part.endsWith("-") &&
    /^[A-Za-z0-9-]+$/.test(part);
  const [first, team, ...rest] = text.split("/");
  if (rest.length > 0) return false;
  if (team === undefined) return login(first);
  return login(first) && team.length > 0 && team.length <= 100 && /^[A-Za-z0-9._-]+$/.test(team);
}
