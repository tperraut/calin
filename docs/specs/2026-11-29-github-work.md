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

## 2. The Work page

`/work`, in the sidebar and the phone's bar: the GitHub work of every repo of the catalog, with a
repo filter ("All repos" first) and three tabs.

| Tab | Route | What a row shows |
| --- | --- | --- |
| Issues | `GET /work/issues?repo=&state=open\|closed` | state, repo, number, title, author, updated time, labels, linked sessions |
| Pull requests | `GET /work/pull-requests?repo=&state=open\|all` | state (draft, open, merged, closed), repo, number, title, author, updated time, checks, review, linked sessions |
| CI | `GET /work/runs?repo=` | state, repo, workflow, title, branch, event, updated time, the pull request of its branch and its sessions |

- "Every repo" is each available repo whose `origin` is on GitHub; others are left out without a
  word. A repo named in `repo` that is not on GitHub, or a `gh` that cannot be used, is a 409.
  In a list of every repo, a repo that fails is a `RepoProblem` and the others still answer.
- Pull requests include those Calin did not open. Listing a repo's pull requests links each
  session whose branch is a pull request's head branch (section 1).
- At most 50 pull requests and issues and 30 runs per repo; the newest first across repos.
- A run belongs to the pull request of its head branch (the open one, else the newest).
- `GET /repos/{id}/pull-requests/{number}` gives one pull request in full: body, comments,
  reviews, the reviewers asked, each check with its state and an `https` link, and the changed
  paths. `GET /repos/{id}/issues/{number}` now also carries the comments.
- Bodies and comments are outside input. They are rendered by the same Markdown renderer as the
  agents' text: no markup is parsed, links are `http(s)` only.
- Detail pages: `/work/<repo id>/pull/<number>` and `/work/<repo id>/issue/<number>`. The pull
  request popover of a session's repo strip and the link chips lead there.
- Dry run: the sample issues, three sample pull requests (open with a failing check, draft with
  a check in progress that closes issue #3, merged and approved), one run per sample and one on
  `main`, plus the made-up pull requests the dry run's ships recorded.

## 3. Actions

Each action is a route and an explicit click of the user's on an issue or a pull request page.
Nothing in Calin calls them on its own. In dry run each changes the made-up items in memory, so
the page shows what the click did.

| Action | Route | Rules |
| --- | --- | --- |
| Comment | `POST …/issues/{n}/comments`, `POST …/pull-requests/{n}/comments` | 1 to 65 536 characters; posted with the user's `gh` login |
| Close or reopen an issue | `POST …/issues/{n}/state` | |
| Mark a draft ready | `POST …/pull-requests/{n}/ready` | 409 unless it is a draft |
| Ask for a review | `POST …/pull-requests/{n}/reviewers` | a login or `org/team`; anything else is a 400 |
| Re-run failed jobs | `POST …/runs/{id}/rerun` | `gh run rerun --failed` |
| Send failing CI to the agent | `POST …/pull-requests/{n}/send-ci` | below |
| Start a session | `POST …/pull-requests/{n}/sessions` with `review` or `fix` | below; from an issue, `POST /sessions` with `issue` as before |
| Merge | `POST …/pull-requests/{n}/merge` with a method and `confirm` | below |

- **Merge.** Only from a button whose confirmation dialog names the pull request (number, title,
  repo) and the method (merge, squash, rebase). The request carries the confirmed number, and the
  server refuses (400) one that does not name the pull request in the path. 409 unless it is open
  and not a draft. A request without an `Origin` header is a 403: a browser always sends one, and
  the guard checks it is the app's; a script or an agent's shell on the same machine sends none
  unless it forges it, so this raises the bar without proving a human. `gh pr merge <n>
  --merge|--squash|--rebase`: never `--delete-branch`, `--admin` or `--auto`. No automation,
  workflow or poller merges, and the agents' tool endpoint has no merge.
- **Send failing CI.** The newest failed run of the pull request's branch: its failed jobs'
  names and the end of their log (`gh run view --log-failed`, the last 80 lines, at most 12 KB)
  go as a message to the session named, else to the newest linked session that is not `done`,
  else to a new session started with the `fix` preset. 409 when no run of it failed.
- **Start a session from a pull request.** The session attaches the pull request's repo as a
  `write` worktree on the pull request's own head branch (fetched from `origin` when the clone
  does not have it; never forced), so shipping it updates that pull request. `review` asks the
  agent to read and report without changing files; `fix` names the failing checks and asks it
  to make them pass. The session is linked to the pull request. A pull request from a fork, one
  merged or closed, or one whose head is its base or the repo's default branch, is a 409.

