import { useNavigate } from "@solidjs/router";
import { onSettled, Show, useContext } from "solid-js";
import { Composer } from "../components/Composer";
import { sessionPath } from "../panels/registry";
import { AppContext, catalogRunners, healthRunners, settingsOf } from "../state/app";

/** `/`: the composer. The sessions list beside (or above) it belongs to the shell. */
export default function HomePage() {
  const app = useContext(AppContext);
  const navigate = useNavigate();

  const runners = (): readonly string[] => healthRunners(app.health());

  // api.rs: issues need a usable `gh`; when the server says it is not, there is nothing to list.
  const githubUsable = (): boolean =>
    app.health().status === "ready" && app.githubProblem() === undefined;

  onSettled(() => {
    app.loadRepos();
    app.loadWorkflows();
    app.loadRunners();
  });
  return (
    // The page scrolls, never the card: the card is as tall as what it holds.
    <section class="flex min-h-0 flex-1 flex-col overflow-y-auto overscroll-contain border-t border-line px-3 py-3 lg:border-t-0 lg:px-8 lg:pt-[12vh]">
      <div class="mx-auto flex w-full max-w-2xl flex-col gap-3">
        <h1 class="sr-only text-center text-xl font-semibold lg:not-sr-only">
          What should the agent work on?
        </h1>
        <Composer
          runners={runners()}
          catalog={catalogRunners(app.runnerCatalog())}
          registry={app.repos()}
          sets={app.repoSets()}
          workflows={app.workflows()}
          disabled={app.health().status !== "ready"}
          onRegisterRepo={(request) => app.registerRepo(request)}
          onRemoveRepo={(id) => app.removeRepo(id)}
          onCloneRepo={(id) => app.cloneRepo(id)}
          onRetryRepos={() => app.loadRepos()}
          issues={
            githubUsable()
              ? {
                  list: (repoId, query) => app.listIssues(repoId, query),
                  get: (repoId, number) => app.getIssue(repoId, number),
                }
              : undefined
          }
          limits={app.limits()}
          defaultBudget={settingsOf(app.settings())?.default_budget}
          onBudgetOpen={() => app.loadSettings()}
          now={app.now()}
          uploads={app.uploads}
          onCreate={async (request) => {
            const session = await app.createSession(request);
            navigate(sessionPath(session.id));
          }}
        />
        {/* The socket is up but /health failed, so the shell's "cannot reach" screen does not apply. */}
        <Show when={app.health().status === "unreachable"}>
          <p role="alert" class="mt-2 flex items-center justify-between gap-2 text-sm">
            The server's settings could not be loaded, so sessions cannot be started yet.
            <button type="button" class="btn" onClick={() => app.retry()}>
              Retry
            </button>
          </p>
        </Show>
      </div>
    </section>
  );
}
