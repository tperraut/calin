// What the GitHub page and the Ship tool say about issues, pull requests and CI: words, colours,
// and the small rules that tie the lists together. Pure; the screens only draw it.
import type { CheckState } from "@calin/client/gen/CheckState";
import type { CiCheck } from "@calin/client/gen/CiCheck";
import type { CiRun } from "@calin/client/gen/CiRun";
import type { IssueState } from "@calin/client/gen/IssueState";
import type { LinkedSession } from "@calin/client/gen/LinkedSession";
import type { PullRequestState } from "@calin/client/gen/PullRequestState";
import type { ReviewState } from "@calin/client/gen/ReviewState";
import type { WorkIssue } from "@calin/client/gen/WorkIssue";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";

type Look = { label: string; color: string };

/** Pull request states keep GitHub's colours (README "Colours"). */
export const PULL_LOOK: Readonly<Record<PullRequestState, Look>> = {
  draft: { label: "Draft", color: "var(--c-gh-draft)" },
  open: { label: "Open", color: "var(--c-gh-open)" },
  merged: { label: "Merged", color: "var(--c-gh-merged)" },
  closed: { label: "Closed", color: "var(--c-gh-closed)" },
};

export const ISSUE_LOOK: Readonly<Record<IssueState, Look>> = {
  open: PULL_LOOK.open,
  closed: PULL_LOOK.closed,
};

/** What a pull request's review says: GitHub's decision, as a few words. */
export const REVIEW_LOOK: Readonly<Record<ReviewState, Look>> = {
  none: { label: "No review", color: "var(--c-muted)" },
  approved: { label: "Approved", color: "var(--c-state-done)" },
  changes_requested: { label: "Changes requested", color: "var(--c-state-question)" },
};

/** The CI result of a check or a run, for the drawer's list (README: passed, failed, running). */
export const RUN_LOOK: Readonly<Record<CiCheck["state"], Look>> = {
  success: { label: "passed", color: "var(--c-state-done)" },
  failure: { label: "failed", color: "var(--c-state-error)" },
  in_progress: { label: "running", color: "var(--c-state-question)" },
  queued: { label: "queued", color: "var(--c-state-question)" },
  cancelled: { label: "cancelled", color: "var(--c-muted)" },
  skipped: { label: "skipped", color: "var(--c-muted)" },
  neutral: { label: "neutral", color: "var(--c-muted)" },
};

/** Open and draft pull requests are the ones still in flight. */
export const isInFlight = (state: PullRequestState): boolean =>
  state === "open" || state === "draft";

/** The repo of an item as `owner/repo` when the server says so, else its catalog id. */
export const repoKeyOf = (item: { repo_id: string; repository?: string }): string =>
  item.repository ?? item.repo_id;

/** `owner/repo` from a github.com link of an issue or a pull request; else `undefined`. */
export function ownerRepoOf(url: string): string | undefined {
  try {
    const link = new URL(url);
    const [owner, repo] = link.pathname.split("/").filter((part) => part !== "");
    return link.hostname === "github.com" && owner !== undefined && repo !== undefined
      ? `${owner}/${repo}`
      : undefined;
  } catch {
    return undefined;
  }
}

/** `?preview=` of an item: its repo, then its number. */
export const previewParam = (repoKey: string, number: number): string => `${repoKey}/${number}`;

/** The repo and number a `?preview=` names; `undefined` when it is not of that shape. */
export function parsePreview(param: string): { repoKey: string; number: number } | undefined {
  const at = param.lastIndexOf("/");
  const text = param.slice(at + 1);
  if (at <= 0 || !/^[1-9][0-9]{0,9}$/.test(text)) return undefined;
  return { repoKey: param.slice(0, at), number: Number(text) };
}

/** A link GitHub gave, only when it is a web address: it is outside input. */
export function safeUrl(url: string | null | undefined): string | undefined {
  return url !== null && url !== undefined && /^https?:\/\//i.test(url) ? url : undefined;
}

/** The repo's short name: the part of `owner/repo` after the slash. */
export const shortRepo = (key: string): string => key.slice(key.lastIndexOf("/") + 1);

/** The pull requests that share a task with the issue: how a task ties them together. */
export function linkedPulls(
  issue: Pick<WorkIssue, "sessions">,
  pulls: readonly WorkPullRequest[],
): WorkPullRequest[] {
  const tasks = new Set(issue.sessions.map((session) => session.session_id));
  return pulls.filter((pull) => pull.sessions.some((session) => tasks.has(session.session_id)));
}

/** The checks that failed, in the order GitHub lists them. */
export const failedChecks = (checks: readonly CiCheck[]): CiCheck[] =>
  checks.filter((check) => check.state === "failure");

/** The first failing check's name: what the table says beside a failing CI mark. */
export const failingName = (checks: readonly CiCheck[]): string | undefined =>
  failedChecks(checks)[0]?.name;

/** Whether the combined state means the checks are done and bad. */
export const isFailing = (state: CheckState): boolean => state === "failing";

