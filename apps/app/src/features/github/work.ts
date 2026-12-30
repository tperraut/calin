// What the GitHub page and the left panel's counts read: every repo's open pull requests and
// issues, from the server. One store per API client, so the section on the left and the page
// share one set of requests.
import type { Api } from "@calin/client/api/http";
import type { GithubLimit } from "@calin/client/gen/GithubLimit";
import type { IssueDetail } from "@calin/client/gen/IssueDetail";
import type { ProjectProblem } from "@calin/client/gen/ProjectProblem";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { PullRequestDiff } from "@calin/client/gen/PullRequestDiff";
import type { RepoProblem } from "@calin/client/gen/RepoProblem";
import type { WorkIssue } from "@calin/client/gen/WorkIssue";
import type { WorkIssues } from "@calin/client/gen/WorkIssues";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { createSignal } from "solid-js";
import { messageOf } from "../../app/errors";
import { copilotReviews, copilotWaitAfter, copilotWaitFrom, type CopilotWait } from "./merge";
import { failingName, ownerRepoOf, repoKeyOf, shortRepo } from "./model";

export type WorkApi = Pick<
  Api,
  "listWorkIssues" | "listWorkPullRequests" | "getPullRequest" | "listRepos"
>;

export type WorkStore = ReturnType<typeof createWork>;

/** How often the page asks again while it is open (the server's own poll is slower). */
export const REFRESH_MS = 30_000;

/** When a list was read from GitHub, and when it is read again: Unix milliseconds. */
export type ReadTimes = { at: number; next: number | undefined };

/** The server writes an absent field as `null`, which the generated types leave out. */
const present = <V>(field: V | null | undefined): V | undefined => field ?? undefined;

type Listing<Item> = {
  items: readonly Item[];
  problems: readonly RepoProblem[];
  updated_at: number;
  github_limit?: GithubLimit;
};

/**
 * The listing, with the rows on screen of each repo the server has nothing of: it could not read
 * the repo and kept no row (it restarted, or keeps another list only).
 */
export function withRowsKept<Item extends { repo_id: string }, List extends Listing<Item>>(
  list: List,
  shown: readonly Item[],
  shownAt: number | undefined,
): List {
  if (shownAt === undefined || shown.length === 0) return list;
  const answered = new Set(list.items.map((item) => item.repo_id));
  const failed = new Set(
    list.problems.filter((one) => typeof one.kept_at !== "number").map((one) => one.repo_id),
  );
  // At the limit no repo has a problem of its own, and one that was never read has no row.
  const limited = present(list.github_limit)?.reached === true;
  const kept = shown.filter(
    (item) => !answered.has(item.repo_id) && (limited || failed.has(item.repo_id)),
  );
  if (kept.length === 0) return list;
  const keptRepos = new Set(kept.map((item) => item.repo_id));
  return {
    ...list,
    items: [...list.items, ...kept],
    problems: list.problems.map((one) =>
      failed.has(one.repo_id) && keptRepos.has(one.repo_id) ? { ...one, kept_at: shownAt } : one,
    ),
    updated_at: list.updated_at === 0 ? shownAt : Math.min(list.updated_at, shownAt),
  };
}

type PullRef = Pick<WorkPullRequest, "repo_id" | "number">;

const itemKey = (repoId: string, number: number): string => `${repoId}#${number}`;

const pullKey = (pull: PullRef & Pick<WorkPullRequest, "updated_at">): string =>
  `${itemKey(pull.repo_id, pull.number)}@${pull.updated_at}`;

/** The map with this entry, or without it when `value` is `undefined`; the same map if unchanged. */
function withEntry<V>(
  known: ReadonlyMap<string, V>,
  key: string,
  value: V | undefined,
): ReadonlyMap<string, V> {
  if (known.get(key) === value) return known;
  const next = new Map(known);
  if (value === undefined) next.delete(key);
  else next.set(key, value);
  return next;
}

/** When a listing was read; `undefined` when nothing of it ever was. */
const readAt = (list: { updated_at: number }): number | undefined =>
  list.updated_at === 0 ? undefined : list.updated_at;

const timesOf = (list: { updated_at: number; next_read_at?: number }): ReadTimes | undefined => {
  const at = readAt(list);
  return at === undefined ? undefined : { at, next: present(list.next_read_at) };
};

