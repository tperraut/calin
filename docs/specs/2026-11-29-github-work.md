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
| `started_from` | `Session.issue`, the issue the session was started from; and, for a session started from several issues, a `work_linked` event for each issue after the first (integrations spec, section 2) |
| `opened` | a `work_linked` event the driver writes when a completed shell call of one of the session's agents created it, or Calin writes once GitHub and the calls on record say one of them opened it (below) |
| `branch` | a `work_linked` event: a pull request Calin did not open whose head branch is the session's branch in that repo, found when Calin lists the repo's pull requests |
| `user` | a `work_linked` event when the user links an item (`POST /sessions/{id}/links`) or asks the lead to review a pull request, or when the lead links one its task opened |

- **Review requests.** When the user explicitly asks to review an existing pull request, in
  the first message or a follow-up, the lead calls `link_pull_request` for each target as soon
  as it is clear, before delegating. A mention alone does not count. The lead asks about
  unclear targets and tells the user why a lookup failed.
  The tool takes a GitHub pull request `url` or a `repo` (catalog name or `owner/repo`) and
  positive `number`. Only the task's lead can call it. The live agent token identifies the
  root session. Calls from children fail. Calin resolves the base repository to its catalog
  ID and uses the manual link lookup for the title and address. The pull request
  appears in **Info → Pull requests** and on the task card. The API can remove the link.
  Linking writes nothing to GitHub and records no delivery. A repeat returns the
  existing link with its original origin and no new event. The manual route still returns 409.
  The lead may also call it for a pull request its own task opened that is still not linked:
  for the cases the rules below cannot see. The origin is then `user`.

- **Created by the agent.** A completed tool item (`item_completed`, tool kind `execute`, status
  `completed`) whose `input.command` runs `gh pr create`, `gh issue create` or a `gh api` call
  that posts to `repos/<o>/<r>/pulls|issues`, and whose `output` has the address `gh` printed
  alone on a line (`https://github.com/<o>/<r>/pull|issues/<n>`, or the created object's
  `html_url` for `gh api`), links the session whose driver saw it: `work_linked`, origin `opened`,
  caused by the item and by the agent that ran it (the lead, a subagent of its process, or the
  agent of a child session, whose own driver sees it). `calin_git::created_by_command` is the one
  pure recogniser. The command and the output are untrusted text: the command must run `gh` as
  a command word (not in a quoted string, a comment or a here-document; a `$(…)` in double
  quotes, a wrapper such as `rtk`, `gh pr new` and `gh -R … pr create` are left to the look at
  GitHub below, where the creation time decides), the address must parse
  strictly (host `github.com`, owner and repo charset, positive number, nothing around it), the
  number comes from the output only, and `owner/repo` must match a repo of the catalog
  (`repo_slug`, case-insensitive). The title is the command's plain `--title`, else `#<n>` until
  a listing says it. No request is made. The link is a display relation: nothing merges,
  closes or deletes because of it. `opened` links are shown like other links and cannot be
  unlinked. They are all a session keeps of its pull requests: their state is GitHub's, read by
  the watcher (section 4) and never written to a session's log.
