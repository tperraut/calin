import { useNavigate } from "@solidjs/router";
import { createEffect, createSignal, For, Show } from "solid-js";
import { href } from "../../app/address";
import { useSessionDetail } from "../../app/sessionDetail";
import { useAddress } from "../../app/useAddress";
import { Button } from "../../ui/Button";
import { IconButton } from "../../ui/IconButton";
import { OpenIn } from "../details/OpenIn";
import { Shell } from "./Shell";

/** How many shells a task may have open at once (calin-server, term.rs). */
export const MAX_SHELLS = 8;

/** One open shell: the worktree it runs in (its session repo; "" for the task's own folder). */
type OpenShell = { key: number; task: string; repo: string };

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

  // What writers decide from: a plain copy, so a write never reads the signal.
  let open: OpenShell[] = [];
  let next = 1;
  const [shells, setShells] = createSignal<readonly OpenShell[]>([]);
  const [chosen, setChosen] = createSignal<Readonly<Record<string, number>>>({});
  let picked: Record<string, number> = {};
  const pick = (repo: string, key: number) => {
    picked = { ...picked, [repo]: key };
    setChosen(picked);
  };
  const add = (task: string, repo: string) => {
    const shell = { key: next, task, repo };
    next += 1;
    open = [...open, shell];
    setShells(open);
    pick(repo, shell.key);
  };
  const close = (key: number) => {
    open = open.filter((shell) => shell.key !== key);
    setShells(open);
  };

  // A worktree shown for the first time gets its shell at once.
  createEffect(
    () => [props.task, place()] as const,
    ([task, repo]) => {
      if (repo === undefined) return;
      if (!open.some((shell) => shell.task === task && shell.repo === repo)) add(task, repo);
    },
  );

  const mine = () => shells().filter((shell) => shell.task === props.task);
  const here = () => mine().filter((shell) => shell.repo === place());
  const shown = () => {
    const key = chosen()[place() ?? ""];
    return here().find((shell) => shell.key === key)?.key ?? here()[0]?.key;
  };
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
            if (repo !== undefined) add(props.task, repo);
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
      <Show when={here().length > 1}>
        <div role="tablist" aria-label="Terminals" class="flex flex-wrap gap-2 px-4 pb-2">
          <For each={here()}>
            {(shell, at) => (
              <span class="inline-flex items-center gap-1">
                <Button
                  size="small"
                  selected={shell.key === shown()}
                  onClick={() => pick(shell.repo, shell.key)}
                >
                  Terminal {at() + 1}
                </Button>
                <IconButton
                  icon="close"
                  size={14}
                  label={`Close terminal ${at() + 1}`}
                  onClick={() => close(shell.key)}
                />
              </span>
            )}
          </For>
        </div>
      </Show>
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
