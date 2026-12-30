// What the GitHub page says about issues, pull requests and CI: words, colours,
// and the small rules that tie the lists together. Pure; the screens only draw it.
import type { CheckState } from "@calin/client/gen/CheckState";
import type { ChoiceColor } from "@calin/client/gen/ChoiceColor";
import type { CiCheck } from "@calin/client/gen/CiCheck";
import type { CiRun } from "@calin/client/gen/CiRun";
import type { IssueState } from "@calin/client/gen/IssueState";
import type { LinkedSession } from "@calin/client/gen/LinkedSession";
import type { PullRequestState } from "@calin/client/gen/PullRequestState";
import type { ReviewState } from "@calin/client/gen/ReviewState";
import type { WorkIssue } from "@calin/client/gen/WorkIssue";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import type { WorkReview } from "@calin/client/gen/WorkReview";
import type { WorkReviewState } from "@calin/client/gen/WorkReviewState";
import { isCopilot } from "@calin/client/work";
import { sorted, type Sort, type SortKeys } from "../../ui/sort";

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

/** The colour token of each colour GitHub gives a project's single-select option. */
export const CHOICE_COLOR: Readonly<Record<ChoiceColor, string>> = {
  gray: "var(--c-choice-gray)",
  blue: "var(--c-choice-blue)",
  green: "var(--c-choice-green)",
  yellow: "var(--c-choice-yellow)",
  orange: "var(--c-choice-orange)",
  red: "var(--c-choice-red)",
  pink: "var(--c-choice-pink)",
  purple: "var(--c-choice-purple)",
};

/** What a pull request's review says: GitHub's decision, as a few words. */
export const REVIEW_LOOK: Readonly<Record<ReviewState, Look>> = {
  none: { label: "No review", color: "var(--c-muted)" },
  approved: { label: "Approved", color: "var(--c-state-done)" },
  changes_requested: { label: "Changes requested", color: "var(--c-state-question)" },
};

/** What one review says: its verdict as a few words, in the colours of the decision above. */
export const WORK_REVIEW_LOOK: Readonly<Record<WorkReviewState, Look>> = {
  approved: REVIEW_LOOK.approved,
  changes_requested: REVIEW_LOOK.changes_requested,
  commented: { label: "Commented", color: "var(--c-muted)" },
  dismissed: { label: "Dismissed", color: "var(--c-muted)" },
  pending: { label: "Pending", color: "var(--c-muted)" },
};

/** Who wrote or was asked: a login, with Copilot under its name rather than its account's. */
export const personOf = (login: string | null | undefined): string =>
  isCopilot(login) ? "Copilot" : (login ?? "someone");

/** What tells one review of a pull request from the others. */
export const reviewKey = (review: WorkReview): string =>
  review.id ?? `${review.author}:${review.submitted_at}`;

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

/**
 * The order a state column sorts by, first to last: the life of a pull request, the need for
 * attention of its checks, the progress of its review. Not the alphabet.
 */
export const PULL_STATE_ORDER: readonly PullRequestState[] = ["draft", "open", "merged", "closed"];
export const CHECK_ORDER: readonly CheckState[] = ["failing", "pending", "passing", "none"];
export const REVIEW_ORDER: readonly ReviewState[] = ["changes_requested", "none", "approved"];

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

export const attribute = (tag: string, name: string): string | undefined =>
  new RegExp(`\\b${name}\\s*=\\s*"([^"]*)"`, "i").exec(tag)?.[1] ??
  new RegExp(`\\b${name}\\s*=\\s*'([^']*)'`, "i").exec(tag)?.[1];

/**
 * A GitHub description or comment, ready for the Markdown reader, which never makes HTML: a
 * template's HTML comments go, a picture (Markdown or `<img>`) becomes a link named after it
 * (the page loads nothing from an address a description chose), `<br>` is a new line, and the
 * tags of a folding block go while its text stays. Any other tag stays as the text it is.
 */
export function githubMarkdown(text: string): string {
  return text
    .replace(/<!--[\s\S]*?-->/g, "")
    .replace(
      /!\[([^\]]*)\]\(([^)\s]+)[^)]*\)/g,
      (_, alt: string, url: string) =>
        `[Image${alt.trim() === "" ? "" : `: ${alt.trim()}`}](${url})`,
    )
    .replace(/<img\b[^>]*>/gi, (tag) => {
      const url = safeUrl(attribute(tag, "src"));
      const alt = attribute(tag, "alt")?.trim() ?? "";
      return url === undefined ? "" : `[Image${alt === "" ? "" : `: ${alt}`}](${url})`;
    })
    .replace(/<br\s*\/?>/gi, "\n")
    .replace(/<\/?details\b[^>]*>/gi, "")
    .replace(/<summary\b[^>]*>([\s\S]*?)<\/summary>/gi, "**$1**\n")
    .trim();
}