export function createWork(api: WorkApi) {
  const [pulls, setPulls] = createSignal<readonly WorkPullRequest[] | undefined>();
  const [issues, setIssues] = createSignal<readonly WorkIssue[] | undefined>();
  const [viewer, setViewer] = createSignal<string | undefined>();
  const [pullProblems, setPullProblems] = createSignal<readonly RepoProblem[]>([]);
  const [issueProblems, setIssueProblems] = createSignal<readonly RepoProblem[]>([]);
  // True once the server read the settings' project: only then do the issues have a Sprint and
  // a Priority column.
  const [projectFields, setProjectFields] = createSignal(false);
  // Why a project the settings name could not be read, said once above the issues.
  const [projectProblem, setProjectProblem] = createSignal<ProjectProblem | undefined>();
  // True while only the viewer's own issues are shown and the full list is still on its way.
  const [othersLoading, setOthersLoading] = createSignal(false);
  // Whether GitHub's hourly budget keeps the server from asking, as each list last said, and
  // when each list was read: the lists then show what was kept.
  const [pullLimit, setPullLimit] = createSignal<GithubLimit | undefined>();
  const [issueLimit, setIssueLimit] = createSignal<GithubLimit | undefined>();
  const [pullTimes, setPullTimes] = createSignal<ReadTimes | undefined>();
  const [issueTimes, setIssueTimes] = createSignal<ReadTimes | undefined>();
  const [error, setError] = createSignal<string | undefined>();
  const [names, setNames] = createSignal<ReadonlyMap<string, string>>(new Map());
  // The first failing check's name of a failing pull request, found once per change of it.
  const [failing, setFailing] = createSignal<ReadonlyMap<string, string>>(new Map());
  // `owner/repo` of each catalog repo, as far as the lists say: a pull request names it, and so
  // does the link of an issue on github.com. An issue of a repo with neither has the catalog id.
  const [repositories, setRepositories] = createSignal<ReadonlyMap<string, string>>(new Map());
  // Re-run CI was asked for a pull request: the checks as they were then. The button stays
  // greyed until the checks differ from this.
  const [rerunAsked, setRerunAsked] = createSignal<ReadonlyMap<string, string>>(new Map());
  // The Copilot reviews that are running, by pull request.
  const [copilotWaits, setCopilotWaits] = createSignal<ReadonlyMap<string, CopilotWait>>(new Map());
  // The newest thing known of each pull request, by when it began: reads can land out of order.
  // `reviews` are the Copilot reviews any of them showed: a later read can leave one out.
  const latest = new Map<
    string,
    { began: number; detail: PullRequestDetail; reviews: ReadonlySet<string> }
  >();
  let clock = 0;
  const asked = new Set<string>();
  const pullDetails = new Map<string, PullRequestDetail>();
  const issueDetails = new Map<string, IssueDetail>();
  const pullDiffs = new Map<string, PullRequestDiff>();
  let inFlight: Promise<void> | undefined;
  // Who needs every issue, not only the viewer's own: the Issues table when "All" is chosen, the
  // search. Asking for every issue costs GitHub a read per repo, so nobody else asks for it.
  const wantsEvery = new Set<string>();
  // The issues shown are everyone's, not only the viewer's.
  let showingEvery = false;
  // Someone began to need every issue while a read was under way: read again when it ends.
  let again = false;
  // The server could not say who the viewer is: "Mine" is no list, so every issue is read.
  let noViewer = false;

  /** One request per failing pull request whose read did not name the check. */
  const findFailing = (list: readonly WorkPullRequest[]): void => {
    for (const pull of list) {
      const key = pullKey(pull);
      if (pull.checks !== "failing" || typeof pull.failing_check === "string" || asked.has(key))
        continue;
      asked.add(key);
      api.getPullRequest(pull.repo_id, pull.number).then(
        (detail) => {
          const name = failingName(detail.checks);
          if (name !== undefined) setFailing((known) => new Map(known).set(key, name));
        },
        () => asked.delete(key),
      );
    }
  };

  // The lists as last read, kept apart from the signals: a signal read right after it was set
  // still has its old value in Solid 2.
  let pullItems: readonly WorkPullRequest[] = [];
  let issueItems: readonly WorkIssue[] = [];
  let pullsReadAt: number | undefined;
  let issuesReadAt: number | undefined;

  const learnRepositories = (): void => {
    const found = new Map<string, string>();
    for (const issue of issueItems) {
      const key = ownerRepoOf(issue.issue.url);
      if (key !== undefined) found.set(issue.repo_id, key);
    }
    for (const pull of pullItems) {
      if (pull.repository !== undefined) found.set(pull.repo_id, pull.repository);
    }
    setRepositories(found);
  };

  const learnViewer = (login: string | null | undefined): void => {
    if (present(login) !== undefined) setViewer(present(login));
  };

  const showIssues = (answer: WorkIssues, every: boolean): void => {
    const list = withRowsKept(answer, issueItems, issuesReadAt);
    issueItems = list.items;
    issuesReadAt = readAt(list);
    showingEvery = every;
    setIssues(list.items);
    learnViewer(list.viewer);
    setIssueProblems(list.problems);
    setIssueLimit(present(list.github_limit));
    setIssueTimes(timesOf(list));
    setProjectFields(list.project_fields === true);
    setProjectProblem(list.project_problem);
    learnRepositories();
  };

  /**
   * The viewer's own issues are one search on the server; every issue is a read per repo, so it
   * is asked for only while someone needs it. The first time, the viewer's own come alone and
   * show at once. When nobody knows who the viewer is, "Mine" cannot be chosen, so every issue
   * is read.
   */
  const loadIssues = async (): Promise<void> => {
    if (wantsEvery.size === 0 && !noViewer) {
      const mine = await api.listWorkIssues({ assignee: "me" });
      showIssues(mine, false);
      noViewer = present(mine.viewer) === undefined;
      if (!noViewer) return;
    }
    // The rows of a smaller list stay until the full one replaces them.
    setOthersLoading(!showingEvery);
    try {
      showIssues(await api.listWorkIssues(), true);
    } finally {
      setOthersLoading(false);
    }
  };

  const loadPulls = async (): Promise<void> => {
    const [answer, repos] = await Promise.all([
      api.listWorkPullRequests(),
      api.listRepos().catch(() => []),
    ]);
    const pullList = withRowsKept(answer, pullItems, pullsReadAt);
    pullItems = pullList.items;
    pullsReadAt = readAt(pullList);
    setPulls(pullList.items);
    learnViewer(pullList.viewer);
    setPullProblems(pullList.problems);
    setPullLimit(present(pullList.github_limit));
    setPullTimes(timesOf(pullList));
    setNames(new Map(repos.map((repo) => [repo.id, repo.name])));
    learnRepositories();
    if (present(pullList.github_limit) === undefined) findFailing(pullList.items);
  };

  const load = async (): Promise<void> => {
    try {
      await Promise.all([loadIssues(), loadPulls()]);
      setError(undefined);
    } catch (problem) {
      setError(messageOf(problem));
    }
  };

  const refresh = (): Promise<void> => {
    inFlight ??= load().finally(() => {
      inFlight = undefined;
      if (again) {
        again = false;
        void refresh();
      }
    });
    return inFlight;
  };

  const repoKey = (item: { repo_id: string; repository?: string }): string =>
    repoKeyOf({ ...item, repository: item.repository ?? repositories().get(item.repo_id) });

  return {
    /** Open and draft pull requests of every repo; `undefined` until the first answer. */
    pulls,
    /** Open issues of every repo; `undefined` until the first answer. */
    issues,
    /** The signed-in GitHub login, once the server says it: what "mine" means. */
    viewer,
    /** Repos GitHub could not be asked about, with why. */
    problems: (): readonly RepoProblem[] => [...pullProblems(), ...issueProblems()],
    /** Whether the issues have the settings' project's fields (Status, Sprint, Priority) to show. */
    projectFields,
    /** Why they have not, when the settings name a project that could not be read. */
    projectProblem,
    /** Whether the issues shown are the viewer's own only, the others still being read. */
    othersLoading,
    /** Why the lists could not be read, until they can. */
    error,
    /** The limit GitHub's budget puts on the server now, when it does: the reached one first. */
    limit: (): GithubLimit | undefined => {
      const [pull, issue] = [pullLimit(), issueLimit()];
      return pull?.reached ? pull : issue?.reached ? issue : (pull ?? issue);
    },
    /** Of one list, or of the one read longest ago; `undefined` until the first answer. */
    readTimes: (list?: "issues" | "pulls"): ReadTimes | undefined => {
      const known = [
        ...(list === "issues" ? [] : [pullTimes()]),
        ...(list === "pulls" ? [] : [issueTimes()]),
      ].filter((times) => times !== undefined);
      return known.sort((a, b) => a.at - b.at)[0];
    },
    /** Asks again; a call while one runs shares it. */
    refresh,
    async refreshAfterChange(): Promise<void> {
      await inFlight;
      await refresh();
    },
    /**
     * `who` needs every issue (`yes`), or no longer does. The server reads each repo for them,
     * so the lists ask for them only while someone does.
     */
    needEveryIssue(who: string, yes: boolean): void {
      const was = wantsEvery.size > 0;
      if (yes) wantsEvery.add(who);
      else wantsEvery.delete(who);
      if (yes && !was && !showingEvery) {
        if (inFlight === undefined) void refresh();
        else again = true;
      }
    },
    /** The repo as `owner/repo` when known, else its catalog id: what `?preview=` carries. */
    repoKey,
    /** The repo as the page names it: its catalog name, else the end of `owner/repo`. */
    repoName(item: { repo_id: string; repository?: string }): string {
      return names().get(item.repo_id) ?? shortRepo(repoKey(item));
    },
    /** What the checks said when Re-run CI was asked for this pull request; `undefined` if not. */
    rerunAskedAt(repoId: string, number: number): string | undefined {
      return rerunAsked().get(itemKey(repoId, number));
    },
    /** Notes that Re-run CI was asked (`signature`), or that the checks changed since (none). */
    setRerunAsked(repoId: string, number: number, signature: string | undefined): void {
      setRerunAsked((known) => withEntry(known, itemKey(repoId, number), signature));
    },
    /** Whether Copilot reviews this pull request now, as far as the clicks and the reads say. */
    copilotReviewing: (pull: PullRef): boolean =>
      copilotWaits().has(itemKey(pull.repo_id, pull.number)),
    /**
     * Notes that GitHub took the request for a Copilot review of a pull request that was read:
     * what began to be read before this says nothing about that review.
     */
    startCopilotWait(pull: PullRef): void {
      const key = itemKey(pull.repo_id, pull.number);
      const last = latest.get(key);
      if (last === undefined) return;
      latest.set(key, { ...last, began: ++clock });
      setCopilotWaits((known) => withEntry(known, key, copilotWaitFrom(last.detail, last.reviews)));
    },
    /**
     * Reads a pull request in full, and follows what it says about its Copilot review. Resolves
     * to the newest thing known, when that began after this read.
     */
    async readPull(repo: string, number: number): Promise<PullRequestDetail> {
      const began = ++clock;
      const detail = await api.getPullRequest(repo, number);
      const key = itemKey(detail.pull_request.repo_id, number);
      const last = latest.get(key);
      if (last !== undefined && last.began > began) return last.detail;
      const reviews = new Set([...(last?.reviews ?? []), ...copilotReviews(detail)]);
      latest.set(key, { began, detail, reviews });
      setCopilotWaits((known) => withEntry(known, key, copilotWaitAfter(known.get(key), detail)));
      return detail;
    },
    /**
     * The last detail read of a pull request or an issue, by `?preview=` address (`repoKey#number`):
     * a preview that opens again shows it at once and reads again behind it.
     */
    lastPull: (address: string): PullRequestDetail | undefined => pullDetails.get(address),
    lastIssue: (address: string): IssueDetail | undefined => issueDetails.get(address),
    keepPull: (address: string, detail: PullRequestDetail): void =>
      void pullDetails.set(address, detail),
    keepIssue: (address: string, detail: IssueDetail): void =>
      void issueDetails.set(address, detail),
    /** The last diff read of a pull request, by the same address: shown at once, read again. */
    lastDiff: (address: string): PullRequestDiff | undefined => pullDiffs.get(address),
    keepDiff: (address: string, diff: PullRequestDiff): void => void pullDiffs.set(address, diff),
    /** The failing check of a pull request, once known. */
    failingCheck(pull: WorkPullRequest): string | undefined {
      return present(pull.failing_check) ?? failing().get(pullKey(pull));
    },
  };
}

const stores = new WeakMap<WorkApi, WorkStore>();

/** The store of this API client: the section on the left and the page read the same one. */
export function workStoreOf(api: WorkApi): WorkStore {
  let store = stores.get(api);
  if (store === undefined) {
    store = createWork(api);
    stores.set(api, store);
  }
  return store;
}
