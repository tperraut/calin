import { useSearchParams } from "@solidjs/router";
import {
  createEffect,
  createSignal,
  createUniqueId,
  For,
  Match,
  onSettled,
  Show,
  Switch,
  useContext,
} from "solid-js";
import { Icon } from "../components/Icon";
import { loadFailure, PageLoadFailure } from "../components/PageLoadFailure";
import { PanelTabs, tabId, tabPanelId } from "../components/PanelTabs";
import { ProjectColumns, ProjectProblem } from "../components/ProjectBoard";
import { IssueRow, PullRequestRow, RunRow, Updated } from "../components/WorkRows";
import type { ProjectView } from "@calin/client/gen/ProjectView";
import type { Repo } from "@calin/client/gen/Repo";
import type { RepoProblem } from "@calin/client/gen/RepoProblem";
import type { WorkIssues } from "@calin/client/gen/WorkIssues";
import type { WorkPullRequests } from "@calin/client/gen/WorkPullRequests";
import type { WorkRuns } from "@calin/client/gen/WorkRuns";
import { errorMessage } from "../lib/errors";
import { projectTab, type WorkTab, workTabFrom, workTabs } from "../lib/work";
import { type AppState, AppContext } from "../state/app";

/** How often the page reads the server's lists again while it is open. */
const RELOAD_MS = 60_000;

type Listed =
  | { tab: "pulls"; list: WorkPullRequests }
  | { tab: "issues"; list: WorkIssues }
  | { tab: "ci"; list: WorkRuns }
  | { tab: "project"; view: ProjectView };

type Load =
  | { status: "loading" }
  | { status: "ready"; listed: Listed }
  | { status: "error"; message: string };

/** Each tab's states, the first being what an address without one means. */
const stateChoices: Record<WorkTab, readonly { id: string; label: string }[]> = {
  pulls: [
    { id: "open", label: "Open" },
    { id: "all", label: "All" },
  ],
  issues: [
    { id: "open", label: "Open" },
    { id: "closed", label: "Closed" },
  ],
  ci: [],
  project: [],
};

async function fetchListed(
  app: AppState,
  tab: WorkTab,
  repo: string | undefined,
  state: string | undefined,
  fresh: boolean,
): Promise<Listed> {
  const query = { repo, state, fresh: fresh || undefined };
  switch (tab) {
    case "pulls":
      return { tab, list: await app.work.listWorkPullRequests(query) };
    case "issues":
      return { tab, list: await app.work.listWorkIssues(query) };
    case "ci":
      return { tab, list: await app.work.listWorkRuns({ repo, fresh: fresh || undefined }) };
    case "project":
      return { tab, view: await app.work.getProject() };
  }
}

const emptyWords: Record<WorkTab, string> = {
  pulls: "No pull requests here.",
  issues: "No issues here.",
  ci: "No CI runs here.",
  project: "",
};

function Problems(props: { problems: readonly RepoProblem[] }) {
  return (
    <Show when={props.problems.length > 0}>
      <ul class="flex flex-col gap-1 rounded-md bg-sunken p-2 text-sm" data-part="problems">
        <For each={props.problems}>
          {(problem) => (
            <li class="wrap-break-word">
              <span class="font-medium">{problem.name}</span>: {problem.problem}
            </li>
          )}
        </For>
      </ul>
    </Show>
  );
}

/**
 * `/work`: the issues, pull requests and CI runs of every GitHub repo of the
 * catalog, or of one, each with the sessions linked to it (GitHub work spec,
 * section 2). The tab, the repo and the state live in the address.
 */
/** What the address says the page shows: the tab, the repo, the state filter; and `pick` to change it. */
function createWorkAddress() {
  const [search, setSearch] = useSearchParams<{ tab: string; repo: string; state: string }>();
  const tab = (): WorkTab => workTabFrom(search.tab);
  const choices = () => stateChoices[tab()];
  return {
    tab,
    choices,
    repo: (): string | undefined => search.repo || undefined,
    state: (): string | undefined =>
      choices().find((one) => one.id === search.state)?.id ?? choices()[0]?.id,
    pick: (next: WorkPick) => setSearch(nextSearch(search, next)),
  };
}

type WorkSearch = { tab?: string; repo?: string; state?: string };
type WorkPick = { tab?: WorkTab; repo?: string; state?: string };

/** The address after a pick: another tab starts on its default state, an empty repo is all. Pure. */
export function nextSearch(search: WorkSearch, next: WorkPick): WorkSearch {
  return {
    tab: next.tab ?? search.tab,
    repo: next.repo === undefined ? search.repo : next.repo || undefined,
    state: next.tab !== undefined ? undefined : (next.state ?? search.state),
  };
}

