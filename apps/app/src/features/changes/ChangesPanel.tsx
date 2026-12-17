import { For, Show, useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { useAddress } from "../../app/useAddress";
import { Row } from "../../ui/Row";
import { Section } from "../../ui/Section";
import { fileParam } from "./changes";
import { BranchPicker, ChangesAgainst } from "./ChangesAgainst";
import { LineCounts } from "./LineCounts";
import { TaskChangesContext, unavailable } from "./useTaskChanges";

/**
 * The right panel's Changes tab: each repo of the task as a foldable box with its line totals,
 * each changed file a row. A row opens the Changes tool on its file; the open one is marked.
 */
export function ChangesPanel(props: { task: string }) {
  const { ui } = useContext(AppDataContext);
  const address = useAddress();
  const changes = useContext(TaskChangesContext);
  const openFile = () => {
    const here = address();
    return here.view === "task" && here.tool === "changes" ? here.file : undefined;
  };
  const fileHref = (repo: string, path: string) =>
    href({
      view: "task",
      task: props.task,
      tool: "changes",
      panel: "changes",
      file: fileParam({ repo, path }),
    });
  return (
    <div class="py-1">
      <Show when={changes.problem()}>
        {(text) => (
          <p role="alert" class="m-0 px-4 py-2 text-small text-error">
            Could not read the changes: {text()}
          </p>
        )}
      </Show>
      <Show when={changes.list()?.length === 0}>
        <p class="m-0 px-4 py-2 text-muted">This task has no repo yet.</p>
      </Show>
      <For each={changes.list() ?? []} keyed={(repo) => repo.session_repo_id}>
        {(repo) => (
          <Section
            title={repo().name}
            class="[&>button]:font-code"
            count={
              <LineCounts added={repo().added} removed={repo().removed} class="text-caption" />
            }
            open={!ui.isFolded(`changes:${repo().name}`)}
            onToggle={() => ui.toggleFold(`changes:${repo().name}`)}
          >
            <Show when={repo().branch !== null && !repo().branch_deleted}>
              <BranchPicker task={props.task} repo={repo()} />
            </Show>
            {/* `px-3`: the side padding of the rows below (Row.tsx), so the texts line up. */}
            <ChangesAgainst repo={repo()} class="block px-3 py-1" />
            <For
              each={repo().files}
              fallback={
                <Show when={!unavailable(repo())}>
                  <Row>
                    <Show
                      when={repo().branch_deleted === true}
                      fallback={
                        <span class="text-muted">
                          {repo().pending ? "Loading…" : "No change yet"}
                        </span>
                      }
                    >
                      <span class="text-muted wrap-anywhere">
                        Branch <span class="font-code">{repo().branch}</span> deleted: its changes
                        are no longer on this machine.
                      </span>
                    </Show>
                  </Row>
                </Show>
              }
            >
              {(file) => (
                <Row
                  href={fileHref(repo().name, file.path)}
                  selected={openFile() === fileParam({ repo: repo().name, path: file.path })}
                  class="font-code text-mono"
                >
                  <span class="min-w-0 flex-1 truncate text-text" title={file.path}>
                    {file.path}
                  </span>
                  <Show
                    when={!file.binary}
                    fallback={<span class="flex-none text-small text-muted">binary</span>}
                  >
                    <LineCounts added={file.added} removed={file.removed} />
                  </Show>
                </Row>
              )}
            </For>
          </Section>
        )}
      </For>
    </div>
  );
}
