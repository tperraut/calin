import { createSignal } from "solid-js";

/** How many shells one owner (a task, or the home repo) may have open (server/internal/server/terminal.go). */
export const MAX_SHELLS = 8;

/** One open shell: its task (none for the home terminal) and the worktree it runs in ("" for the task's own folder). */
export type OpenShell = { key: number; task?: string; repo: string };

/**
 * The shells a screen has open, and which of them shows in each worktree. The Terminal tool of a
 * task and the home terminal both keep their shells in one of these.
 */
export function createShellList() {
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
  return {
    shells,
    pick,
    has: (task: string | undefined, repo: string) =>
      open.some((shell) => shell.task === task && shell.repo === repo),
    add(task: string | undefined, repo: string) {
      const shell = { key: next, task, repo };
      next += 1;
      open = [...open, shell];
      setShells(open);
      pick(repo, shell.key);
    },
    close: (key: number) => {
      open = open.filter((shell) => shell.key !== key);
      setShells(open);
    },
    /** The key of the shell to show among `here`, the shells of one worktree: the one picked, else the first. */
    shown: (here: readonly OpenShell[], repo: string): number | undefined =>
      here.find((shell) => shell.key === chosen()[repo])?.key ?? here[0]?.key,
  };
}

export type ShellList = ReturnType<typeof createShellList>;