/**
 * The runs of a pull request that failed: CI is re-run by run. A run names its pull request when
 * GitHub could tell; else it counts only when a pull request started it, from this branch and not
 * from the repo's base branch (a fork's head may carry that name), so a deploy or a nightly run
 * of the base is never re-run by mistake.
 */
export function failedRunsOf(
  runs: readonly CiRun[],
  pull: Pick<WorkPullRequest, "repo_id" | "number" | "branch" | "base">,
): CiRun[] {
  return runs.filter(
    (run) =>
      run.repo_id === pull.repo_id &&
      run.state === "failure" &&
      (run.pull_request === pull.number ||
        (run.pull_request === null &&
          run.event === "pull_request" &&
          pull.branch !== null &&
          run.branch === pull.branch &&
          run.branch !== pull.base)),
  );
}

/** What the checks said, in one string: when it changes, the checks changed. */
export const checksSignature = (checks: readonly CiCheck[]): string =>
  checks.map((check) => `${check.name}:${check.state}`).join("|");

/** The task a row names: the first linked session, and how many others share the item. */
export function firstTask(
  sessions: readonly LinkedSession[],
): { session: LinkedSession; more: number } | undefined {
  const [session, ...rest] = sessions;
  return session === undefined ? undefined : { session, more: rest.length };
}

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

/** When something happened, as a few words ("5 min ago", "2 d ago"); a date after a month. */
export function agoOf(then: number, now: number = Date.now()): string {
  const age = Math.max(0, now - then);
  if (age < MINUTE) return "just now";
  if (age < HOUR) return `${Math.floor(age / MINUTE)} min ago`;
  if (age < DAY) return `${Math.floor(age / HOUR)} h ago`;
  if (age < 30 * DAY) return `${Math.floor(age / DAY)} d ago`;
  return new Date(then).toISOString().slice(0, 10);
}

/** How a list is ordered: by creation or by last update, newest or oldest first. */
export type SortKey = "updated-desc" | "updated-asc" | "created-desc" | "created-asc";

export const SORT_LABEL: Readonly<Record<SortKey, string>> = {
  "updated-desc": "Recently updated",
  "updated-asc": "Least recently updated",
  "created-desc": "Newest",
  "created-asc": "Oldest",
};

/** What narrows and orders one table: the same for issues and pull requests. */
export type ListView = {
  /** Only what is assigned to me or written by me. */
  mine: boolean;
  /** Only what carries this label. */
  label?: string;
  sort: SortKey;
};

/** The server's own order: most recently updated first, nothing filtered. */
export const DEFAULT_VIEW: ListView = { mine: false, sort: "updated-desc" };

/** A view read back from storage, field by field: it may come from another build. */
export function parseView(stored: unknown): ListView {
  if (typeof stored !== "object" || stored === null) return DEFAULT_VIEW;
  const raw = stored as Record<string, unknown>;
  const sort = Object.keys(SORT_LABEL).find((key) => key === raw.sort) as SortKey | undefined;
  return {
    mine: raw.mine === true,
    ...(typeof raw.label === "string" && raw.label !== "" ? { label: raw.label } : {}),
    sort: sort ?? DEFAULT_VIEW.sort,
  };
}

/** What an item of either table says that the view reads. */
export type Listed = {
  author?: string | null;
  assignees?: readonly string[];
  labels?: readonly string[];
  created_at?: number;
  updated_at: number;
};

const sameLogin = (a: string, b: string): boolean => a.toLowerCase() === b.toLowerCase();

/** Whether an item is mine: assigned to the viewer or written by them. Nobody's when unknown. */
export const isMine = (item: Listed, viewer: string | undefined): boolean =>
  viewer !== undefined &&
  ((item.author != null && sameLogin(item.author, viewer)) ||
    (item.assignees ?? []).some((login) => sameLogin(login, viewer)));

/**
 * The items the view keeps, in its order. The sort is stable, so equal dates keep the server's
 * order; an item without the date asked for goes last either way.
 */
export function narrow<T>(
  items: readonly T[],
  view: ListView,
  viewer: string | undefined,
  of: (item: T) => Listed,
): T[] {
  const [by, direction] = view.sort.split("-") as ["created" | "updated", "asc" | "desc"];
  const when = (item: T): number | undefined =>
    by === "created" ? of(item).created_at : of(item).updated_at;
  const sign = direction === "asc" ? 1 : -1;
  return items
    .filter((item) => !view.mine || isMine(of(item), viewer))
    .filter((item) => view.label === undefined || (of(item).labels ?? []).includes(view.label))
    .sort((a, b) => {
      const [x, y] = [when(a), when(b)];
      if (x === undefined || y === undefined)
        return Number(x === undefined) - Number(y === undefined);
      return (x - y) * sign;
    });
}

/** Every label the items carry, once each, in alphabetical order. */
export const labelsIn = <T>(items: readonly T[], of: (item: T) => Listed): string[] =>
  [...new Set(items.flatMap((item) => of(item).labels ?? []))].sort((a, b) => a.localeCompare(b));
