import type { Repo } from "@calin/client/gen/Repo";
import type { JSX } from "@solidjs/web";
import { createSignal, For, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { Card } from "../../ui/Form";
import type { Machine } from "./machine";

/** The columns of a repo's row on the desk: name, folder, base, set-up command, checks. */
const COLUMNS = "desk:grid-cols-[96px_minmax(0,1fr)_72px_160px_160px]";

const None = () => <span class="text-muted">none</span>;

function Folder(props: { repo: Repo; onClone: (repo: Repo) => void }) {
  return (
    <Show
      when={props.repo.available}
      fallback={
        <span class="flex flex-wrap items-center gap-2 text-muted">
          {props.repo.cloning ? "Cloning…" : "Not on this machine"}
          <Show when={!props.repo.cloning && props.repo.url !== null}>
            <Button size="small" onClick={() => props.onClone(props.repo)}>
              Clone
            </Button>
          </Show>
        </span>
      }
    >
      <span class="break-all font-code text-mono text-muted">{props.repo.path}</span>
    </Show>
  );
}

/** A labelled value: the label shows on a phone only, where the columns are gone. */
function Cell(props: { label: string; children: JSX.Element }) {
  return (
    <div class="min-w-0 break-words font-code text-mono">
      <span class="font-ui text-small text-muted desk:hidden">{props.label} </span>
      {props.children}
    </div>
  );
}

/**
 * The repos Calin knows, with their set-up command and checks, read-only: the server has no
 * route to change them. They live in the home repo's `.calin/repos.yaml`, which the user writes.
 */
export function RepoList(props: { machine: Machine }) {
  const { api } = useContext(AppDataContext);
  const [problem, setProblem] = createSignal<string | undefined>();
  const repos = () => props.machine.repos() ?? [];
  const clone = (repo: Repo) => {
    setProblem(undefined);
    api.cloneRepo(repo.id).then(
      () => void props.machine.refresh(),
      (error: unknown) => setProblem(`Could not clone ${repo.name}: ${messageOf(error)}`),
    );
  };
  return (
    <>
      <Card title="Repos" count={repos().length}>
        <div
          role="row"
          class={[
            "hidden items-center gap-3 px-4 py-2 text-caption uppercase text-muted desk:grid",
            COLUMNS,
          ]}
        >
          <span role="columnheader">Repo</span>
          <span role="columnheader">Folder</span>
          <span role="columnheader">Base</span>
          <span role="columnheader">Set-up</span>
          <span role="columnheader">Checks</span>
        </div>
        <For each={repos()}>
          {(repo) => (
            <div
              role="row"
              class={[
                "flex flex-col gap-1 border-t border-line p-4 desk:grid desk:items-center desk:gap-3 desk:py-2",
                COLUMNS,
              ]}
            >
              <span class="font-code text-mono">
                {repo.name}
                <Show when={repo.home}>
                  <span class="font-ui text-small text-muted"> · home repo</span>
                </Show>
              </span>
              <Folder repo={repo} onClone={clone} />
              <Cell label="Base">{repo.default_branch ?? <None />}</Cell>
              <Cell label="Set-up">{repo.setup ?? <None />}</Cell>
              <Cell label="Checks">
                <Show when={repo.checks.length > 0} fallback={<None />}>
                  {repo.checks.join(", ")}
                </Show>
              </Cell>
              <Show when={repo.problem}>
                {(why) => <span class="text-small text-error desk:col-span-5">{why()}</span>}
              </Show>
            </div>
          )}
        </For>
      </Card>
      <Failure message={problem()} />
      <p class="m-0 text-small text-muted">
        Set-up commands and checks are written in the home repo's{" "}
        <span class="font-code text-mono">.calin/repos.yaml</span>. Editing them here is not
        available yet.
      </p>
    </>
  );
}