/** The page's title and its repo filter, "All repos" first. */
function WorkHeader(props: {
  repos: readonly Repo[];
  repo: string | undefined;
  onRepo: (id: string) => void;
}) {
  const repoSelect = createUniqueId();
  return (
    <header class="flex flex-wrap items-center gap-2">
      <a href="/" aria-label="Back to sessions" class="btn btn-ghost px-0 lg:hidden">
        <span aria-hidden="true">←</span>
      </a>
      <h1 class="flex-1 text-xl font-semibold">Work</h1>
      <label for={repoSelect} class="sr-only">
        Repo
      </label>
      <select
        id={repoSelect}
        class="field h-11 max-w-48 min-w-0 px-2 lg:h-9"
        value={props.repo ?? ""}
        onChange={(event) => props.onRepo(event.currentTarget.value)}
      >
        <option value="">All repos</option>
        <For each={props.repos}>{(one) => <option value={one.id}>{one.name}</option>}</For>
      </select>
    </header>
  );
}

export default function WorkPage() {
  const app = useContext(AppContext);
  const { tab, choices, repo, state, pick } = createWorkAddress();
  // Whether the settings name a project: only then is its tab offered.
  const [hasProject, setHasProject] = createSignal(false);
  const work = createWorkLoad(app, () => [tab(), repo(), state()] as const);
  const tabs = () => (hasProject() || tab() === "project" ? [...workTabs, projectTab] : workTabs);

  onSettled(() => {
    app.loadRepos();
    app.work.getProject().then(
      (view) => setHasProject(view.configured),
      () => setHasProject(false),
    );
  });

  const repos = () => {
    const registry = app.repos();
    return registry.status === "ready" ? registry.repos.filter((one) => one.available) : [];
  };
  const repoName = (id: string): string => repos().find((one) => one.id === id)?.name ?? id;

  return (
    <section class="min-h-0 flex-1 overflow-y-auto overscroll-contain">
      <div class="mx-auto flex w-full max-w-4xl flex-col gap-3 px-3 py-3 lg:px-4 lg:py-8">
        <WorkHeader repos={repos()} repo={repo()} onRepo={(id) => pick({ repo: id })} />

        <div class="flex flex-wrap items-center gap-2 border-b border-line">
          <PanelTabs
            label="Work"
            idBase="work"
            tabs={tabs()}
            active={tab()}
            onSelect={(next) => pick({ tab: next })}
          />
        </div>

        <div
          role="tabpanel"
          id={tabPanelId("work", tab())}
          aria-labelledby={tabId("work", tab())}
          class="flex flex-col gap-2"
        >
          <WorkToolbar
            choices={choices()}
            state={state()}
            onState={(id) => pick({ state: id })}
            updatedAt={work.updatedAt()}
            now={app.now()}
            onRefresh={work.refresh}
          />
          <WorkContent
            load={work.load()}
            repoName={repoName}
            now={app.now()}
            onRetry={work.retry}
            onMoved={work.refresh}
          />
        </div>
      </div>
    </section>
  );
}

/**
 * The list the page shows, read again when `wanted` changes, every `RELOAD_MS` (the server's
 * board moves on by itself; GitHub work spec, section 4), on Retry, and on Refresh, which asks
 * GitHub again rather than the server's board.
 */
function createWorkLoad(
  app: AppState,
  wanted: () => readonly [WorkTab, string | undefined, string | undefined],
) {
  const [load, setLoad] = createSignal<Load>({ status: "loading" });
  const [attempt, setAttempt] = createSignal(0);
  let asked = 0;
  // The tab whose list is on screen: a plain value, read where no signal should be tracked.
  let shownTab: WorkTab | undefined;
  let freshNext = false;
  const retry = (): void => void setAttempt((n) => n + 1);
  onSettled(() => {
    const timer = setInterval(retry, RELOAD_MS);
    return () => clearInterval(timer);
  });
  createEffect(
    () => [...wanted(), attempt()] as const,
    ([wantedTab, wantedRepo, wantedState]) => {
      asked += 1;
      const mine = asked;
      // A refresh keeps the list on screen; another tab or filter starts afresh.
      if (shownTab !== wantedTab) setLoad({ status: "loading" });
      const fresh = freshNext;
      freshNext = false;
      fetchListed(app, wantedTab, wantedRepo, wantedState, fresh).then(
        (listed) => {
          if (mine !== asked) return;
          shownTab = listed.tab;
          setLoad({ status: "ready", listed });
        },
        (reason: unknown) =>
          mine === asked && setLoad({ status: "error", message: errorMessage(reason) }),
      );
    },
  );
  const updatedAt = () => {
    const now = load();
    return now.status === "ready" && now.listed.tab !== "project"
      ? now.listed.list.updated_at
      : undefined;
  };
  return {
    load,
    updatedAt,
    retry,
    refresh: (): void => {
      freshNext = true;
      retry();
    },
  };
}

