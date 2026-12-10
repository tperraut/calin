import type { Repo } from "@calin/client/gen/Repo";
import type { JSX } from "@solidjs/web";
import { createSignal, For, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { Card } from "../../ui/Form";
import { Grid, GridRow, type GridColumn } from "../../ui/Grid";
import { sorted, useTableSort, type SortKeys } from "../../ui/sort";
import type { Machine } from "./machine";

/** The columns of a repo's row on the desk: name, folder, base, set-up command, checks. */
const COLUMNS: readonly GridColumn[] = [
  { head: "Repo", width: 96, sortable: true, cellClass: "font-code text-mono" },
  { head: "Folder", width: "fluid", sortable: true },
  { head: "Base", width: 72, sortable: true, cellClass: "font-code text-mono" },
  { head: "Set-up", width: 160, sortable: true, cellClass: "font-code text-mono" },
  { head: "Checks", width: 160, sortable: true, cellClass: "font-code text-mono" },
];

/** What each of those columns orders by, for every table of repos (a repo without it goes last). */
export const REPO_SORT_KEYS: SortKeys<Repo> = {
  Repo: (repo) => repo.name,
  Folder: (repo) => repo.path || undefined,
  Base: (repo) => repo.default_branch ?? undefined,
  "Set-up": (repo) => repo.setup ?? undefined,
  Checks: (repo) => repo.checks.join(", ") || undefined,
  Clean: (repo) => repo.clean ?? undefined,
};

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

/** A labelled value of a repo's card on a phone, where the columns, and so their headers, are gone. */
function Labelled(props: { label: string; children: JSX.Element }) {
  return (
    <div class="min-w-0 break-words font-code text-mono">
      <span class="font-ui text-small text-muted">{props.label} </span>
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
  const order = useTableSort();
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
        <Grid label="Repos" table="repos" columns={COLUMNS} order={order} bare>
          <For each={sorted(repos(), order.sort(), REPO_SORT_KEYS)}>
            {(repo) => {
              const cells = {
                Repo: () => (
                  <>
                    {repo.name}
                    <Show when={repo.home}>
                      <span class="font-ui text-small text-muted"> · home repo</span>
                    </Show>
                  </>
                ),
                Folder: () => <Folder repo={repo} onClone={clone} />,
                Base: () => repo.default_branch ?? <None />,
                "Set-up": () => repo.setup ?? <None />,
                Checks: () => (
                  <Show when={repo.checks.length > 0} fallback={<None />}>
                    {repo.checks.join(", ")}
                  </Show>
                ),
              };
              const problem = () => (
                <Show when={repo.problem}>
                  {(why) => (
                    <span class="text-small text-error desk:col-span-full desk:px-3">{why()}</span>
                  )}
                </Show>
              );
              return (
                <GridRow
                  cells={cells}
                  phone={() => (
                    <div role="row" class="flex flex-col gap-1 border-t border-line p-4">
                      <span class="font-code text-mono">{cells.Repo()}</span>
                      {cells.Folder()}
                      <Labelled label="Base">{cells.Base()}</Labelled>
                      <Labelled label="Set-up">{cells["Set-up"]()}</Labelled>
                      <Labelled label="Checks">{cells.Checks()}</Labelled>
                      {problem()}
                    </div>
                  )}
                >
                  {problem()}
                </GridRow>
              );
            }}
          </For>
        </Grid>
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
