import type { MergeMethod } from "@calin/client/gen/MergeMethod";
import type { RunState } from "@calin/client/gen/RunState";
import type { WorkKind } from "@calin/client/gen/WorkKind";
import type { WorkReviewState } from "@calin/client/gen/WorkReviewState";
import type { Look } from "./status";

// The Work page's words and addresses (GitHub work spec, section 2).

export type WorkTab = "issues" | "pulls" | "ci" | "project";

export const workTabs: readonly { id: WorkTab; label: string }[] = [
  { id: "pulls", label: "Pull requests" },
  { id: "issues", label: "Issues" },
  { id: "ci", label: "CI" },
];

/** Shown only when the settings name a GitHub project (section 5). */
export const projectTab: { id: WorkTab; label: string } = { id: "project", label: "Project" };

/** The tab an address names; pull requests when it names none or one this build does not know. */
export const workTabFrom = (value: unknown): WorkTab =>
  [...workTabs, projectTab].find((tab) => tab.id === value)?.id ?? "pulls";

/** Where one issue or pull request is shown in full. */
export function workItemPath(repoId: string, kind: WorkKind, number: number): string {
  const segment = kind === "issue" ? "issue" : "pull";
  return `/work/${encodeURIComponent(repoId)}/${segment}/${number}`;
}

/** `/work`, with the tab and the repo filter when they are not the defaults. */
export function workPath(tab: WorkTab, repoId: string | undefined): string {
  const params = new URLSearchParams();
  if (tab !== "pulls") params.set("tab", tab);
  if (repoId !== undefined) params.set("repo", repoId);
  const query = params.toString();
  return query === "" ? "/work" : `/work?${query}`;
}

const runLooks: Record<RunState, Look> = {
  queued: { label: "Queued", tone: "neutral" },
  in_progress: { label: "Running", tone: "active" },
  success: { label: "Passed", tone: "success" },
  failure: { label: "Failed", tone: "danger" },
  cancelled: { label: "Cancelled", tone: "neutral" },
  skipped: { label: "Skipped", tone: "neutral" },
  neutral: { label: "Neutral", tone: "neutral" },
};

/** A run's or a check's state in a word; one a newer server sends shows under its wire name. */
export const runLook = (state: RunState): Look =>
  runLooks[state] ?? { label: state, tone: "neutral" };

const reviewWords: Record<WorkReviewState, Look> = {
  approved: { label: "Approved", tone: "success" },
  changes_requested: { label: "Changes requested", tone: "attention" },
  commented: { label: "Commented", tone: "neutral" },
  dismissed: { label: "Dismissed", tone: "neutral" },
  pending: { label: "Pending", tone: "neutral" },
};

export const workReviewLook = (state: WorkReviewState): Look =>
  reviewWords[state] ?? { label: state, tone: "neutral" };

/** A number from an address: a positive whole number, else undefined. */
export function itemNumber(text: string | undefined): number | undefined {
  if (text === undefined || !/^[1-9][0-9]{0,9}$/.test(text)) return undefined;
  return Number(text);
}

/** Merge commit first: the method a merge dialog preselects (GitHub work spec, section 3). */
const MERGE_ORDER: readonly MergeMethod[] = ["merge", "squash", "rebase"];

/**
 * The method a merge dialog preselects: a merge commit, unless the repo is known not to allow
 * it; then the first it allows, with why. Unknown (empty) allows every method.
 */
export function preselectedMethod(allowed: readonly MergeMethod[] | undefined): {
  method: MergeMethod;
  why?: string;
} {
  if (!allowed || allowed.length === 0 || allowed.includes("merge")) return { method: "merge" };
  const method = MERGE_ORDER.find((one) => allowed.includes(one)) ?? "merge";
  return { method, why: "This repo does not allow merge commits." };
}
