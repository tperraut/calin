import type { PullRequest } from "@calin/client/gen/PullRequest";
import type { RepoChanges } from "@calin/client/gen/RepoChanges";
import type { SessionRepo } from "@calin/client/gen/SessionRepo";
import type { WorkLink } from "@calin/client/gen/WorkLink";

/**
 * The repos a session touched, as the list and the session screen show them.
 * A session starts from its home repo and attaches others; every view lists
 * the primary repo first (api.rs, `SessionDetail::repos`). Pure.
 */

/** The primary repo first, the others in the order given. */
export function primaryFirst<T extends { primary: boolean }>(repos: readonly T[]): T[] {
  return [...repos.filter((one) => one.primary), ...repos.filter((one) => !one.primary)];
}

/** The chips a row has room for, and the repos a "+N" chip stands for. */
export type ListedRepos<T> = { shown: T[]; more: T[] };

/** At most `room` chips, primary first; the rest go behind a "+N" chip. */
export function listedRepos<T extends { primary: boolean }>(
  repos: readonly T[],
  room: number,
): ListedRepos<T> {
  const ordered = primaryFirst(repos);
  if (ordered.length <= room) return { shown: ordered, more: [] };
  return { shown: ordered.slice(0, room), more: ordered.slice(room) };
}

/** One repo of the session as the strip under its header shows it. */
export type RepoStripEntry = {
  repo: SessionRepo;
  /** Lines and files changed against the base; undefined until the changes list is read. */
  added: number | undefined;
  removed: number | undefined;
  files: number | undefined;
  pullRequest: PullRequest | undefined;
  /** The issues of this repo the session is linked to: the one it started from, then by hand. */
  issues: readonly WorkLink[];
};

/**
 * The strip: every repo, primary first, with what the changes list says it
 * changed and its pull request. `changes` is the list the Changes panel reads
 * too (`SessionStore.changes`); a repo it leaves out changed nothing.
 */
export function repoStrip(
  repos: readonly SessionRepo[],
  changes: readonly RepoChanges[] | undefined,
  pullRequests: readonly PullRequest[],
  links: readonly WorkLink[] = [],
): RepoStripEntry[] {
  return primaryFirst(repos).map((repo) => {
    const changed = changes?.find((one) => one.session_repo_id === repo.id);
    return {
      repo,
      added: changes === undefined ? undefined : (changed?.added ?? 0),
      removed: changes === undefined ? undefined : (changed?.removed ?? 0),
      files: changes === undefined ? undefined : (changed?.files.length ?? 0),
      pullRequest: pullRequests.find((one) => one.session_repo_id === repo.id),
      issues: links.filter((link) => link.kind === "issue" && link.repo_id === repo.repo_id),
    };
  });
}

/**
 * The repo the session's panels are scoped to: the one the address names
 * (`?repo=<name>`; a name is unique within a session), or none for every repo.
 */
export const scopeOf = (
  name: string | undefined,
  repos: readonly SessionRepo[],
): SessionRepo | undefined =>
  name === undefined ? undefined : repos.find((repo) => repo.name === name);

/** Whether something of the session repo `sessionRepoId` shows under `scope` (a session repo id). */
export const inScope = (scope: string | undefined, sessionRepoId: string | undefined): boolean =>
  scope === undefined || scope === sessionRepoId;

export const scopedRepos = <T extends { id: string }>(
  repos: readonly T[],
  scope: string | undefined,
): readonly T[] => (scope === undefined ? repos : repos.filter((repo) => repo.id === scope));
