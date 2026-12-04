import type { Api } from "@calin/client/api/http";
import type { ChangedFile } from "@calin/client/gen/ChangedFile";
import type { RepoChanges } from "@calin/client/gen/RepoChanges";
import { createEffect, createSignal, type Accessor } from "solid-js";

/** A file of a task: its repo (the session repo) and its path in that repo. */
export type FileTarget = { sessionRepoId: string; repo: string; path: string };

/**
 * A file as the address carries it (`?file=`): `<repo name>/<path in the repo>`. Repo names are
 * unique within a task, so the name reads back as the repo.
 */
export const fileParam = (target: Pick<FileTarget, "repo" | "path">): string =>
  `${target.repo}/${target.path}`;

/** The repo and path an address's `file` names, among the task's repos; the longest name wins. */
export function readFileParam(
  param: string | undefined,
  repos: readonly { id: string; name: string }[],
): FileTarget | undefined {
  if (param === undefined) return undefined;
  let found: FileTarget | undefined;
  for (const repo of repos) {
    const prefix = `${repo.name}/`;
    if (!param.startsWith(prefix) || param.length === prefix.length) continue;
    if (found !== undefined && found.repo.length >= repo.name.length) continue;
    found = { sessionRepoId: repo.id, repo: repo.name, path: param.slice(prefix.length) };
  }
  return found;
}

/** Each changed file of the task with its repo, in the server's order. */
export function changedFiles(
  changes: readonly RepoChanges[],
): { target: FileTarget; file: ChangedFile }[] {
  return changes.flatMap((repo) =>
    repo.files.map((file) => ({
      target: { sessionRepoId: repo.session_repo_id, repo: repo.name, path: file.path },
      file,
    })),
  );
}

/** Lines added and removed over the whole task. */
export function taskTotals(changes: readonly RepoChanges[]): { added: number; removed: number } {
  let added = 0;
  let removed = 0;
  for (const repo of changes) {
    added += repo.added;
    removed += repo.removed;
  }
  return { added, removed };
}

const messageOf = (error: unknown): string =>
  error instanceof Error ? error.message : String(error);

export type TaskChanges = {
  /** Undefined until the first answer. */
  list: Accessor<readonly RepoChanges[] | undefined>;
  /** Why the last read failed, until one works. */
  problem: Accessor<string | undefined>;
};

/**
 * What the task changed, per repo (`GET /sessions/{id}/changes`), read again whenever `version`
 * moves: the session's status or its newest event, as the task list follows them.
 */
export function createTaskChanges(
  api: Pick<Api, "getChanges">,
  task: Accessor<string>,
  version: Accessor<unknown>,
): TaskChanges {
  const [list, setList] = createSignal<readonly RepoChanges[] | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  createEffect(
    () => [task(), version()] as const,
    ([id]) => {
      let current = true;
      api.getChanges(id).then(
        (changes) => {
          if (!current) return;
          setList(changes);
          setProblem(undefined);
        },
        (error: unknown) => {
          if (current) setProblem(messageOf(error));
        },
      );
      return () => {
        current = false;
      };
    },
  );
  return { list, problem };
}
