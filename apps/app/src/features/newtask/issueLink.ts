// The issues a task's text links: every GitHub issue link in it, and which registered repo each
// points at. The text is outside input, so only a full github.com issue link counts.

export type IssueLink = { owner: string; repo: string; number: number };

/** How many issues one task starts from; the server refuses more (`MAX_FROM_ISSUES`). */
export const MAX_LINKED_ISSUES = 10;

const ISSUE_LINK = /https?:\/\/github\.com\/([\w.-]+)\/([\w.-]+)\/issues\/([1-9][0-9]{0,9})\b/gi;

/** `owner/repo#number`, lower case: what makes two links the same issue. */
export const linkKey = (link: IssueLink): string =>
  `${link.owner}/${link.repo}#${link.number}`.toLowerCase();

/**
 * The issue links in `text`, in order of first appearance, each issue once, the first
 * `MAX_LINKED_ISSUES` of them; `more` counts the others, which are not sent.
 */
export function issueLinksIn(text: string): { links: IssueLink[]; more: number } {
  const seen = new Set<string>();
  const all: IssueLink[] = [];
  for (const [, owner, repo, number] of text.matchAll(ISSUE_LINK)) {
    if (owner === undefined || repo === undefined || number === undefined) continue;
    const link = { owner, repo, number: Number(number) };
    if (seen.has(linkKey(link))) continue;
    seen.add(linkKey(link));
    all.push(link);
  }
  return {
    links: all.slice(0, MAX_LINKED_ISSUES),
    more: Math.max(0, all.length - MAX_LINKED_ISSUES),
  };
}

/** Whether two reads of the text found the same issues, in the same order. */
export const sameLinks = (a: readonly IssueLink[], b: readonly IssueLink[]): boolean =>
  a.length === b.length &&
  a.every((link, index) => {
    const other = b[index];
    return other !== undefined && linkKey(link) === linkKey(other);
  });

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
