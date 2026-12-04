import type { HomeSetupPlan } from "@calin/client/gen/HomeSetupPlan";
import { createSignal, For, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { FolderBrowser } from "./FolderBrowser";
import type { Machine } from "./machine";

/** A list of paths of the home repo, in mono. */
function Paths(props: { title: string; paths: readonly string[] }) {
  return (
    <Show when={props.paths.length > 0}>
      <div class="flex flex-col gap-1">
        <span>{props.title}</span>
        <ul class="m-0 flex list-none flex-col gap-1 rounded-box bg-panel p-3 font-code text-mono">
          <For each={props.paths}>{(path) => <li class="break-all">{path}</li>}</For>
        </ul>
      </div>
    </Show>
  );
}

/** What setting up a folder as the home repo would do, said before anything is written. */
function Plan(props: { plan: HomeSetupPlan }) {
  return (
    <div class="flex flex-col gap-2 rounded-box border border-line bg-window p-3">
      <span>
        In <span class="break-all font-code text-mono">{props.plan.path}</span>, Calin will:
      </span>
      <ul class="m-0 flex list-disc flex-col gap-1 pl-5">
        <Show when={!props.plan.exists}>
          <li>create the folder;</li>
        </Show>
        <Show
          when={props.plan.git_init}
          fallback={<li>use the git repo that is there, history and files as they are;</li>}
        >
          <li>
            run <span class="font-code text-mono">git init</span>;
          </li>
        </Show>
        <li>
          write {props.plan.create.length} {props.plan.create.length === 1 ? "file" : "files"},
          listed below.
        </li>
      </ul>
      <Paths title="Created:" paths={props.plan.create} />
      <Paths title="Already there, kept as they are:" paths={props.plan.keep} />
      <span class="text-small text-muted">
        Nothing is overwritten and nothing is committed: the files are yours to review and commit.
      </span>
    </div>
  );
}

/**
 * Step 1: the home repo, which keeps the list of repos, the agents and the rules. Pick a folder
 * (or name a new one), read what Calin would write there, then confirm. These routes need the
 * paired browser.
 */
export function HomeRepoStep(props: { machine: Machine }) {
  const { api } = useContext(AppDataContext);
  const [browsing, setBrowsing] = createSignal<"choose" | "create" | undefined>();
  const [plan, setPlan] = createSignal<HomeSetupPlan | undefined>();
  const [busy, setBusy] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();
  const [done, setDone] = createSignal<string | undefined>();
  const home = () => props.machine.settings()?.home_repo ?? undefined;

  const preview = async (path: string): Promise<void> => {
    setProblem(undefined);
    try {
      setPlan(await api.previewHome(path));
      setBrowsing(undefined);
    } catch (error) {
      setProblem(messageOf(error));
    }
  };
  const confirm = async (shown: HomeSetupPlan): Promise<void> => {
    setBusy(true);
    setProblem(undefined);
    try {
      const result = await api.setUpHome(shown.path);
      props.machine.setSettings(result.settings);
      setDone(`The home repo is ${result.path}.`);
      setPlan(undefined);
      void props.machine.refresh();
    } catch (error) {
      setProblem(messageOf(error));
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Show when={home()}>
        {(path) => (
          <span>
            Home repo: <span class="break-all font-code text-mono">{path()}</span>
          </span>
        )}
      </Show>
      <Show when={browsing() === undefined && plan() === undefined}>
        <div class="flex flex-wrap gap-2">
          <Button
            variant={home() === undefined ? "primary" : "default"}
            onClick={() => setBrowsing("choose")}
          >
            Choose a folder
          </Button>
          <Button onClick={() => setBrowsing("create")}>Create a new one</Button>
        </div>
      </Show>
      <Show when={browsing()}>
        {(mode) => (
          <FolderBrowser
            label={
              mode() === "create"
                ? "Choose where to create the home repo"
                : "Choose the home repo's folder"
            }
            useLabel={mode() === "create" ? "Create here" : "Use this folder"}
            create={mode() === "create"}
            onPick={(path) => void preview(path)}
            onCancel={() => setBrowsing(undefined)}
          />
        )}
      </Show>
      <Show when={plan()}>
        {(shown) => (
          <>
            <Plan plan={shown()} />
            <div class="flex flex-wrap gap-2">
              <Button variant="primary" disabled={busy()} onClick={() => void confirm(shown())}>
                {busy() ? "Setting up…" : "Set up the home repo here"}
              </Button>
              <Button onClick={() => setPlan(undefined)}>Change folder</Button>
            </div>
          </>
        )}
      </Show>
      <Failure message={problem()} />
      <Show when={done()}>
        {(text) => (
          <span role="status" class="text-done">
            {text()}
          </span>
        )}
      </Show>
    </>
  );
}