- **Opened in a way the command does not show** (a script, a tool that is no shell, a lost
  address). Calin asks GitHub, beside the driver and never in dry run, and links with origin
  `opened`, the title and the head branch GitHub gives, caused by the call and as the agent that
  ran it. Issues are not looked for this way. A wrong `opened` link cannot be removed, while the
  lead can add a missing one: what is not clear links nothing.
  - **When it looks**: as a turn that made tool calls ends, and before that as a call ends whose
    output has the address of a pull request of a catalog repo that no session is linked to as
    `opened`. The address is untrusted: it is only a reason to look. A look is one request for the
    user's 100 newest pull requests, from their account (`viewer.pullRequests`; the search index
    lags behind a creation). It seeks those of catalog repos created since the call or the turn's
    first call began, or up to 2 hours before, to which no session is linked as `opened`.
  - **Who opened it** is one decision for every look, over all sessions active around the
    creation, from their logs and worktrees. Nothing is read when nothing is sought.
    - A session has a claim when it **names** the pull request: the head branch, where a branch
      stands in a command (`gh pr create --head`, a script's `--head`, the refspec of a
      `git push`, `git checkout -b`, `git switch -c`, `refs/heads/…`) or in what a script or a
      push printed (git's `-> name`, `/pull/new/name`, `refs/heads/name`, `branch=name`); or the
      address, in the output of a call that ran at the creation, give or take 2 seconds (GitHub
      cuts the time to the second, and clocks differ); or its worktree, on that branch now or
      when it was attached. For a head in a fork, only a creation or the address names it.
    - An explicit creation counts only for a pull request nothing it says contradicts: the
      repository of `-R` or of the API call, the head (`fix` is a branch of the repo itself,
      `me:fix` one of a fork), the addresses the call printed. It makes one pull request: once one
      is linked because of it, or when several fit it equally, it is no evidence for another.
      `gh pr create --dry-run` creates nothing.
    - A call that **only reads** is no evidence: `gh pr` other than `create`, the other groups of
      `gh`, `gh api` without a post, git's own commands, `curl` that sends nothing, text filters,
      and a tool named `get…`, `list…`, `read…`, `search…`, `view…` or `fetch…`. Nor is a
      delegation: what the subagent ran is on record itself. A program Calin does not know may
      open a pull request.
    - The strongest claim decides: an **explicit creation** (`gh pr create` or its API call with
      this head, or with none while it ran), then a call that may open one and ran at the
      creation, then the rest. One session with it is linked. Several are not, and that is logged.
    - The link needs the call that opened it: one that may open a pull request, and either ran at
      the creation or names it and began at most 2 hours before (it may have gone on in the
      background). So a running call alone, or a branch that was only pushed, links nothing: the
      user opens pull requests by hand meanwhile. A session on the branch without such a call is
      left to the `branch` rule.
    - A session whose log ends before its last indexed event, or whose log or worktree **cannot
      be read**, may be the one: no pull request created
      around its activity is decided, and the look is made again, until it is 2 hours old.
  - **Beside everything else**: one look is made at a time, and those that wait become one. The
    watcher's loop wakes the looks that are due and never waits for them. The rate limit pause
    and the budget's reserve (section 4) are checked before a look and again once it has its slot
    among the reads; what was not asked stays owed. A look without an answer is made again after
    the pull request poll (1 minute) doubled per failure, 30 minutes at most, and new turns do not
    wait for it. What is owed is kept in memory: each start makes one look for the 2 hours before
    the last activity on record, which stands for what a stop cut off.
- A session links at most once to an item, and an item may be linked to several sessions.
- A link is not limited to the session's attached repos: an issue of another repo of the catalog
  can be linked too.
- `work_unlinked` removes a `branch` or `user` link. The others cannot be removed (409).
- The `work_links` index table is a projection of the logs: the `work_linked`
  rows, rebuilt with the rest of the index. The
  `started_from` link is read from the session row. `Store::links(&LinkFilter)` is the one query:
  by session, repo, kind, number, and head branch, oldest first. It is what the workspace view of
  worktrees reads (sessions and pull requests per repo and branch).
- CI runs and project items are GitHub's own state, not links: a run belongs to a pull request by
  its head branch, a project item to an issue or pull request by its URL (sections 2 and 5).
- `GET /links` answers the same query over HTTP; `SessionDetail.links` holds a session's links.
- `DELETE /sessions/{id}/links` takes the repo ID, kind and number as query parameters.
  Adding and removing links require no confirmed action because a link changes nothing
  outside Calin.
- `Session.linked_issues` gives each issue a session is linked to by hand (repo, number, title),
  besides `Session.issue`, the one it started from, and the other issues of a session started
  from several. A session row shows them as "#4" beside its
  pull requests' states, and the repo strip shows them on the entry of their repo.
  `Session.linked_pull_requests` names each linked pull request, including the ones the agent
  created with `gh pr create`, for its row's chip (section 4). Both come from `Store::links`,
  without what the session was started from. A link or an unlink
  announces the session again at once.

## 2. The Work page

`/work`, in the sidebar and the phone's bar: the GitHub work of every repo of the catalog, with a
repo filter ("All repos" first) and three tabs.

| Tab | Route | What a row shows |
| --- | --- | --- |
| Issues | `GET /work/issues?repo=&state=open\|closed` | state (open; closed as completed or as not planned, from `gh`'s `stateReason`), repo, number, title, author, updated time, labels, linked sessions |
| Pull requests | `GET /work/pull-requests?repo=&state=open\|all` | state (draft, open, merged, closed), repo, number, title, author, updated time, checks, review, linked sessions; each also carries `owner/repo` and its added and removed lines |
| CI | `GET /work/runs?repo=` | state, repo, workflow, title, branch, event, updated time, the pull request of its branch and its sessions |

- "Every repo" is each available repo whose `origin` is on GitHub; others are left out without a
  word. A repo named in `repo` that is not on GitHub, or a `gh` that cannot be used, is a 409.
  In a list of every repo, a repo that fails is a `RepoProblem` and the others still answer.
- Pull requests include those Calin did not open. Listing a repo's pull requests links each
  session whose branch is a pull request's head branch (section 1).
- Every open pull request and issue of a repo (up to 1,000, GitHub's search limit), at most 50 of a
  list that also has closed ones, and 30 runs; the newest first across repos.
- **Nothing leaves the page because a read failed.** A repo that GitHub, or `gh`, could not answer
  for keeps the rows it had, of any age, and its `RepoProblem` carries `kept_at`, when they were
  read. The page does the same for a repo the server has nothing of, after a restart for one. A
  clone whose `origin` cannot be read keeps its rows too. A project that could not be read for a
  passing reason counts as such a failure, so the issues keep their fields. What the server kept
  lives in memory.
- **How old it is.** Both lists carry `updated_at`, their oldest read, and `next_read_at`, when that
  one is due again (the end of the keeping time, or of the rate limit's window). The page says both
  above the list on screen, and asks the server every 30 seconds, so a read that is due starts
  within that time. A list with a repo that failed is due at once; `updated_at` is 0 when nothing
  was ever read.
- A failing pull request carries `failing_check`, its first failing check's name, from the same
  read. The page asks for one pull request in full only when the list lacks that name, and never
  while GitHub's budget is short.
- A run belongs to the pull request of its head branch (the open one, else the newest).
- Issues and pull requests also carry `created_at`, `assignees` and, for pull requests, `labels`
  (all optional: a stand-in or an older `gh` may leave them out), and both lists carry `viewer`,
  the login `gh` is signed in as (read with `gh api user`, kept for a minute; the sample user in
  dry run). The page uses them to narrow and sort each table: Mine (written by or assigned to the
  viewer; off when `viewer` is unknown), one label, and a sort by update or creation date, newest
  or oldest first (an item without a creation date goes last). The choice is kept in this
  browser's UI state, per table, and the filtering and sorting happen in the app.
- `GET /repos/{id}/pull-requests/{number}` gives one pull request in full: body, comments,
  reviews, the reviewers asked, each check with its state and an `https` link, and the changed
  paths. `GET /repos/{id}/issues/{number}` now also carries the comments.
- **Review threads** (2026-12-15). The same answer carries `review_threads`: the line comments of
  the reviews, each a `ReviewThread` (path, line, resolved, outdated, the id of its review and its
  comments as `WorkComment`). They come from one more call, `gh api graphql` (`reviewThreads`),
  with at most 100 threads and 50 comments each; a body is cut at 65 536 characters, GitHub's own
  limit for a comment. When that call fails the pull request still answers, with no threads and a
  short `review_threads_problem`. The same call reads the bots asked to review
  (`reviewRequests`), which `gh pr view` leaves out: they join `review_requests`, and are missing
  from it when the call fails. Each review also carries its id, which a thread names. Dry run
  makes up one Copilot review with a body, one open thread and one resolved thread on the open
  sample pull request that has no review yet.
- `GET /repos/{id}/pull-requests/{number}/diff` gives the pull request's changed files with their
  patches (`PullRequestDiff`): each file has its path, status (added, modified, deleted,
  renamed), line counts, a `binary` flag and its hunks as text. Read only, with the same access as
  the page. The server runs `gh pr diff <number>` in the repo's clone and splits the unified patch
  by file (`calin-git`, `github/diff.rs`); a path or a line is text for display and never a path on
  the server. The answer holds at most 200 files and 1 MiB of patch text in all: the first file
  that does not fit, and every one after it, is left out and `truncated` is true. A binary file
  is listed without content. When GitHub refuses to render a diff of that many lines, the answer
  is no files with `truncated` true. Dry run answers the same three made-up files for every
  pull request (one modified, one added, one deleted), with no `gh` and no network.
- The pull request's page has two tabs under its header, which stays in place with the tab bar,
  in the side panel and in the dialog alike. **Conversation** is what the page shows: body,
  checks, comments, the box. **Files changed** (with the number of files once known) shows each
  file's path, status word, line counts and diff, read only with the task Changes tool's line
  renderer: no line comments, no review. A file's header folds it; a file with a very long patch
  starts folded. The diff is read when the tab is opened, not before; the last one read is kept
  and shows at once while it is read again. When `truncated`, the page says "The diff is too
  large to show in full" with a link to the pull request's files on GitHub. An issue has no tabs.
- Bodies and comments are outside input. Links are limited to `http(s)`. Pull request descriptions,
  comments and reviews can mix Markdown with inline formatting, collapsible sections and linked
  pictures. Code samples stay literal. Scripts, event handlers and arbitrary styles never run.
  Only GitHub images load automatically. Pictures can supply a dark version and must fit the
  preview at phone width, including in comparison tables. Refreshing unchanged messages keeps
  expanded sections and their loaded images. Other web images stay links. Issues and agent
  messages keep their existing Markdown behavior.
- Opening a PR never waits for images. The browser loads pictures near the viewport and keeps
  their links usable while they load. It can read images directly from `raw.githubusercontent.com`,
  `user-images.githubusercontent.com` and `private-user-images.githubusercontent.com` over HTTPS.
  For `github.com/user-attachments/assets/<UUID>`, the paired client requests
  `GET /github/attachments/{id}`. Calin accepts only an attachment UUID, builds the GitHub URL
  itself and uses its signed-in GitHub CLI. It serves sandboxed images up to 10 MiB. Up to four
  downloads run at once, independently of list reads. Simultaneous requests for the same ID
  share one download. A missing image or denied access leaves the link available. Dry run
  supplies a sample SVG offline.
- Detail pages: `/work/<repo id>/pull/<number>` and `/work/<repo id>/issue/<number>`. The pull
  request popover of a session's repo strip and the link chips lead there.
- Dry run: the sample issues, four sample pull requests (open with a failing check, draft with
  a check in progress that closes issue #3, merged and approved, draft with its checks passed), one run per sample and one on
  `main`.

## 3. Actions

Each action is a route and an explicit click of the user's on an issue or a pull request page.
Nothing in Calin calls them on its own. In dry run each changes the made-up items in memory, so
the page shows what the click did.

| Action | Route | Rules |
| --- | --- | --- |
| Comment | `POST …/issues/{n}/comments`, `POST …/pull-requests/{n}/comments` | 1 to 65 536 characters; posted with the user's `gh` login |
| Close or reopen an issue | `POST …/issues/{n}/state` | |
| Mark a draft ready | `POST …/pull-requests/{n}/ready` | 409 unless it is a draft |
| Ask for a review | `POST …/pull-requests/{n}/reviewers` | a login, `org/team` or `@copilot` (Copilot, passed to `gh pr edit --add-reviewer=@copilot` as it is); anything else is a 400 |
| Re-run failed jobs | `POST …/runs/{id}/rerun` | `gh run rerun --failed` |
| Send failing CI to the agent | `POST …/pull-requests/{n}/send-ci` | below |
| Start a session | `POST …/pull-requests/{n}/sessions` with `review` or `fix` | below; from an issue, `POST /sessions` with `issue` as before |
| Merge | `POST …/pull-requests/{n}/merge` with a method and `confirm` | below |

- Comment, close or reopen, mark ready, ask for a review, re-run, merge and the project's moves
  and additions are **confirmed actions** (section 7): each needs a single-use token that only
  the web app's own page can get.
- **A Copilot review that is running** (2026-12-30). The click reads the pull request again first
  and asks nothing when it cannot be read or is no longer open or a draft. The page says "Copilot
  reviewing…" on an open or draft pull request from the moment GitHub took the user's request,
  whether or not a read lists it yet. Reads can land out of order: they count by when they began, so
  one that began before the newest one followed, or before GitHub took the request, gives way to it,
  also for the click. Once a read listed Copilot among the reviewers asked, GitHub's list decides.
  While no read lists it, or when the call that names the bots failed (`review_threads_problem`),
  only a Copilot review that no read had shown when GitHub took the request, or at the last read
  that listed the request, ends it. Meanwhile the open preview reads the pull request again every 30
  s. A merged or closed pull request can keep its request on GitHub: it is never shown as being
  reviewed.
- **Merge.** Only from a button whose confirmation dialog names the pull request (number, title,
  repo), the method (merge, squash, rebase) and the head commit. The dialog asks for its
  confirmation token when it opens and again when the method changes; the token is bound to the
  pull request, the method and the head commit the dialog shows. The request carries the
  confirmed number and head commit; the server refuses (400) one that does not name the pull
  request in the path, and (409) one whose head commit is no longer the pull request's.
  409 unless it is open and not a draft. `gh pr merge <n> --merge|--squash|--rebase
  --match-head-commit=<sha>`, so GitHub itself refuses a head that moved after the click: never
  `--delete-branch`, `--admin` or `--auto`. No automation, workflow or poller merges, and the
  agents' tool endpoint has no merge.
- **Deleting a branch** (2026-12-09) is never part of a merge. Calin deletes a branch only as a
  confirmed action the user clicks, only a branch Calin created for a session, and only when that
  branch is merged; no automation, workflow, poller, retention rule or agent tool may reach it
  (workspace spec, section 2, "Cleaning up merged work").
- **After a merge** (2026-11-30), Calin **proposes**, and never does on its own, two independent
  choices for a session whose pull requests are all merged or closed, at least one merged:
  **Delete the worktree** (every worktree of the session still on disk) and **Archive the
  session** (workspace spec, section 5). Each is ticked by default only when it is safe: deleting
  when every worktree passes "safe to delete" (workspace spec, section 2) and no agent of the
  session may act; archiving when no agent may act. Otherwise it is unticked, with the reason
  beside it. **Do it** deletes through the confirmed `POST /worktrees/remove` (its own token, the
  branches kept, nothing unsaved discarded) and archives through `POST /sessions/{id}/archive`;
  **Not now** dismisses the offer for that session, remembered in this browser
  (`calin.afterMerge.v1`). The offer shows in the merge dialog once the merge from Calin is done,
  for each session linked to the pull request; on the session's page, under its header; and on
  the Worktrees page, on the session's rows, when the merge was seen by the poll. The pull
  requests counted are those the session opened and those linked to it, with their last-known
  state (`WorktreeInfo::pull_requests`). Nothing is offered when nothing is left to do: no
  worktree on disk and the session already archived.
- **Which method is preselected** (2026-11-30): **merge commit**. `PullRequestDetail::
  allowed_merge_methods` lists what the repository allows (`gh repo view
  --json=mergeCommitAllowed,rebaseMergeAllowed,squashMergeAllowed`, read with the pull request;
  empty when it could not be read, which offers every method). When merge commits are not
  allowed, the first allowed method of merge commit, squash, rebase is preselected and the dialog
  says why ("This repo does not allow merge commits"). Every method stays selectable: GitHub
  refuses one the repo does not allow, and the dialog shows its answer. Dry run allows all three.
- **Send failing CI.** The newest failed run of the pull request's branch: its failed jobs'
  names and the end of their log (`gh run view --log-failed`, the last 80 lines, at most 12 KB)
  go as a message to the session named, else to the newest linked session that is not archived,
  else to a new session started with the `fix` preset. 409 when no run of it failed.
- **Start a session from a pull request.** The session attaches the pull request's repo as a
  `write` worktree on the pull request's own head branch (fetched from `origin` when the clone
  does not have it; never forced), so pushing it updates that pull request. `review` asks the
  agent to read and report without changing files; `fix` names the failing checks and asks it
  to make them pass. The session is linked to the pull request. A pull request from a fork, one
  merged or closed, or one whose head is its base or the repo's default, test or
  production branch, is a 409.

## 4. Live state

Pull request and CI state is read again by the manager's one watcher, repo by repo.

- **What is watched**: each repo with a pull request linked to a session that is not `done`,
  `failed` or `cancelled`, and each repo the Work page listed in the last 10 minutes. Runs are
  read for both. A finished or archived session keeps its repo watched until GitHub has
  confirmed a merge or closure for each linked pull request. Absence from a
  list says nothing about state.
- **Outside the list**: after a successful read of every state, Calin checks up to 50
  missing, unresolved linked pull requests per repo. It uses `gh pr view` for one and
  a single `gh api graphql` query by number for several. Unread links go first on the
  first pass, then the least recently attempted go first, even after failures. One
  missing number does not discard the other answers. Calin skips this read during a pause
  or while the budget is low. After a merge or ready action, the lookup goes to that pull request
  if it is missing. The result updates existing entries without extending the list.
  A failed lookup leaves the next list refresh on schedule unless GitHub reports a rate limit.
- **An agent's merge**: when a shell call that ran `gh pr merge`, or the same merge through
  `gh api`, ends, Calin at once reads again each repo where the task (its root session and those
  below it) has a linked pull request not known to be merged or closed. A call that failed counts,
  since `--delete-branch` can fail locally after GitHub merged. A command left running in the
  background is read for again when it ends. Calin only reads, beside the agent's work and within
  the parallel reads below, even with the watcher off; a rate limit pause still holds. A merge that Calin cannot see in the
  command (a script, `--auto` completed later) waits for the watcher.
- **Links the agent made**: the watcher also checks links from `gh pr create`
  after a restart, even for an archived task. Opening a preview supplies the same state
  immediately. A failed read or an omission leaves the last observation intact. When there
  is none, the link stays unread. These observations live in memory and leave the session
  history and the link's origin unchanged.
- **One state per pull request**: lists and individual reads share the latest GitHub
  observation per repo and number. A merge is final. Otherwise a newer GitHub update wins,
  including a reopen, with the latest read breaking ties. A detail read does not renew
  the lifetime of a list. List reads run one at a time for each repo.
- **Open ones from two lists**: a request for the open pull requests is answered from the open
  list, brought up to date with each new list of every state: the ones both hold as the newer read
  has them, plus the open ones only the list of every state holds. An open pull request that list
  lacks stays until the open list is read again. A list of every state counts as a read of the open
  list only when it is whole (fewer than 50) and lacks none of them.
- **Reads per repo**: `gh run list --limit=30`, and the pull requests in one of two lists kept
  apart on a board: `gh pr list --state=open --limit=1000` and `gh pr list --state=all --limit=50`.
  Showing open pull requests reads the open list (or cuts it from a fresh and whole list of every state);
  only the "All" filter, the CI tab (a run's pull request may be merged) and a repo with linked
  sessions (a merge must be seen) read every state. The Work page answers from the board while a
  list is younger than the keeping time (below), and `fresh=true` (on `GET /work/pull-requests`,
  `/work/runs` and `/work/issues`; the page's Refresh) reads again. `updated_at` of a list is
  when its oldest part was read: the page shows "updated … ago". The page reads the server's
  lists again every 30 seconds while it is open, which costs GitHub nothing between two due reads.
- **Issues are kept like pull requests**: each repo's issues, per state and per "assigned to me"
  or everyone's, and the project fields read with them, are one entry of the board, reused while
  younger than the keeping time. An entry is of the project that was set when it was read: a
  changed project is a new read. A failed read of the project fields is kept with the entry, so a
  missing scope is asked about again after the keeping time, or at once with `fresh=true`.
- **The viewer's issues are one search**: `GET /work/issues?assignee=me` over every repo asks
  `gh api graphql` once, `search(query:"is:issue is:open assignee:@me archived:false
  sort:created-desc", type:ISSUE, first:100)`, with each issue's repository and, when a project is
  set, its project fields in the same query, and keeps what it finds for each registered repo
  (matched on the `owner/name` of its `origin`, not case sensitive; other repos' issues are
  dropped). Repos with none get an empty entry. A repo whose remote names no repository is read
  by its own `gh issue list`, and so is every repo when GitHub has more than 100 such issues
  (`pageInfo.hasNextPage`). If GitHub refuses the project part (no scope), the search is asked
  again without it and the listing carries the `project_problem`. A repo that was renamed on
  GitHub since its `origin` was set cannot be matched to the search's answer and shows no issue
  until its remote is updated. Issues of an archived repo are not in "mine".
- **Interval**: `Settings.github_refresh_minutes`, 0 to 120, default 5 (a fresh install keeps what
  the Work page read for 5 minutes); 0 turns the watcher off. Off in dry run, which never calls
  `gh`.
- **Keeping floor**: what the Work page reads is kept for at least 2 minutes
  (`WORK_KEEP_FLOOR`) even when the interval is 0 (watcher off). The keeping time is the interval
  or the floor, whichever is longer, and longer still while the budget is low (below).
- **Back-off**: the watcher waits the interval doubled per failure in a row for a repo, at most
  30 minutes. Reads for the Work page do not back off on a plain failure.
- **Parallel reads**: the Work lists read at most 4 repos at a time (`GITHUB_PARALLEL`), across
  every list being read, so that the process stays within its file descriptors and GitHub's
  secondary limits. A process that cannot be started is this machine's failure and is worded so,
  not as GitHub's.
- **The limit**: when any read says GitHub's rate limit is reached (`is_rate_limit`), the board
  records it for every Work read and for the watcher, and Calin reads `gh api rate_limit` (free)
  once to learn when the window resets. Until then (the reset plus 5 seconds; 15 minutes when the
  window cannot be read or still has requests left, as for a secondary limit) no read reaches
  GitHub, `fresh` included. Every list answers from what was kept, of any age, with no problem
  per repo and one `github_limit` (`reached: true`, `resumes_at`, `remaining`, `limit`).
  Repos never read answer nothing.
- **The reserve**: after a list that read GitHub, and at most once a minute, `gh api rate_limit`
  is read; with fewer than 10 % of the GraphQL window left, the keeping time and the watcher's
  interval stretch until the window resets, and the lists carry `github_limit` with
  `reached: false`. `fresh=true` still reads: it is a deliberate act.
- **Names**: a repo's problem is not led by the repo's name; the list names it.
- **Sessions**: what a read finds about a pull request changes no session's log and no session's
  status, and starts nothing. Reading a repo's pull requests also links sessions by branch
  (section 1).
- **After an action of Calin's**: a successful merge or "ready for review" (Calin has no close
  action) reads the repo's pull requests again at once, every state, so the page and the
  sessions linked to it do not wait for the next round. A
  failure of that read is logged and never fails the action.
- **Telling the browser**: when the list of numbers changes, or a list or a detail read
  changes a cached state, checks, review or title, the server sends `work_changed { repo_id }`
  on the `sessions` topic, the one every page follows, with the same feed as `session_upserted`.
  The first successful read of a pull request counts as a change, even if the request
  is outside the list and the list itself did not change. Unchanged reads and dry runs
  send no frame. Info, an open preview and Work can refresh on this signal.
- **Session rows**: a row with any pull request shows one chip: the pull request icon and
  the count of the pull requests of the session and of the sessions it dispatched, each once
  (by repo and number): the ones in their `linked_pull_requests` (the same pull requests as their Links panels). The chip takes
  GitHub's color of the most urgent state (DESIGN.md "GitHub states"): open while any is
  open, draft when all in play are drafts, merged or closed when all are, else Pencil. A dot
  beside the count marks what needs the reader: Danger for failing checks on one in play, else
  Attention for requested changes. Its name says the count and the state ("5 pull requests,
  checks failing"). A link whose state is unknown counts as linked, as in "2 open, 1 linked".
  It contributes no open state or checks.
- **The card**: hovering the chip (after a short delay), focusing it with the keyboard, or
  clicking it opens a card (the shared popover; a sheet on a phone). It lists the same pull
  requests, open first (failing checks first), then drafts, merged, closed: the title; the state
  with its icon, and checks and review when known; `owner/repo`; `#number`; `+added −removed`;
  and for one the session did not open, how it is linked, in the Links panel's words ("linked by
  hand", "on its branch", "impact report"). An entry leads to its Work page; a small link opens
  it on GitHub. The entries come from `GET /sessions/{id}/pull-requests` when the card opens:
  the shared state for each pull request in the tree. For each link (`Store::links`, by session and
  kind) it includes `owner/repo` and the lines from the last read, or the samples in dry run. A
  linked pull request Calin has yet to read carries `unread: true`. Info and the card show the link's
  title and treat the state as unknown. The placeholder `open` in the response cannot
  establish that the pull request is open. The route never asks GitHub. It answers
  for any session the caller may read, like `GET /sessions/{id}`.

## 5. One GitHub project, optional

- `Settings.github_project` names at most one project for the home repo, as `owner/number` or
  the project's URL; `Settings.project_auto_move` (off by default) lets Calin move its items:
  the item of a pull request a session opened (origin `opened`), to the state the watcher last read.
  With no project named, nothing of this shows: `GET /project` answers `configured: false`, the
  Work page has no Project tab, the issue page no "Add to project".
- `GET /project` reads the project (`gh project view`, `field-list`, `item-list --limit=200`)
  and groups its items by the single-select field named `Status`. Each item names its issue or
  pull request, the catalog repo whose remote is its repository, and that item's sessions.
- Doctor shows “Checking…” while it waits for `GET /project`. Only the latest check can replace
  that text with the result or, if the request fails, “Couldn’t check the project.”
- `POST /project/items/{id}/status` moves an item (`gh project item-edit`); `POST /project/items`
  adds an issue or pull request of the catalog (`gh project item-add`). An unknown item or status
  is a 404; no project named is a 409.
- `gh project` needs the token's `read:project` scope to read and `project` to change a project.
  Without it the view says so and gives the command to run (`gh auth refresh -s read:project`
  for a read, `gh auth refresh -s project` for a move or an addition); Calin never runs it.
- `GET /work/issues` adds, to each issue in the project, its `status`, `sprint` and `priority`
  (`Status` and `Priority` are single-select fields, each with its `rank`: the option's place in
  the field, which is the board's order for Status), from one GraphQL search per repo (in the one search for the viewer's issues, section 4). When the
  project is set but those reads fail, the answer carries one `project_problem` for the listing
  (`kind`: `scope`, `not_found` or `unreadable`; `message`; `command` for `scope`), never a
  per-repo problem and never a red line: the web app shows it as a muted line. When no issue of
  the listing is in the project, Calin asks for the project's title once (as an organization,
  then as a user, remembered five minutes when the answer is final): a title means the columns
  show with "None" values, "not found" is `not_found`.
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

## 7. Confirmed actions

An agent runs as the user, on the user's machine, with a shell. Without more, any process there
can call the API like the web app does: in local mode nobody signs in, and the `Origin` header a
browser sends can be typed by anyone. A **confirmed action** is one an agent must not trigger by
itself: it needs a **confirmation token**, which only the web app's own page can get.

| Action | Route | Bound to |
| --- | --- | --- |
| Merge | `POST /repos/{id}/pull-requests/{n}/merge` | repo, number, method, head commit |
| Comment as the user | `POST …/issues/{n}/comments`, `POST …/pull-requests/{n}/comments` | repo, kind, number |
| Close or reopen an issue | `POST …/issues/{n}/state` | repo, number, the new state |
| Mark ready | `POST …/pull-requests/{n}/ready` | repo, number |
| Ask for a review | `POST …/pull-requests/{n}/reviewers` | repo, number, the reviewer |
| Re-run failed jobs | `POST …/runs/{id}/rerun` | repo, run |
| Add to or move in the project | `POST /project/items`, `POST /project/items/{id}/status` | the item, the status |
| Remove worktrees | `POST /worktrees/remove` | the worktrees and both flags |
| Clean up merged work | `POST /worktrees/cleanup` | the scope, each worktree and branch with the commits the dialog showed (local and on `origin`), `discard_unsaved` |
| Delete an attachment | `DELETE /sessions/{id}/attachments/{a}`, `DELETE /attachments/{a}` | the attachment |
| Save or commit a workflow | `PUT /workflows/{id}` | the workflow, commit or not |

**The token.** `POST /confirmations` with the action (`ConfirmAction`) answers a token: 256
random bits, valid 10 minutes, good for one request. The route of the action takes it in the
`X-Calin-Confirm` header, redeems it (it is gone, whatever happens next), and compares what it
was bound to with what the request asks; any difference is a 403. The web app asks for a token
at the click (for the merge, when its dialog opens and when the method changes) and sends the
action at once. The server keeps at most 16 tokens per browser and 256 in all; the oldest goes
first.

**Who gets a token.** `POST /confirmations` answers only a browser of the user's:

- **Public mode**: a caller signed in with a browser session (the `HttpOnly` session cookie).
  A device token is refused (403), on that route and on every confirmed action.
- **Local mode**: a **paired browser**. The first browser that opens Calin pairs. Its secret
  comes in two halves that travel apart: `calin_browser`, an `HttpOnly; SameSite=Strict;
  Path=/api` cookie no script can read, and a **key** in the pairing answer's body, which the
  page keeps in its own storage and sends in the `x-calin-browser-key` header. Both are needed.
  Cookies are shared by every port of a host, so a server an agent runs on another port of
  `127.0.0.1` could be sent the cookie; storage is scoped to the origin, port included, so it
  never gets the key. The server keeps the hash of both in `<home>/browsers.json` (mode 0600).
  Once one browser is paired, no other pairs without a **pairing code**: a paired browser asks
  for one in Settings (8 characters, 10 minutes, one use; a new code ends the earlier ones of the
  same browser; 5 wrong tries end every open code), and the new browser types it in its Settings. A `browsers.json` that cannot be read pairs nobody
  (409) until it is fixed or deleted and the server started again; it is never written over.
  `GET /browser` says whether the browser is paired; `POST /browser/pair` pairs it (first, or with
  a code); `POST /browser/codes` makes a code, and is `Access::Paired` in the route list so the
  lock holds before its handler runs. In public mode the last two are a 409.
- **The pairing link.** The page that makes a code also shows it as a link,
  `<origin>/pair#code=<code>`, and as a QR code of that link. The code rides in the fragment,
  which a browser never sends to a server or puts in a `Referer`, so it reaches no access log.
  The `/pair` page takes the code out of the address as it opens, says what pairing does, and
  sends it in the body of `POST /browser/pair` only when the user presses Pair: opening the link
  pairs nothing. The code stays the 8-character one: the link adds no reach to it, and 5 wrong
  tries still end every open code. The origin is the paired browser's own; in local mode it is a
  loopback address, which another device opens only through a tunnel to this machine.
- Always: `POST /confirmations`, `/browser/pair` and `/browser/codes` need an `Origin` whose
  authority is exactly the request's `Host` (the guard alone lets any loopback origin through, for
  the dev server), and the token, the key and the code travel in response bodies, which a page of
  another origin cannot read (no CORS header is ever sent).
- The tool endpoint of the agents is another route with its own token; it has no tool that
  reaches a confirmed action, and its token is not a credential anywhere else.

**What this protects against.** An agent, a script or a workflow that calls the API, with or
without a forged `Origin` and with or without a device token, cannot comment, close, merge,
re-run, remove, delete a branch or commit: it has no browser secret and no browser session. A web page of another
site cannot either (the guard, `SameSite=Strict`, and the token it cannot read). A merge
confirmed for one head commit cannot merge another: GitHub checks it (`--match-head-commit`).

**What it does not protect against.** A process running as the user can do what the user can:

- read the browser's own cookie store, or drive the user's browser profile;
- in local mode, on a fresh Calin home with no paired browser yet, open Calin before the user
  does and pair itself (the user's browser then says it is not paired: forget the pairing by
  deleting `<home>/browsers.json` with the server stopped);
- stop the server, delete `browsers.json` and start it again, or add a hash of its own to the
  file and wait for the next restart: the user's browser stays paired, so nothing looks wrong
  (the server logs how many browsers it read at each start);
- send 5 wrong pairing codes in a row, again and again, so that no second browser can pair
  (it cannot pair itself: there are 2^40 codes and at most 4 open);
- read `gh`'s own token and call GitHub directly, which Calin never could prevent.

It separates the web app from everything else on the machine that only speaks HTTP to Calin. It
does not prove a human clicked, and nothing in a browser can.

### 7.1 Paired-browser routes

A route that makes an agent act is **paired-only** (`Access::Paired` in the route list): in
local mode it is accepted only from a paired browser, with the same two halves as above (the
`calin_browser` cookie and the `x-calin-browser-key` header). There is **no token and no
dialog**: the web app already sends both halves on every request, so nothing changes for the
user once the browser is paired, and a session in Autonomous mode keeps running with no prompt.
In public mode these routes need what every route needs, a browser session or a device token:
a device token is a credential the user made on purpose for a client, and that client may
answer a question or start a session.

| Route | Why it is paired-only |
| --- | --- |
| `GET /github/attachments/{id}` | reads a potentially private image with the user's GitHub login |
| `POST /sessions` | starts an agent |
| `POST /sessions/{id}/messages` | gives an agent its next instruction |
| `POST /sessions/{id}/permissions/{request_id}` | lets an agent run a tool it asked for |
| `POST /sessions/{id}/questions/{question_id}` | answers for the user |
| `POST /sessions/{id}/resume` | starts an ended agent again |
| `POST /automations`, `PUT /automations/{id}` | schedules agents to start later |
| `POST /automations/{id}/run` | starts an automation's agent now |
| `POST /repos/{id}/pull-requests/{number}/sessions` | starts an agent on a pull request |
| `POST /repos/{id}/pull-requests/{number}/send-ci` | gives an agent the failing checks as an instruction |
| `POST /repos/{id}/pull-requests/{number}/impact` | starts an impact-report agent |
| `POST /sessions/{id}/archive`, `POST /sessions/{id}/unarchive` | hides an agent's work from the user, or brings it back (workspace spec, section 5) |
| `POST /browser/codes` | lets another browser pair (section 7) |
| `GET /browsers`, `DELETE /browsers/{id}` | lists the browsers that may make agents act, and unpairs one (section 7.2) |
| `GET /ws` | the event socket: every session's transcript, as it happens |
| `GET /sessions/{id}/terminals/ws` | a shell, as the user |
| `PUT /repos/{id}/default-branch`, `POST /repos/{id}/default-branch/refresh` | decides the branch new tasks start from and pull requests target (workspace spec, section 6, "A repo's default branch") |
| `PUT /repos/{id}/settings`, `POST /repo-proposals/{id}/accept`, `DELETE /repo-proposals/{id}` | sets a repo's branches and the commands Calin runs in worktrees; no agent or local process may accept a proposal an agent made (workspace spec, section 6, "Repo commands") |

Routes that change state without making an agent act stay `SignedIn`: stopping or interrupting
an agent (it stops, it does not act), settings, the repo catalog, links, uploads, attaching a
repo to a session, saving a file in a worktree and recreating a worktree (each is what a process
of the user's can already do to the files), and deleting an automation (nothing starts).

- **Refusal**: 403 "this browser is not paired with Calin: pair it in Settings, This browser",
  the same answer a confirmed action gives. A `browsers.json` that cannot be read refuses these
  routes too, until it is fixed.
- **Dry run** changes nothing here, as for confirmed actions: pairing is local and needs no
  network and no login, and the web app pairs the first browser by itself.
- **Server-side starts** do not go through HTTP and are not affected: an automation's schedule,
  a workflow's steps, an agent's own `dispatch` tool, the fallback to another runner and the
  plan-limit resume call the session manager directly.
- **Scripts**: a script that drives Calin over HTTP in local mode must pair like a browser
  (`POST /browser/pair` with a code from Settings, then send the cookie and the key). The e2e
  harness does this.
- **The sockets** take the key another way: a browser cannot set a header on a WebSocket
  handshake, so the page offers two subprotocols, `calin` and `calin-browser-key.<key>`, and the
  server answers `calin`. A script on a page cannot set a `Sec-` header itself, so only the page
  that holds the key sends it.
- **Cross-site requests.** For HTTP routes they were covered already: the guard refuses an
  `Origin` that is not loopback, `SameSite=Strict` keeps the cookie off other sites, a page on
  another loopback port gets the cookie but can never read the key, and a request that adds the
  key header needs a CORS preflight, which Calin never answers. The **sockets were not**: the
  guard lets every loopback origin through (for the dev server), and a WebSocket has no CORS, so
  before 2026-11-30 any page on a loopback port (an agent's dev server, say) could open the
  terminal socket and get a shell, or read every transcript. Both upgrades now need the key.
- **A browser that is not paired** gets no live updates: its event socket is refused until it
  pairs with a code, and then reconnects at once.

What this still does not protect against is the list above: a process running as the user can
read the browser's storage or drive its profile.

### 7.2 Listing and revoking paired browsers

Settings, This browser lists every paired browser under **Authorised devices**, and unpairs one.

- **What is kept.** Each entry of `browsers.json` holds, beside its id and hash, how it paired
  (`first`, with no code, or `code`), its `User-Agent` when it paired (control characters removed,
  200 characters at most) and when this server last saw it. The three are optional: a file written
  before them loads as it is, and its entries list with them empty. "Last seen" moves when a
  request proves the browser (a paired-only route, `GET /browser`, `POST /confirmations`), by
  steps of one minute, in memory; it reaches the file with the next pairing or revocation and on
  shutdown. The secret, the hash and the cookie never appear in a list or a log.
- **`GET /browsers`** (`Access::Paired`) answers `Vec<PairedBrowserInfo>`: the id, how it paired,
  the user agent, paired and last-seen times, and `current` for the asking browser, which comes
  first.
- **`DELETE /browsers/{id}`** (`Access::Paired`, and an `Origin` that is exactly the `Host`, like
  pairing) removes the entry and writes the file. At once: its secret is nobody (every
  paired-only and confirmed route refuses it with 403), the pairing codes it made end, and its
  open sockets (events and terminals) close; a socket of a paired browser rechecks on every
  revocation, and at least every minute. Its confirmation tokens are useless, since a token is
  redeemed only by the browser it was issued to. A browser may revoke itself: the answer then
  also clears its cookie. Unknown id: 404. When the file cannot be written, the browser is revoked
  in memory anyway and the answer is a 500 that says a restart could bring it back; the next
  write, or shutdown, retries.
- **The last browser stays.** Revoking the only paired browser is a 409. With none left, the
  next browser to open Calin would pair with no code (section 7) and nobody would see it happen.
  To start over, stop the server, delete `browsers.json` and start it again, as before.
- **Every paired browser has the same rights**, revoking included. A browser paired with a code
  that leaked can revoke the owner's browser and stay the only one; the owner then starts over
  as above. The list shows how each browser paired and when, so an unknown one is seen and
  revoked first.
- **Public mode** has no paired browsers: both routes are a 409. Its signed-in browsers and
  device tokens are listed and revoked on the same page, through their own routes (remote-access
  spec, sections 3 and 4).
