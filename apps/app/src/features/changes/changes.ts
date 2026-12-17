import type { ChangedFile } from "@calin/client/gen/ChangedFile";
import type { RepoChanges } from "@calin/client/gen/RepoChanges";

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
