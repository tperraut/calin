// What the GitHub page and the left panel's counts read: every repo's open pull requests and
// issues, from the server. One store per API client, so the section on the left and the page
// share one set of requests.
import type { Api } from "@calin/client/api/http";
import type { ProjectProblem } from "@calin/client/gen/ProjectProblem";
import type { RepoProblem } from "@calin/client/gen/RepoProblem";
import type { WorkIssue } from "@calin/client/gen/WorkIssue";
import type { WorkIssues } from "@calin/client/gen/WorkIssues";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { createSignal } from "solid-js";
import { messageOf } from "../../app/errors";
import { failingName, ownerRepoOf, repoKeyOf, shortRepo } from "./model";

export type WorkApi = Pick<
  Api,
  "listWorkIssues" | "listWorkPullRequests" | "getPullRequest" | "listRepos"
>;

export type WorkStore = ReturnType<typeof createWork>;

/** How often the page asks again while it is open (the server's own poll is slower). */
export const REFRESH_MS = 30_000;

const pullKey = (pull: Pick<WorkPullRequest, "repo_id" | "number" | "updated_at">): string =>
  `${pull.repo_id}#${pull.number}@${pull.updated_at}`;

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
  const asked = new Set<string>();
  let inFlight: Promise<void> | undefined;

  /** The failing check's name needs the pull request in full: one request per failing one. */
  const findFailing = (list: readonly WorkPullRequest[]): void => {
    for (const pull of list) {
      const key = pullKey(pull);
      if (pull.checks !== "failing" || asked.has(key)) continue;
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

  const showIssues = (list: WorkIssues): void => {
    issueItems = list.items;
    setIssues(list.items);
    if (list.viewer !== undefined) setViewer(list.viewer);
    setIssueProblems(list.problems);
    setProjectFields(list.project_fields === true);
    setProjectProblem(list.project_problem);
    learnRepositories();
  };

  /**
   * The first time, the viewer's own issues come alone and show at once; then every issue is
   * read in the background and replaces them. Later reads go straight to every issue, so rows
   * already shown never shrink to the viewer's own.
   */
  const loadIssues = async (): Promise<void> => {
    if (issues() === undefined) {
      setOthersLoading(true);
      // If this fails the full read below fails too, and says why.
      await api.listWorkIssues({ assignee: "me" }).then(showIssues, () => undefined);
    }
    try {
      showIssues(await api.listWorkIssues());
    } finally {
      setOthersLoading(false);
    }
  };

  const loadPulls = async (): Promise<void> => {
    const [pullList, repos] = await Promise.all([
      api.listWorkPullRequests(),
      api.listRepos().catch(() => []),
    ]);
    pullItems = pullList.items;
    setPulls(pullList.items);
    if (pullList.viewer !== undefined) setViewer(pullList.viewer);
    setPullProblems(pullList.problems);
    setNames(new Map(repos.map((repo) => [repo.id, repo.name])));
    learnRepositories();
    findFailing(pullList.items);
  };

  const load = async (): Promise<void> => {
    try {
      await Promise.all([loadIssues(), loadPulls()]);
      setError(undefined);
    } catch (problem) {
      setError(messageOf(problem));
    }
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
    /** Asks again; a call while one runs shares it. */
    refresh(): Promise<void> {
      inFlight ??= load().finally(() => {
        inFlight = undefined;
      });
      return inFlight;
    },
    /** The repo as `owner/repo` when known, else its catalog id: what `?preview=` carries. */
    repoKey,
    /** The repo as the page names it: its catalog name, else the end of `owner/repo`. */
    repoName(item: { repo_id: string; repository?: string }): string {
      return names().get(item.repo_id) ?? shortRepo(repoKey(item));
    },
    /** What the checks said when Re-run CI was asked for this pull request; `undefined` if not. */
    rerunAskedAt(repoId: string, number: number): string | undefined {
      return rerunAsked().get(`${repoId}#${number}`);
    },
    /** Notes that Re-run CI was asked (`signature`), or that the checks changed since (none). */
    setRerunAsked(repoId: string, number: number, signature: string | undefined): void {
      const key = `${repoId}#${number}`;
      setRerunAsked((known) => {
        const next = new Map(known);
        if (signature === undefined) next.delete(key);
        else next.set(key, signature);
        return next;
      });
    },
    /** The failing check of a pull request, once known. */
    failingCheck(pull: WorkPullRequest): string | undefined {
      return failing().get(pullKey(pull));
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
