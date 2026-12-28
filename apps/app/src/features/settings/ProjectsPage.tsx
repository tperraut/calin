// Settings, Projects and repos: the home repo and the repos Calin knows, and where a repo is
// added (the Set up screen's step, reused here).
import type { Repo } from "@calin/client/gen/Repo";
import type { RepoCommandsSaved } from "@calin/client/gen/RepoCommandsSaved";
import type { RepoProposal } from "@calin/client/gen/RepoProposal";
import { createSignal, For, onSettled, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { href } from "../../app/address";
import { Button } from "../../ui/Button";
import { IconButton } from "../../ui/IconButton";
import { Card, Field, Page } from "../../ui/Form";
import { AddReposStep } from "../setup/AddReposStep";
import { useHomeStatus } from "../setup/homeStatus";
import { useMachine } from "../setup/machine";
import { REPO_SORT_KEYS } from "../setup/RepoList";
import { Check } from "../../ui/Check";
import { Note, SaveBar, Table } from "./controls";
import { HomePullStatus } from "./HomePullStatus";
import { RepoBaseEditor } from "./RepoBaseEditor";
import { RepoCommandsEditor, RepoProposals } from "./RepoCommandsEditor";
import { useSettingsStore } from "./store";

const mono = "font-code text-mono";

/** `/settings/projects`. */
export function ProjectsPage() {
  // The machine is what the add step refreshes, so the list and the folders below follow an add.
  const machine = useMachine();
  // The on/off choice is a setting like those of Behaviour: edited here, kept by Save.
  const store = useSettingsStore();
  const { api } = useContext(AppDataContext);
  const home = useHomeStatus();
  const [editing, setEditing] = createSignal<{ id: string; what: "base" | "commands" }>();
  const isEditing = (repo: Repo, what: "base" | "commands") =>
    editing()?.id === repo.id && editing()?.what === what;
  // Kept here: a new list draws every row again, and its editor with it.
  const [rebased, setRebased] = createSignal<string>();
  const [proposals, setProposals] = createSignal<readonly RepoProposal[]>([]);
  onSettled(() => {
    api.listRepoProposals().then(setProposals, () => undefined);
  });
  const saved = (result: RepoCommandsSaved) => {
    machine.setRepos(result.repos);
    home.set(result.status);
  };
  const forget = (id: string) => setProposals((now) => now.filter((one) => one.id !== id));
  return (
    <Page
      title="Projects and repos"
      actions={<Button href={href({ view: "setup" })}>Set up repos</Button>}
    >
      <Card>
        <Field
          label="Add repos"
          hint="Pick a folder or type a path. A git repo is added alone; a folder lists its repos."
        >
          <AddReposStep machine={machine} home={home} />
        </Field>
      </Card>
      <Show when={machine.settings()}>
        {(settings) => (
          <Card title="Where Calin looks">
            <Field label="Home repo" hint="Lists the other repos in .calin/repos.yaml.">
              <Show
                when={settings().home_repo}
                fallback={<span class="text-muted">None yet.</span>}
              >
                {(path) => (
                  <>
                    <span class={[mono, "break-all"]}>{path()}</span>
                    <HomePullStatus saved={store.notice()?.kind === "saved"} />
                  </>
                )}
              </Show>
            </Field>
            <Show when={settings().home_repo}>
              <Field
                label="Keep it up to date"
                hint="Pulls the home repo every 5 minutes, so a change made on another machine applies here. Never in dry run."
              >
                <Check
                  label="Pull the home repo automatically"
                  checked={store.draft()?.home_pull !== false}
                  disabled={store.draft() === undefined}
                  onChange={(home_pull) => store.edit({ home_pull })}
                />
              </Field>
            </Show>
            <Field label="Folders searched for clones">
              <Show
                when={settings().scan_roots.length > 0}
                fallback={<span class="text-muted">None.</span>}
              >
                <For each={settings().scan_roots}>{(path) => <span class={mono}>{path}</span>}</For>
              </Show>
            </Field>
            <Field label="Clones go to" hint="Where a repo with no local clone is cloned.">
              <span class={mono}>{settings().clone_root ?? "The server's own folder"}</span>
            </Field>
          </Card>
        )}
      </Show>
      <Show when={machine.settings()?.home_repo}>
        <SaveBar store={store} />
      </Show>
      <Show when={machine.problem()}>
        {(why) => (
          <p role="alert" class="m-0 text-error">
            The repos could not be listed: {why()}
          </p>
        )}
      </Show>
      <Show when={machine.repos()}>
        {(list) => (
          <>
            <Table
              label="Repos"
              // Seven columns fit the card at 1280 px without a scroll: 944 of its 950 px.
              fluidMin={160}
              columns={[
                { head: "Repo", width: 112, sortable: true },
                { head: "Folder", width: "fluid", sortable: true },
                { head: "Base", width: 104, sortable: true },
                { head: "Set-up", width: 104, sortable: true },
                { head: "Checks", width: 104, sortable: true },
                { head: "Clean", width: 104, sortable: true },
                { head: "Commands", width: 88 },
              ]}
              rows={list()}
              keys={REPO_SORT_KEYS}
              cells={(repo) => ({
                Repo: <span class={mono}>{repo.name}</span>,
                Folder: (
                  <span class={[mono, "text-muted"]}>
                    {repo.path}
                    <Show when={repo.problem}>
                      {(why) => <span class="block font-ui text-small text-error">{why()}</span>}
                    </Show>
                  </span>
                ),
                Base: (
                  <span class="flex flex-wrap items-center gap-1">
                    <span class={[mono, "min-w-0 wrap-anywhere"]}>
                      {repo.default_branch ?? "unknown"}
                    </span>
                    <Show when={repo.available}>
                      <IconButton
                        icon="edit"
                        label={`Change the base of ${repo.name}`}
                        onClick={() => {
                          setRebased(undefined);
                          setEditing({ id: repo.id, what: "base" });
                        }}
                      />
                    </Show>
                  </span>
                ),
                "Set-up": <span class={mono}>{repo.setup ?? "none"}</span>,
                Checks: (
                  <span class={mono}>
                    {repo.checks.length === 0 ? "none" : repo.checks.join(", ")}
                  </span>
                ),
                Clean: <span class={mono}>{repo.clean ?? "none"}</span>,
                Commands: (
                  <Show
                    when={repo.declared}
                    fallback={<span class="text-small text-muted">not in repos.yaml</span>}
                  >
                    <Button
                      size="small"
                      onClick={() => setEditing({ id: repo.id, what: "commands" })}
                    >
                      Edit
                    </Button>
                  </Show>
                ),
              })}
              below={(repo) => (
                <>
                  <Show when={isEditing(repo, "base")}>
                    <RepoBaseEditor
                      repo={repo}
                      onSaved={(repos) => {
                        machine.setRepos(repos);
                        setEditing(undefined);
                        setRebased(repo.id);
                      }}
                      onCancel={() => setEditing(undefined)}
                    />
                  </Show>
                  <Show when={rebased() === repo.id}>
                    <p role="status" class="m-0 px-4 pb-3 text-small text-done wrap-anywhere">
                      The base of {repo.name} is {repo.default_branch ?? "unknown"}.
                    </p>
                  </Show>
                  <Show when={isEditing(repo, "commands")}>
                    <RepoCommandsEditor
                      repo={repo}
                      onSaved={(result) => {
                        saved(result);
                        setEditing(undefined);
                      }}
                      onCancel={() => setEditing(undefined)}
                    />
                  </Show>
                  <RepoProposals
                    repo={repo}
                    proposals={proposals().filter((one) => one.repo_id === repo.id)}
                    onAccepted={(result, id) => {
                      saved(result);
                      forget(id);
                    }}
                    onRejected={forget}
                  />
                </>
              )}
            />
            <Show when={list().length === 0}>
              <Note>No repo yet. Add repos above, after setting up a home repo.</Note>
            </Show>
          </>
        )}
      </Show>
    </Page>
  );
}
