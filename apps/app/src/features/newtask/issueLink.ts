// The issue a task's text links: the first GitHub issue link in it, and which registered repo
// it points at. The text is outside input, so only a full github.com issue link counts.

export type IssueLink = { owner: string; repo: string; number: number };

const ISSUE_LINK = /https?:\/\/github\.com\/([\w.-]+)\/([\w.-]+)\/issues\/([1-9][0-9]{0,9})\b/i;

/** The first issue link in `text`; `undefined` when there is none. */
export function issueLinkIn(text: string): IssueLink | undefined {
  const found = ISSUE_LINK.exec(text);
  if (found === null) return undefined;
  const [, owner, repo, number] = found;
  return owner === undefined || repo === undefined || number === undefined
    ? undefined
    : { owner, repo, number: Number(number) };
}

/** Whether two reads of the text found the same issue. */
export const sameLink = (a: IssueLink | undefined, b: IssueLink | undefined): boolean =>
  a?.owner === b?.owner && a?.repo === b?.repo && a?.number === b?.number;

/** `owner/repo`, lower case, of a git remote (`https://github.com/o/r.git`, `git@github.com:o/r`). */
export function ownerRepoOfRemote(remote: string | null | undefined): string | undefined {
  const found = /github\.com[:/]([\w.-]+)\/([\w.-]+?)(?:\.git)?\/?$/i.exec(remote ?? "");
  return found === null ? undefined : `${found[1]}/${found[2]}`.toLowerCase();
}

/** The registered repo a link points at: its remote or the URL the home repo declares for it. */
export function repoOfLink<T extends { remote_url: string | null; url: string | null }>(
  repos: readonly T[],
  link: IssueLink,
): T | undefined {
  const key = `${link.owner}/${link.repo}`.toLowerCase();
  return repos.find(
    (repo) => ownerRepoOfRemote(repo.remote_url) === key || ownerRepoOfRemote(repo.url) === key,
  );
}
