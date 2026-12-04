// Settings, Projects and repos: the home repo and the repos Calin knows. Adding repos is the
// Set up screen's job; this page shows what is there.
import type { Repo } from "@calin/client/gen/Repo";
import { createSignal, For, onSettled, Show, useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Card, Field, Page } from "../../ui/Form";
import { Note, Table, WhenLoaded } from "./controls";
import { useSettingsStore } from "./store";

const mono = "font-code text-mono";

/** `/settings/projects`. */
export function ProjectsPage() {
  const { api } = useContext(AppDataContext);
  const store = useSettingsStore();
  const [repos, setRepos] = createSignal<readonly Repo[] | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  onSettled(() => {
    api.listRepos().then(setRepos, (error: unknown) => setProblem(messageOf(error)));
  });
  return (
    <Page
      title="Projects and repos"
      actions={<Button href={href({ view: "setup" })}>Set up repos</Button>}
    >
      <WhenLoaded store={store}>
        {(settings) => (
          <Card title="Where Calin looks">
            <Field label="Home repo" hint="Lists the other repos in .calin/repos.yaml.">
              <Show
                when={settings().home_repo}
                fallback={<span class="text-muted">None yet.</span>}
              >
                {(path) => <span class={mono}>{path()}</span>}
              </Show>
            </Field>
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
      </WhenLoaded>
      <Show when={problem()}>
        {(why) => (
          <p role="alert" class="m-0 text-error">
            The repos could not be listed: {why()}
          </p>
        )}
      </Show>
      <Show when={repos()}>
        {(list) => (
          <>
            <Table
              label="Repos"
              columns={[
                { head: "Repo", width: "120px" },
                { head: "Folder", width: "minmax(0,1fr)" },
                { head: "Base", width: "96px" },
                { head: "Set-up", width: "160px" },
                { head: "Checks", width: "160px" },
              ]}
              rows={list()}
              cells={(repo) => [
                <span class={mono}>{repo.name}</span>,
                <span class={[mono, "text-muted"]}>
                  {repo.path}
                  <Show when={repo.problem}>
                    {(why) => <span class="block font-ui text-small text-error">{why()}</span>}
                  </Show>
                </span>,
                <span class={mono}>{repo.default_branch ?? "unknown"}</span>,
                <span class={mono}>{repo.setup ?? "none"}</span>,
                <span class={mono}>
                  {repo.checks.length === 0 ? "none" : repo.checks.join(", ")}
                </span>,
              ]}
            />
            <Show when={list().length === 0}>
              <Note>No repo yet. Set up a home repo and add repos from the Set up screen.</Note>
            </Show>
          </>
        )}
      </Show>
    </Page>
  );
}
