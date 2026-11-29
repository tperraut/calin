# GitHub work: links, the Work page, actions and live state

Status: accepted · 2026-11-29

Pull requests, issues, CI runs and (optionally) one GitHub project, managed from Calin, with every
session linked to what it works on. There is no project switcher: a session starts from the home
repo and spans the repos it attaches; GitHub work is per repo, and all of it is reachable from one
page.

Every GitHub call goes through the one `gh` wrapper (`calin-git/src/github.rs`), has a stand-in
fixture in its tests, and never runs in dry run, where made-up but coherent data answers instead.

## 1. Links

A **link** ties a session to an issue or a pull request of a repo of the catalog
(`WorkLink`: session, repo, kind, number, URL, title, origin, head branch, when).

| Origin | Where it comes from |
| --- | --- |
| `started_from` | `Session.issue`, the issue the session was started from |
| `opened` | a `pull_request_opened` event: the session shipped it |
| `branch` | a `work_linked` event: a pull request Calin did not open whose head branch is the session's branch in that repo, found when Calin lists the repo's pull requests |
| `user` | a `work_linked` event: the user linked it (`POST /sessions/{id}/links`) |

- A session links at most once to an item, and an item may be linked to several sessions.
- A link is not limited to the session's attached repos: an issue of another repo of the catalog
  can be linked too.
- `work_unlinked` removes a `branch` or `user` link. The other two cannot be removed (409).
- The `work_links` index table is a projection of the logs: `work_linked` and
  `pull_request_opened`/`pull_request_updated` rows, rebuilt with the rest of the index. The
  `started_from` link is read from the session row. `Store::links(&LinkFilter)` is the one query:
  by session, repo, kind, number, and head branch, oldest first. It is what the workspace view of
  worktrees reads (sessions and pull requests per repo and branch).
- CI runs and project items are GitHub's own state, not links: a run belongs to a pull request by
  its head branch, a project item to an issue or pull request by its URL (sections 2 and 5).
- `GET /links` answers the same query over HTTP; `SessionDetail.links` holds a session's links.
