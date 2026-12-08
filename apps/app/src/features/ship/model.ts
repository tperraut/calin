// What the Ship tool decides: where a task's pull requests stand, and the one next thing the user
// can do. Pure. The screen draws it and runs the action; nothing here talks to the server.
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { changesBlock, mergeBlock, names, readyBlock, type ShipPull } from "../github/merge";
import { REVIEW_LOOK, isInFlight } from "../github/model";

// The merge rules live in the github folder: the pull request preview merges with them too.
export { METHOD_LABEL, allowedMethods, defaultMethod, mergeOrder } from "../github/merge";
export type { ShipPull } from "../github/merge";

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

  if (drafts.length > 0) {
    const blocked = readyBlock(drafts, repoName);
    if (blocked !== undefined) return { ...blocked, tone: "waiting" };
    return {
      at: "ready",
      title: "Next: mark the pull requests ready",
      text: `${drafts.length === 1 ? "1 pull request is a draft." : `${drafts.length} pull requests are drafts.`} ${ciSentence(drafts, repoName)}`,
      tone: "info",
      action: "ready",
    };
  }

  const changes = changesBlock(active, repoName);
  if (changes !== undefined) return { ...changes, tone: "waiting" };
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

  const stuck = mergeBlock(active, repoName);
  if (stuck !== undefined) return { ...stuck, tone: "waiting" };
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