## 4. Live state

Pull request and CI state is read again outside shipping, by the manager's one watcher (the loop
that already looks at shipping sessions), repo by repo.

- **What is watched**: each repo with a pull request linked to a session that is not `done`,
  `failed` or `cancelled` (Calin has no archive yet; those three stand for it), and each repo the
  Work page listed in the last 10 minutes. Runs are read for the second kind only.
- **One read per repo**: `gh pr list --state=all --limit=50` (open is cut from it) and
  `gh run list --limit=30`. What they return is kept on a board; the Work page answers from it
  while it is younger than the interval, and `fresh=true` (the page's Refresh) reads again.
  `updated_at` of a list is when its oldest part was read: the page shows "updated … ago". The
  page reads the server's lists again every minute while it is open.
- **Interval**: `Settings.github_refresh_minutes`, 0 to 120, default 5; 0 turns the watcher and
  the board off. Off in dry run, which never calls `gh`.
- **Back-off**: a repo whose read fails waits the interval doubled per failure in a row, at most
  30 minutes. When `gh` says GitHub's rate limit is reached, nothing is read for 15 minutes.
- **Sessions**: a pull request a session opened that GitHub now describes differently goes to
  that session's driver, which appends `pull_request_updated`, the event shipping already uses.
  Shipping sessions keep their own per-pull-request look and are skipped here. Reading a repo's
  pull requests also links sessions by branch (section 1).
- **Session rows**: `Session.pull_requests` gives each pull request the session opened in short
  (number, state, checks, review); a row shows "#12 Checks failing", "#12 Draft", "#12 Merged".

## 5. One GitHub project, optional

- `Settings.github_project` names at most one project for the home repo, as `owner/number` or
  the project's URL; `Settings.project_auto_move` (off by default) lets Calin move its items.
  With no project named, nothing of this shows: `GET /project` answers `configured: false`, the
  Work page has no Project tab, the issue page no "Add to project".
- `GET /project` reads the project (`gh project view`, `field-list`, `item-list --limit=200`)
  and groups its items by the single-select field named `Status`. Each item names its issue or
  pull request, the catalog repo whose remote is its repository, and that item's sessions.
- `POST /project/items/{id}/status` moves an item (`gh project item-edit`); `POST /project/items`
  adds an issue or pull request of the catalog (`gh project item-add`). An unknown item or status
  is a 404; no project named is a 409.
- `gh project` needs the token's `project` scope. Without it the view says so and gives the
  command to run, `gh auth refresh -s project`; Calin never runs it.
- With auto-move on, each round of the watcher (section 4) moves an item that is a pull request
  a session opened: to a status named like "review" (else "progress") while it is open, to one
  named like "done" once merged; an item already there is left alone. Never in dry run.
- Dry run: a sample project of four columns over the first repo's samples; moves and additions
  are kept in memory.
- The `gh project` JSON shapes were not observed for real: the owner's token lacks the scope.

## 6. Impact reports

An impact report of a pull request is written for an architect and a product owner, after
cezar's `cez impact`: what changes for users and whether a public interface changes, what
changed by area, who is affected, the risks, what to test, and the changed paths each claim
rests on, ending with a recommendation.

- `POST …/pull-requests/{n}/impact` starts an ordinary session: a built-in prompt with the pull
  request's title, link, branches and changed paths (at most 200), the report's sections, and
  the instruction to read the change with `gh pr diff` and change nothing. The pull request's
  repo is attached `read`. The session is linked to the pull request with the origin `impact`.
  The permission mode is the request's, `ask` by default.
- The report is the lead agent's last finished text: it is stored in the session's log like any
  text. `GET /sessions/{id}/report` returns it (null until written), with the session's status;
  404 for a session that writes no report.
- The pull request's page lists its impact reports (from its linked sessions), renders each as
  Markdown (outside input, the agents' renderer), and posts one as a pull request comment only
  on a click. Rows of the Work page name the report's session like any linked session.
- Dry run: the prompt carries `demo: impact`, and the mock runner writes a sample report.