/** The repo's short name: the part of `owner/repo` after the slash. */
export const shortRepo = (key: string): string => key.slice(key.lastIndexOf("/") + 1);

/** Whether a pull request refers to the issue `number` of the GitHub repository `repoKey`. */
export const refersTo = (pull: Pick<WorkPullRequest, "issues">, repoKey: string, number: number) =>
  (pull.issues ?? []).some(
    (one) => one.number === number && one.repository.toLowerCase() === repoKey.toLowerCase(),
  );

/**
 * The pull requests tied to the issue, each once: those that share a task with it, and those that
 * refer to it (their `issues`, read by the server from GitHub and the pull request's text).
 * `repoKey` is the issue's `owner/repo`.
 */
export function linkedPulls(
  issue: Pick<WorkIssue, "sessions"> & { issue: Pick<WorkIssue["issue"], "number"> },
  repoKey: string,
  pulls: readonly WorkPullRequest[],
): WorkPullRequest[] {
  const tasks = new Set(issue.sessions.map((session) => session.session_id));
  return pulls.filter(
    (pull) =>
      pull.sessions.some((session) => tasks.has(session.session_id)) ||
      refersTo(pull, repoKey, issue.issue.number),
  );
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

/** A reason the server words as a clause ("the token cannot…"), as a sentence. */
export const sentenceOf = (clause: string): string =>
  `${clause.charAt(0).toUpperCase()}${clause.slice(1)}${/[.!?]$/.test(clause) ? "" : "."}`;

/**
 * What a single-select choice of a project (Status, Priority) sorts by: its place among the
 * field's options, which is the board's order; its name when the server could not read that.
 */
export const choiceKey = (choice: { name: string; rank?: number } | undefined) =>
  choice?.rank ?? choice?.name;

/** What narrows and orders one table: the same for issues and pull requests. */
export type ListView = {
  /** Only what is assigned to me or written by me. */
  mine: boolean;
  /** The user chose All or Mine: a stored `mine: false` without it is an older build's default. */
  picked?: boolean;
  /** Absent: most recently updated first. */
  sort?: Sort;
};

/** Mine, most recently updated first. */
export const DEFAULT_VIEW: ListView = { mine: true };

/** A view read back from storage, field by field: it may come from another build. */
export function parseView(stored: unknown): ListView {
  if (typeof stored !== "object" || stored === null) return DEFAULT_VIEW;
  const raw = stored as Record<string, unknown>;
  const sort = raw.sort as Partial<Sort> | null | undefined;
  const valid =
    typeof sort === "object" &&
    sort !== null &&
    typeof sort.column === "string" &&
    (sort.direction === "asc" || sort.direction === "desc");
  const picked = raw.picked === true;
  return {
    mine: picked ? raw.mine === true : DEFAULT_VIEW.mine,
    ...(picked ? { picked } : {}),
    ...(valid ? { sort: { column: sort.column!, direction: sort.direction! } } : {}),
  };
}

/** GitHub's own default: most recently updated first. */
const NEWEST_FIRST: Sort = { column: "updated_at", direction: "desc" };

/** What an item of either table says that the view reads. */
export type Listed = {
  author?: string | null;
  assignees?: readonly string[];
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
 * The items the view keeps, in its order: by the column the view names when `keys` knows it,
 * else most recently updated first. The sort is stable, so equal values keep the server's order;
 * an item without the value asked for goes last either way.
 */
export function narrow<T>(
  items: readonly T[],
  view: ListView,
  viewer: string | undefined,
  of: (item: T) => Listed,
  keys: SortKeys<T> = {},
): T[] {
  // Without a known viewer nothing is "mine": the view keeps everything rather than nothing.
  const kept = items.filter(
    (item) => !view.mine || viewer === undefined || isMine(of(item), viewer),
  );
  if (view.sort !== undefined && keys[view.sort.column] !== undefined)
    return sorted(kept, view.sort, keys);
  return sorted(kept, NEWEST_FIRST, { [NEWEST_FIRST.column]: (item) => of(item).updated_at });
}
