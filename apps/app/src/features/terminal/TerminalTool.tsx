import { useNavigate } from "@solidjs/router";
import { createEffect, For, Show } from "solid-js";
import { href } from "../../app/address";
import { useSessionDetail } from "../../app/sessionDetail";
import { useAddress } from "../../app/useAddress";
import { Button } from "../../ui/Button";
import { OpenIn } from "../details/OpenIn";
import { Shell } from "./Shell";
import { ShellTabs } from "./ShellTabs";
import { createShellList, MAX_SHELLS } from "./shells";

/**
 * The Terminal tool: a shell per worktree, the worktree chosen with its buttons (and in the
 * address), and more shells in the same worktree on demand. Shells stay alive while another
 * worktree is shown.
 */
export function TerminalTool(props: { task: string }) {
  const session = useSessionDetail(() => props.task);
  const address = useAddress();
  const navigate = useNavigate();
  const repos = () => session.detail()?.repos ?? [];
  const current = () => {
    const here = address();
    const named = here.view === "task" ? here.repo : undefined;
    return (
      repos().find((repo) => repo.name === named) ??
      repos().find((repo) => repo.primary) ??
      repos()[0]
    );
  };
  const worktree = () => {
    const path = current()?.path;
    return path === undefined ? undefined : { path };
  };
  // The worktree to show, once the task's repos are known ("" when it has none).
  const place = () => (session.detail() === undefined ? undefined : (current()?.id ?? ""));

  const list = createShellList();

  // A worktree shown for the first time gets its shell at once.
  createEffect(
    () => [props.task, place()] as const,
    ([task, repo]) => {
      if (repo === undefined) return;
      if (!list.has(task, repo)) list.add(task, repo);
    },
  );

  const mine = () => list.shells().filter((shell) => shell.task === props.task);
  const here = () => mine().filter((shell) => shell.repo === place());
  const shown = () => list.shown(here(), place() ?? "");
  const go = (name: string) => {
    const now = address();
    if (now.view === "task") navigate(href({ ...now, repo: name }));
  };

  return (
    <div class="flex h-full min-h-0 flex-col">
      <div class="flex flex-wrap items-center gap-2 px-4 py-3">
        <Show when={repos().length > 0}>
          <span class="text-muted">Worktree</span>
          <For each={repos()}>
            {(repo) => (
              <Button
                selected={repo.id === current()?.id}
                class="font-code"
                onClick={() => go(repo.name)}
              >
                {repo.name}
              </Button>
            )}
          </For>
        </Show>
        <span class="flex-1" />
        <OpenIn editor="zed" target={worktree()} />
        <OpenIn editor="vscode" target={worktree()} />
        <Button
          disabled={place() === undefined || mine().length >= MAX_SHELLS}
          onClick={() => {
            const repo = place();
            if (repo !== undefined) list.add(props.task, repo);
          }}
        >
          + New terminal
        </Button>
      </div>
      <Show when={session.problem()}>
        {(text) => (
          <p role="alert" class="m-0 px-4 py-2 text-small text-error">
            Could not read the task: {text()}
          </p>
        )}
      </Show>
      <ShellTabs
        shells={here()}
        shown={shown()}
        onPick={(shell) => list.pick(shell.repo, shell.key)}
        onClose={list.close}
      />
      <div class="flex min-h-0 flex-1 flex-col px-4 pb-4">
        <Show when={place() === undefined}>
          <p class="m-0 py-2 text-muted">Starting a shell…</p>
        </Show>
        <For each={mine()}>
          {(shell) => (
            <Shell
              task={shell.task}
              sessionRepoId={shell.repo === "" ? undefined : shell.repo}
              visible={shell.key === shown()}
            />
          )}
        </For>
      </div>
    </div>
  );
}