/** The state filter of the tab, when it has one, when the list was read, and Refresh. */
function WorkToolbar(props: {
  choices: readonly { id: string; label: string }[];
  state: string | undefined;
  onState: (id: string) => void;
  updatedAt: number | undefined;
  now: number;
  onRefresh: () => void;
}) {
  return (
    <div class="flex flex-wrap items-center gap-2 text-xs text-muted">
      <Show when={props.choices.length > 0}>
        <div role="group" aria-label="State" class="flex gap-1">
          <For each={props.choices}>
            {(choice) => (
              <button
                type="button"
                class="btn px-3 text-sm"
                aria-pressed={props.state === choice.id ? "true" : "false"}
                onClick={() => props.onState(choice.id)}
              >
                {choice.label}
              </button>
            )}
          </For>
        </div>
      </Show>
      <span class="flex-1" />
      <Show when={props.updatedAt}>{(at) => <Updated at={at()} now={props.now} />}</Show>
      <button type="button" class="btn btn-ghost gap-1.5 px-2" onClick={() => props.onRefresh()}>
        <Icon name="refresh" />
        Refresh
      </button>
    </div>
  );
}

/** What the tab shows: loading, the failure, the project's columns, or the list. */
function WorkContent(props: {
  load: Load;
  repoName: (id: string) => string;
  now: number;
  onRetry: () => void;
  onMoved: () => void;
}) {
  const listed = () => (props.load.status === "ready" ? props.load.listed : undefined);
  const projectView = () => {
    const now = listed();
    return now?.tab === "project" ? now.view : undefined;
  };
  const listedWork = () => {
    const now = listed();
    return now && now.tab !== "project" ? now : undefined;
  };
  return (
    <Switch>
      <Match when={loadFailure(props.load)}>
        {(message) => (
          <PageLoadFailure what="GitHub's work" message={message()} onRetry={props.onRetry} />
        )}
      </Match>
      <Match when={props.load.status === "loading"}>
        <p class="text-sm text-muted">Asking GitHub…</p>
      </Match>
      <Match when={projectView()}>
        {(view) => (
          <Show when={view().board} fallback={<ProjectProblem view={view()} />}>
            {(board) => <ProjectColumns board={board()} onMoved={props.onMoved} />}
          </Show>
        )}
      </Match>
      <Match when={listedWork()}>
        {(work) => (
          <>
            <Problems problems={work().list.problems} />
            <WorkList listed={work()} repoName={props.repoName} now={props.now} />
          </>
        )}
      </Match>
    </Switch>
  );
}

function WorkList(props: {
  listed: Exclude<Listed, { tab: "project" }>;
  repoName: (id: string) => string;
  now: number;
}) {
  const count = () => props.listed.list.items.length;
  return (
    <Show
      when={count() > 0}
      fallback={<p class="text-sm text-muted">{emptyWords[props.listed.tab]}</p>}
    >
      <ul class="flex flex-col divide-y divide-line" aria-label={listLabel(props.listed.tab)}>
        <Switch>
          <Match when={props.listed.tab === "pulls" && (props.listed.list as WorkPullRequests)}>
            {(list) => (
              <For each={list().items} keyed={(pull) => `${pull.repo_id}#${pull.number}`}>
                {(pull) => (
                  <PullRequestRow
                    pull={pull()}
                    repo={props.repoName(pull().repo_id)}
                    now={props.now}
                  />
                )}
              </For>
            )}
          </Match>
          <Match when={props.listed.tab === "issues" && (props.listed.list as WorkIssues)}>
            {(list) => (
              <For each={list().items} keyed={(item) => `${item.repo_id}#${item.issue.number}`}>
                {(item) => (
                  <IssueRow item={item()} repo={props.repoName(item().repo_id)} now={props.now} />
                )}
              </For>
            )}
          </Match>
          <Match when={props.listed.tab === "ci" && (props.listed.list as WorkRuns)}>
            {(list) => (
              <For each={list().items} keyed={(run) => `${run.repo_id}/${run.id}`}>
                {(run) => (
                  <RunRow run={run()} repo={props.repoName(run().repo_id)} now={props.now} />
                )}
              </For>
            )}
          </Match>
        </Switch>
      </ul>
    </Show>
  );
}

const listLabel = (tab: WorkTab): string => workTabs.find((one) => one.id === tab)?.label ?? "Work";
