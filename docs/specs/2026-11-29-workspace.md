# Calin: the workspace around sessions

Date: 2026-11-29. Status: in progress. Extends `2026-11-26-calin-design.md`. Sections are added as
each feature is built; the route table in `crates/calin-proto/src/api.rs` refers to them.

## 1. Attachments

The user can give the agent files and images along with a message: by a button, by pasting, by
dropping them on the message box or the composer, and on a phone from the file picker or the
camera roll.

### Flow

1. Each file is uploaded on its own as soon as it is picked: `POST /attachments?name=<file name>`
   with the raw bytes as the body. The server checks it, keeps it in a staging folder and answers
   with an `Attachment` (`id`, `name`, `content_type`, `size`). The message box lists it as a chip
   with its size and a remove button (`DELETE /attachments/{id}` forgets a staged file). A refused
   file stays as a chip with the server's reason. The new task page and the message box of every
   agent's conversation share one implementation (`apps/app/src/features/attach/`). The staged
   files belong to the box, not to its draft: they are forgotten when the box goes to another
   agent, and a send that fails keeps them. The new task page's box outlives its page: its files
   stay, in this browser, with the text and the options until the task starts or another one is
   begun from an issue. The browser counts the day the server keeps a file from when it was
   picked, and shows an older one as a chip to attach again.
2. Sending names the staged ids: `CreateSessionRequest::attachments` or
   `SendMessageRequest::attachments`. The server moves the files into the session's folder and
   records them on the `user_message` event (`attachments`, absent when there are none). A message
   may then have no text.
3. The transcript shows each attachment under the message: an image as a thumbnail that opens the
   full image, any other file as a chip with its name and size that downloads it. Both come from
   `GET /sessions/{id}/attachments/{attachment_id}`.
4. The agent receives the message text followed by a list of the files' absolute paths, each with
   its type and size, and the instruction to open them with its file-reading tool. Claude Code's
   `Read` shows an image or a PDF to the model, so paths are the way for every runner and the
   runner interface does not change. Tried with the real CLIs: Claude Code reads an image by its
path with `Read`; Codex describes it too, with no tool item in the transcript.

### Storage

```
~/.calin/uploads/<id>/<name>                       staged, not yet sent; removed after a day
~/.calin/sessions/<session>/attachments/<id>/<name>  sent with a message of the session
```

Attachments live in the data directory, never inside a repo or a worktree, so an agent's commit
cannot pick them up. The attachments folder is read-only for the agent: the permission policy
allows reading it in every mode and refuses every write to it, like a repo attached `read`.

### What is accepted

| Kind | Recognised by | Served as |
| --- | --- | --- |
| PNG, JPEG, GIF, WebP | their leading bytes, whatever the name says | `image/png`, `image/jpeg`, `image/gif`, `image/webp`, inline |
| PDF | `%PDF-` | `application/pdf`, as a download |
| Any text file (code, logs, Markdown, CSV, JSON, SVG, HTML…) | valid UTF-8 without NUL bytes | `text/plain; charset=utf-8`, as a download |

Anything else is a 400 that names what is accepted. An empty file is a 400.

Limits: 20 MB per file (413 above it), 10 files and 50 MB per message (400 above them). The
uploads not yet sent share a room of 40 files and 200 MB (four full messages), across every
browser: an upload past it is a 409 that says to send or remove some first. The server reads at
most four uploads into memory at once; more wait their turn, and a body that takes more than two
minutes to arrive is a 408 that gives its turn back. Staged uploads older than a day are
removed when the server starts and before every upload. All of these are fixed; they cover
screenshots, logs and specs, and keep uploads in memory and on disk cheap.

The file name is reduced to its last path segment, characters other than letters, digits and
`. _ - + ( ) , @` and spaces become `_`, leading dots and spaces go, it is cut to 120 characters
keeping its extension, and an empty result becomes `file`. Ids are ULIDs; a route given anything
else answers 404 before touching the disk.

### Serving

`GET /sessions/{id}/attachments/{attachment_id}` answers with the type from the table, never the
one the browser sent: an SVG or HTML file is plain text and never runs. It also sets
`X-Content-Type-Options: nosniff`, `Content-Disposition` (`inline` for images, `attachment` for
the rest, with the sanitised name) and `Content-Security-Policy: default-src 'none'; sandbox`
in place of the app's own policy. Like every API answer it is `Cache-Control: no-store`, and like
every API route it needs a signed-in caller in public mode.

### Deleting

- One by one from the transcript: `DELETE /sessions/{id}/attachments/{attachment_id}` removes the
  file and appends `attachments_deleted` (`attachment_ids`). The message stays; the transcript
  shows the attachment as deleted. The trash button asks once more ("Delete?") before it deletes.
- All of a session's, as a choice when its worktrees are cleaned up (section 2).

## 2. Worktree clean-up

Every `write` repo of a session has a worktree. Nothing reclaims them on its own (design spec,
section 3, still lists that as future work); this page lets the user do it by hand, knowing what
each one holds.

### Where a worktree lives (2026-11-30)

The worktree of repo R for a session is created **inside R's main checkout**, at
`<R>/.worktrees/<folder>`, where `<folder>` is the title's slug (as in the branch name) and the
whole session id, lowercased (`add-a-health-check-01kb2m5s7q9zc4x8hvtpa3dwen`). One folder per
session and repo: two sessions never share one, even when their branch names collide (then the
second is refused because the branch is checked out elsewhere, as before).

- **Never committed.** When Calin first creates a worktree in a checkout, it adds `/.worktrees/`
  to that checkout's `info/exclude` (local to the clone, never the tracked `.gitignore`), once:
  the folder is never untracked, never listed as a change, and shows as ignored in the Files
  panel of a session that attaches the main checkout itself.
- **Never a repo of its own.** Repo discovery (`scan_roots`) and `calin home init --scan` stop at
  a folder that holds `.git`, so they never reach `.worktrees/` inside a checkout.
- **Safe names.** `<folder>` is made only of `a-z`, `0-9` and `-` (the branch slug), and the path
  is built by one function (`calin_git::session_worktree_path`) that refuses anything else: a
  title or a branch cannot reach outside `.worktrees/`.
- **A checkout that cannot hold it** (read-only, or `.worktrees` cannot be created): the attach
  fails with a message that names the folder; Calin never falls back to another place.
- **A `.worktrees` the repo holds itself** (a committed link or a file) is refused the same way:
  worktrees are only made in a real folder, so a link cannot send them outside the repo.
- **Deleting** checks that the folder is this session's: in the repo's `.worktrees/`, only a
  folder whose name ends with this session's id; in the data directory, only under the session's
  own `work/` folder. Never a link.
- **A session that attaches a repo `live`** (its main checkout, edited in place) can write in that
  checkout, `.worktrees/` included: the other sessions' worktrees of that repo are within its
  reach, which they were not in the data directory. Codex's writable roots cannot leave out a
  folder, so this is a known limit of `live` (decided 2026-11-30, open for the user).
- **Worktrees made before this change** stay where they are, under `sessions/<id>/work/<repo>` of
  the data directory: the stored path is the truth, nothing is moved. The Worktrees page lists
  both, deleting accepts both, and recreating puts a worktree back at its stored path.
- Everything that uses a worktree reads its stored path: the agent's working directory and
  additional directories (Claude and Codex), the setup command, the checks, the terminal and
  "safe to delete". Attachments stay in the data directory (`sessions/<id>/attachments/`), and
  `sessions/<id>/work/` remains the working directory of a session with no repo.

### Where a task starts (2026-12-28)

A new worktree starts at the tip of the repo's **default branch**, whatever the clone has checked
out. One function holds the rule (`calin_git::task_start_point`):

- `origin/<default>` as last fetched. Nothing is fetched when a task starts: offline use and dry
  run work the same.
- The local default branch instead, when it holds that commit and has more: unpushed commits, common
  in a home repo, are not left out. When the two diverged, `origin/<default>`.
- The clone's `HEAD` when the clone records no default branch for `origin` (it has no such remote, or
  no `refs/remotes/origin/HEAD`) or has no commit of it. `origin`'s copy of the branch checked out
  is never used instead: it may lack local commits.
- The commit of the task's own branch when that exists already: Calin stopped after making it and
  before recording the repo. No agent has worked there, so a retry records the start the first
  attempt used, even if the default branch changed since.

This does not apply to a child session (it starts at its parent's commit), a session on a pull
request's branch, a resumed session (its branch exists), or a repo attached `read` or `live`.

### The list

`GET /worktrees` lists every worktree Calin created that is still on disk, across all sessions
and repos, newest session first. Each `WorktreeInfo` has the session (id, title, status, last
activity), the repo (session repo id, registry id, name), the branch, the path, the size on disk,
the number of uncommitted paths, the number of unpushed commits, whether its own `origin`
branch exists (`upstream`), and the session's pull
requests for that repo (state, checks, review), from the links projection (github-work spec,
section 1): those the session opened, as it last recorded them, then those linked to it by branch
or by hand, with the state the work watcher last read, or open when it read none (so a guess
never makes a worktree "safe to delete"). A repo
attached `read` or `live` has no worktree and is not listed.

The list skips missing worktrees before running Git. It reads only the status fields it
shows. Counting ignored paths and commits unique to a detached HEAD belongs to the cleanup
checks. Independent reads may run in parallel with a fixed limit. Completion order never
changes the order of the rows.

The size is never measured on the request: the list gives the size last measured, or none
("size unknown") while a walk of the files runs in the background. A walk is started when no
size of that worktree is fresh (younger than ten minutes), never twice at once for one worktree,
and stops after five seconds, checked on every entry; a tree
that takes longer stays "size unknown" until the next try. The page reads the list again a few
times, two seconds apart, while a size is unknown, and sorts unknown sizes last.

Settings > Worktrees (`/settings/worktrees`) shows separate file and commit counts.
Uncommitted files include staged, unstaged and untracked paths. Unpushed commits are those
reachable from the session branch after excluding its recorded base and all remote-tracking
branches in the clone. The comparison uses local Git data and does not fetch.

Only queued, preparing, running and waiting sessions are **in use**. All other sessions
show **idle**, including review. File and commit counts appear independently
of activity. The cleanup preview checks the archive and merge rules separately.

The **safe to delete** criteria for the after-merge offer in the GitHub work spec are

- nothing uncommitted, nothing unpushed, and no live session on it (queued, preparing, running
  or waiting: its agent may still write there);
- with pull requests: every one merged or closed;
- with none (decided 2026-11-30): the branch has its own branch on `origin`
  (`WorktreeInfo.upstream`). No upstream is not safe, even with no new commit: nothing says the
  work was meant to go nowhere.

### Deleting

`POST /worktrees/remove` with the worktrees to remove (`session_id`, `session_repo_id`),
`discard_unsaved` and `delete_attachments`. For each one:

- A session that is `queued`, `preparing`, `running` or `waiting` is refused: its agent may be in
  the worktree.
- A worktree with uncommitted paths or unpushed commits is refused unless `discard_unsaved` is
  true. Settings uses the batch cleanup below.
- Otherwise the worktree's folder and its git registration are removed (this route never deletes
  the branch) and `worktree_removed` (`session_repo_id`) is appended to the session.
- With `delete_attachments`, every attachment of each session touched is deleted too, with an
  `attachments_deleted` event (section 1). The dialog's checkbox is off by default.

The answer lists what was removed and what was refused, with the reason; one refusal does not
stop the others.

### Afterwards

The session stays readable: its transcript, and its changes and diffs, which are read from the
branch in the clone (against the same base, section 8) while the worktree is gone and the branch exists. Its repo
strip marks the repo "worktree deleted" with **Recreate worktree** while the branch exists:
`POST /sessions/{id}/repos/{session_repo_id}/worktree` puts the worktree back on the same branch
at the same path, appends `worktree_restored`, then runs the repo's setup command in it as a first
attach does (a new worktree has no `node_modules` or `.venv`), shown as the same `setup` tool
item; a failed setup is said and the worktree stays. The request answers once the setup is done,
and the session takes no other command meanwhile (Stop included), for at most the setup limit
per worktree. The setup then runs on the branch as the agent left it, its own commits included:
the same trust as the agent's own commands in that worktree, and no approval is asked. Sending a
message to a session recreates its missing worktrees first. The Files and Terminal panels need
the worktree.

**Setup progress** (2026-11-30). Recreating stays blocking, but is never silent. While the
setup of a recreated worktree runs, what it prints reaches the `setup` item as
`item_delta` `output` events, at most two a second, each with what came since the last one
(its last 8 KiB when more came); the completed item still carries the whole tail (64 KiB). The
session header shows a notice above the transcript for each repo whose latest setup is running
or failed: the repo, the time since it started, and the last lines it printed (live, polite to
screen readers). A failed one keeps the notice, with the log and **Retry**:
`POST /sessions/{id}/repos/{session_repo_id}/setup` runs the repo's setup command again in the
worktree, as a recreate does (the same blocking, the same item), and answers 204 once it ended,
whether it passed or not; 409 when the worktree is gone, the repo has no setup command, the
session is not settled (its agent works: the Retry would hold it up, Stop included), or another
Retry of the session is on its way. A setup that passes clears the notice.

### Cleaning up merged work (2026-12-09)

**The rule.** Calin deletes a branch only as a confirmed action the user clicks, only a branch
Calin created for a session, and only when that branch is merged. No automation, workflow,
poller, retention rule or agent tool may reach it. Archiving deletes no worktree and no branch:
it only frees the build folders of the task's worktrees (section 5, "Freeing build folders"), and
the retention settings never delete a branch.

**Two entry points, one plan.** `GET /worktrees/cleanup?task=<id>` (signed in, like
`GET /worktrees`) answers a `CleanupPlan`: the items a clean-up would do and the repos it would
skip, each with its reason. With `task`, it covers that task's whole tree (a child session's
worktrees and branches belong to the task; the id of a child stands for its root); without it,
everything no active task uses (active: the tree's root is not archived). The web app asks for
the first when the user archives a task, and for the second from Settings → Worktrees. The plan
is read only: it changes nothing and fetches nothing.

The preview may inspect independent tasks in parallel within a fixed limit. A child's
merge decision still depends on its parent's decision. The preview checks for unsaved work
itself, and confirmation reads the facts again even if the list has just loaded.

**What an item may do.** For each `write` repo of a session (a `read` or `live` repo has neither
a worktree nor a branch of the session, and is never listed), one pure function
(`calin-core/src/cleanup.rs`) decides from facts read beforehand:

- **The worktree** is removed when it is on disk. With `task` the task's own; without it only a
  worktree of an archived task.
- **The branch** is deleted only when it is merged and nothing below refuses it (2026-12-10,
  after a security review). A pull request open or a draft on the branch always keeps it,
  whatever else is merged or in the target. Otherwise a branch is **merged** when:
  - **by pull request**: a pull request listed on that branch is merged on GitHub, the only
    signal after a squash or a rebase merge, **and** every commit of the branch, here
    and on `origin` as last fetched, is in that pull request's last commit (`headRefOid`, read
    with the list the watcher already makes: no extra request), **and** it was merged into the default branch or into a branch that is itself in the default branch. A
    commit made after the merge ("2 commits after pull request #7 was merged"), a pull request
    stacked on a branch that is not merged, or a last commit that is not known (not listed since
    the server started, or a commit the clone does not have) is not merged by pull request;
  - **by ancestry**: its tip is an ancestor of the branch its changes are measured against
    (section 8: `origin/<target>` when it exists, else the local one), and that branch is the
    default branch or is in it;
  - **by its parent**: a child session without a pull request of its own whose tip is in its
    parent's branch of that repo, the parent's branch being merged.

  A pull request closed without merge does not make it merged. A branch with no commit beyond
  its start and no pull request is **empty**: nothing was delivered, and nothing is lost; it is
  deleted like a merged one, said "empty", unless its worktree holds uncommitted work.
- **The branch on `origin`** goes with it only when `origin/<branch>` holds nothing the local
  branch does not ("origin has commits this machine does not" keeps it there), and only when the
  repo's pull requests were read since the server started (otherwise an open pull request on it,
  or based on it, could not be ruled out). The local branch goes either way; the item says why
  `origin` keeps its copy.
- **The agent's own branch.** An agent may make and push a branch of its own in the worktree.
  When the worktree is on a branch other than the session's, the item names it, never deletes
  it, and says what is known of its work by the same rule ("merged into main; on origin", "not
  merged: …"). The archive dialog's "everything is merged" requires it to be merged too.
- **Never touched**, each with its own reason: a branch Calin did not create for this session
  (Calin's are `calin/<slug>-<the last 6 characters of the session id>`, made when the repo was
  attached; a session started from a pull request works on that pull request's branch, which is
  never Calin's); the repo's default branch; a branch checked out in another worktree or in the
  clone itself; a branch another active task uses (any session outside this tree whose root is not
  archived, in any mode); a branch that is the base of an open pull request the server knows of;
  a session that is queued, preparing, running or waiting (its whole item is skipped).
- **Unsaved work** in a batch includes uncommitted paths and commits reachable only from the
  worktree's detached `HEAD`. Commits on a retained branch stay on it, even when unpushed.
  Commits on a branch eligible for deletion have already been delivered. Neither requires
  permission to discard commits. The separate `POST /worktrees/remove` route still checks
  all unpushed commits. An item with unsaved
  work is in the plan, marked; the action refuses it unless `discard_unsaved`, and then only up
  to the counts the item carries (below). Ignored paths (a `.env`, a build folder) are deleted
  with the worktree: the plan counts them and the dialog says so; they are not unsaved work.

**One confirmation per batch.** The Settings and archive dialogs list the selected worktrees
and show whether each branch would be deleted locally or both locally and on `origin`.
The choices to discard uncommitted files and unpushed commits start unchecked.
An item with both kinds of work requires both choices. The selection counts update
before confirmation. Only selected items enter the confirmed request. No second prompt follows.
The server checks each item's limits again before removing its worktree.

`CleanupPlan::all_merged` (task scope) is true when every `write` repo of the tree is either
deletable as merged or empty, or has nothing left: the archive dialog offers worktrees and branches
only then. It also appears for a task that has containers (below).

**Doing it.** `POST /worktrees/cleanup` with `CleanupRequest` (the scope, the items as the dialog
showed them, `discard_unsaved`) is a confirmed action (GitHub work spec, section 7): its token is
bound to the whole request, so a token for one plan does not run another, and each item carries
the commits the confirmation named and the unsaved work it showed (`uncommitted`,
`unsaved_commits`). The server reads the facts again and runs the same function: an item is
refused when its task is not archived (the archive dialog archives first), when the function no
longer agrees, when a tip, the worktree or the branch changed since the dialog read them, or when
it now holds more unsaved work than it showed: `discard_unsaved` never reaches work the dialog
did not name, and an item shown clean is never deleted with unsaved work. Then, per item, in the session's driver (no turn starts meanwhile): the worktree is
removed as `POST /worktrees/remove` does (`worktree_removed`); then the branch is deleted in the
clone with `git update-ref -d refs/heads/<branch> <tip>`, which fails when the tip moved, never
`git branch -D`; then, when `origin/<branch>` was known at a commit, on `origin` with
`git push --force-with-lease=refs/heads/<branch>:<that commit> origin :refs/heads/<branch>`, which
the remote refuses when someone pushed since. A remote that refuses (protected branch, no
permission, offline) is said for that item, its message cut to 300 characters; the local deletion
stands. Then `branch_deleted` (`session_repo_id`, `branch`, `tip`, `local`, `remote`) is appended
to the session. One refusal never stops the other items. In dry run nothing reaches a remote: the
plan never names a remote branch.

**Afterwards.** The session stays readable. Its changes are read from the branch while it exists;
once it is deleted `RepoChanges::branch_deleted` is true and its files are empty, never an error,
and the Changes view says the branch was deleted. Explicitly recreating the worktree is a 409
while the branch is gone. No ref is kept alive to hide the deletion.

Continuing a task reuses each surviving local branch at its current tip. If a session's own
branch is gone, Calin creates it again under the same name at the default branch's last known
commit (`origin/<default>`, then the local default), at the original worktree path. It runs setup
and tells the agent to use the handoff or review the task history and current code before working.
A live or resumable conversation keeps its context. If the agent has no conversation to resume,
Calin rebuilds the [checkpoint](2026-12-17-idle-handoff.md) from the task log. If it cannot build
a safe, complete checkpoint, it supplies the original objective when safe and asks the agent to
review the current code and Git history.
A missing pull request branch supplied to the session is never invented.

### Containers of a task (2026-12-31)

A container an agent started, such as a test database, outlives the agent and its task. Calin lists
the containers of a task and removes those the user picks. Nothing else removes one: no
automation, workflow, poller, retention rule or agent tool.

- **The label.** The system prompt of every agent, lead or child, on any runner, asks it to put
  `calin.session=<its session id>` on each container it starts with podman or docker, Compose
  services included, without committing the label to a repo. A container without the label, or whose
  label names a session Calin does not know, is never listed nor touched. An agent may forget the
  label: its container is then not seen.
- **The list.** `CleanupPlan::containers`, with the plan's scope: with `task`, the containers of
  every session of the task's tree; without it, those of the sessions of archived tasks. The
  containers of imported sessions are left alone. Each has its full id, engine, name, image,
  session, whether it runs and whether it was started with `--rm`. Stopped ones are listed.
- **The engines.** `podman` and `docker`, those that are installed, both through the command line of
  Docker (`server/internal/containers`). `docker` may be an alias of podman: a container both list
  is podman's. `CALIN_CONTAINER_BIN` names one engine to use instead. The plan is read before a task
  is archived, so the engines are asked beside git and have three seconds in all: one that is
  missing, fails or is late adds nothing to the list, which the server's log says. Dry run asks
  none, unless `CALIN_CONTAINER_BIN` is set (the browser checks name a stand-in).
- **The dialog.** The containers show in the clean-up dialog, each with its own box, unticked. It
  says that the data inside a removed container is lost, that its volumes are kept, and that one
  started with `--rm` may lose its anonymous volumes (podman 5.8 keeps them on this removal; for
  docker it is not checked). When a task is
  archived, the dialog appears when the clean-up of its merged work is offered, or when it has
  containers. If the task is not all merged, the dialog shows its containers alone.
- **Removing.** `CleanupRequest::containers` names the chosen ones (full id, engine, session) and
  `ConfirmCleanUp` carries them, so the token is bound to exactly these. They go before the
  worktrees, which they may still write in; what may go of those is read
  after. For each, in the driver of the container's session (no turn of it starts meanwhile), the
  server checks that the task is archived and the session is not in a turn, reads the container
  again by its full id, and refuses when its label is not the one the dialog showed. Then it runs
  `container rm --force <full id>`, which stops it first, for at most one minute, and never with a
  flag that deletes volumes. `CleanupResult::containers` says what became of each; one refusal stops
  no other. A background command the session left does not hold a removal back: it may be the one
  that runs the container. Nothing is recorded in the session's log.

## 3. Keyboard shortcuts

> The app in `apps/app` has its own, shorter table: "Shortcuts of the current app" at the end of this
> section. What comes before it describes the web app that `apps/app` replaced.

One registry of commands (`apps/web/src/lib/shortcuts.ts`): an id, a label, a default key and a
scope (everywhere, or on a session's page). Every key handler of the app reads its key from it,
through one keydown listener (`state/shortcuts.ts`); a component registers what a command does
while it is on screen, and the newest registration wins.

| Command | Default |
| --- | --- |
| Command palette | Mod+K |
| New session | Alt+N |
| Fold the sidebar | Mod+B |
| Next / previous session, in the list's order | Alt+↓ / Alt+↑ |
| Next / previous session that needs you | Alt+Shift+↓ / Alt+Shift+↑ |
| Transcript, Changes, Files, Terminal, Graph | Alt+1 … Alt+5 |
| Focus the message box | Alt+M |
| Send (in the message box and the composer) | Mod+Enter |
| Stop the agent | Alt+Shift+S |
| Allow / deny the pending request | Alt+A / Alt+D |
| Work, Automations, Usage, Settings | Alt+W, Alt+Shift+A, Alt+U, Alt+, |
| Undo / redo (the workflow editor, section 4) | Mod+Z / Mod+Shift+Z |

`Mod` is Ctrl, or ⌘ on a Mac, and `Alt` is ⌥ Option there: labels, the palette and Settings say ⌥.
A key is named by the letter the layout prints when it is a plain letter, digit, `,`, `.` or `/`
(the key marked A is A on AZERTY too), and by the physical key otherwise: Option on a Mac types
another character (Option+P is "π", Option+E a dead key), so Option+P still names P. Recording a
key in Settings reads it the same way. Where a key fires:

- In a field or an editor, only chords with Ctrl, Alt or ⌘: a bare key is typing.
- In the terminal, never what the shell reads: Ctrl or Alt without Shift. ⌘ chords, and Ctrl or
  Alt with Shift, still fire.
- Send belongs to the field it submits, never to the page.

The palette (Mod+K) lists the commands that something on screen handles, then the sessions, ranked
by a loose match of what is typed (a substring first, then letters in order).

Settings → Keyboard lists every command with its key. Pressing a key records the next chord (Backspace
removes the key, Escape keeps it), a key shared by two commands is warned about (the first in the
list runs), and Reset puts back one default or all of them. The changes are kept in this browser
(`calin.shortcuts.v1`), like the other preferences. Each control that has a command shows its key
in its tooltip.

Open Work goes to `/work`, the page the "github" stream adds.

### Shortcuts of the current app

One table, `SHORTCUTS` in `apps/app/src/app/keys.ts`, holds each action with its default keys. The key
handler, the tooltips, `aria-keyshortcuts`, Search and Settings → Shortcuts read that table with the
user's changes over it, so all follow a change at once.

| Action | Default |
| --- | --- |
| Search | Mod+K |
| New task | Mod+J |
| Home terminal | Alt+H |
| Show or hide the left / right panel | Alt+E / Alt+A |
| Changes, Terminal (in a task) | Alt+C, Alt+T |

New task is not on Alt+N: Option+N types ~ on a Mac.

- **Matching.** By physical key (`KeyboardEvent.code`) and exactly the modifiers Mod, Alt and Shift. A
  key is named as on a US keyboard. A held key runs its shortcut once. A press that types a character
  with AltGr never runs one (Windows reports AltGr as Ctrl+Alt), except on an Apple system, where
  Option is Alt.
- **Changing.** A click on a row's keys records the next press and saves it. A modifier alone keeps
  recording; Escape or losing the focus cancels. The press does not run the shortcut it names. Reset
  brings one default back, unless another shortcut took it since.
- **Refused**, with the reason: keys without Mod or Alt, keys another shortcut has, keys Calin has no
  name for (media keys), Mod+S (saves) and Mod+Enter with or without Alt or Shift (sends). Mod+S is the
  key that prints S: on a layout where that is another key, that one is refused too, and a stored
  shortcut on it does not run.
- **Kept** in this browser, only what differs from the default, as `shortcuts` of the UI state, which
  Export and import carries. On reading, a change that is broken or refused is left out. When two
  changes clash, the later one in the table is left out, until no two shortcuts share keys.
- **Terminal.** The shell gets what xterm.js sends it, Ctrl+J included. ⌘ keys reach the app.
- **Saving.** In the settings, Mod+S clicks the Save button of the form that has the focus, else the
  page's own. A form without the focus is never saved. A disabled button does nothing, and nothing is saved behind an open dialog. The browser's
  own save dialog never opens in the settings.

## 4. Workflow editor

Workflows stay files versioned in the home repo (`.calin/workflows/<id>.yaml`, workflows spec,
section 1); the editor writes those files, nothing else.

- **Where.** Settings → Workflows has New workflow, and Edit and Copy on each file. The editor
  is `/workflows/<id>`; `/workflows/new` starts blank (start, one agent step on `{{task}}`, an
  end) or, with `?from=<id>`, from a copy.
- **Two views of one workflow.** The Graph tab draws the draft with the run view's layout and
  nodes (`WorkflowView` with its `edit` part). The side form edits the picked node: its id (edges
  follow a rename), the fields of its type (every type of the workflows spec, section 3: agent
  with prompt, fresh, verdicts, runner and model; check; loop; gate; ask; parallel with its
  branches; commit; end), where each output port leads (a node, or "ends the run"), and
  Delete. The YAML tab is the text itself.
- **The drawing.** It fits its frame when it opens, when the frame changes size and when a node
  or an edge comes or goes: in the orientation that shows it larger (across or down; it turns
  only when the other is 15 % larger), never below the zoom at which cards keep their text, and
  under the zoom buttons. Wheel, pinch, drag and the keys (`+`, `-`, `0`, arrows) zoom and pan as
  in the run view. A card shows the kind (icon and word), the id, and what matters: runner ·
  model and the prompt's first line for an agent, the command for a check, the limit of a loop,
  the message, question, branches or title of the others. A node the engine refuses something
  about has a red outline and "N problems" in its corner, and the words in its title and name.
  Every way out is a dot on the card's side, in port order, wired or not; dragging it to a node
  wires it there (the form's selects do the same from the keyboard). The picked node has a "+"
  beyond each free way out: the next kind picked in the palette over the drawing (a button per
  kind, with its icon) is added and wired there; the palette alone adds a node unwired. A node is
  picked by a tap, from the row of node buttons, or with the arrows and Enter on the drawing.
  Delete or Backspace on the drawing, or Delete node in the form, removes it (never `start`).
  On a phone the palette shows the kinds' icons (named for assistive technology) and wraps; the
  dots are not dragged on a touch screen, where the form's selects wire a way out.
- **Undo.** Undo and Redo (Mod+Z, Mod+Shift+Z, in the shortcut registry, section 3; buttons over
  the drawing) step through the graph's and the form's edits, up to 100. In a text field the
  field keeps the chord for its own undo. Typing in the YAML clears them: the box has its own.
- **One source of truth for YAML.** The web app has no YAML of its own. `POST /workflows/check`
  takes the YAML or the draft (the file's structure as JSON) and answers with both forms and the
  engine's problems (`calin_workflow::parse`), each pointing at its node or edge when it has one.
  A draft is written in the file's order (`version`, `name`, `description`, `budget_usd`,
  `nodes`, `edges`; each node `id` and `type` first). Editing the graph rewrites the YAML, so
  comments in the file do not survive a graph edit (the YAML writer keeps no comments); editing
  the YAML keeps the text as typed. The answer says `has_comments` (from the YAML parser's own
  comment events, so a `#` inside a prompt is not one); before the first graph or form edit of a
  text with comments the editor holds the edit and asks: drop the comments, or edit the YAML
  instead. The newest edit wins: an answer to an older text is dropped.
- **Saving.** Review and save shows the change as a diff against the file as read (all of it for
  a new file), then Save writes the file into the home repo's working tree and Save and commit
  also commits that file alone (`git commit --only`, whatever else is staged), as
  `feat(workflows): add <id>` or `feat(workflows): update <id>`. Nothing is pushed. A workflow
  the engine refuses is not saved (400); the id is lowercase letters, digits, `-` and `_`, never
  `quick` (400); without a home repo the editor says so and saving is a 409. A text over 1 MB
  is a 400, YAML is read with the loader's own reader (aliases cannot blow a small text up), and
  the file is read and written through `calin-git`'s path rules: never through a link, never
  outside the home repo.
- **Phone.** The list, the form and the YAML work at 360 px; the graph is drawn top to bottom at
  the phone's width, above the node buttons and the form, and its nodes are picked by a tap.

## 5. Archived sessions (2026-11-30)

A session that is over can be **archived**: it leaves the session list but stays whole, reachable
by its address and from every link to it, and can be unarchived at any time.

- `POST /sessions/{id}/archive` and `POST /sessions/{id}/unarchive` answer 204. Both are
  paired-browser routes (GitHub work spec, section 7.1): archiving hides an agent's work from the
  user, so a local process must not do it. Archiving a session whose agent may still act
  (`queued`, `preparing`, `running` or `waiting`) is a 409; archiving an archived session, or
  unarchiving one that is not, changes nothing and answers 204. Archiving makes the session
  `done`, and unarchiving always returns it to `review` (section 10). Unarchiving alone starts no
  turn.
- Each is a `session_archived` event (`archived: true` or `false`) in the session's log; the
  index keeps the newest as `Session::archived` (optional on the wire, false when absent; index
  schema 11). Worktrees, branches, containers and links stay; only build folders are freed (below).
  The web app may offer the clean-up of section 2, "Cleaning up merged work" and "Containers of a
  task", which is a confirmed action of its own.
- An archived session, and every session below it, takes no message and no resume (409
  "unarchive it first"). Its page opens
  as any task's, message box included: sending from it unarchives the task first, then sends,
  and a refused unarchive sends nothing and keeps the draft (2026-12-16, replacing a line in
  place of the message box). The session header has **Archive** while the session is settled.
- The session list has two tabs at its top, **Sessions** and **Archived** (with the count of
  archived sessions when there is one); the **Order** control applies to both, and the tab is
  remembered in the browser. **Sessions** hides archived sessions, and the children of an
  archived root with them; **Archived** lists exactly those, each marked "Archived". An
  archived row has its own **Unarchive** button beside the row's link (a 44 px target on a
  phone, reachable by keyboard); a child that is listed only because its root is archived has
  none: unarchiving the root brings it back. (2026-11-30, replacing a "Show archived" box.)

### Freeing build folders (2026-12-10)

An archived task keeps its worktrees, but not the gigabytes of build outputs and installed
dependencies in them (a `target/` of 2 to 5 GB, a `node_modules/`, a `.venv/`). Archiving frees
them; the next build or the setup command brings them back.

- **When.** After `session_archived` (`archived: true`) is written, in the background: archiving
  answers at once and never fails because of it. The archived session and every descendant are
  covered, each `write` repo whose worktree is on disk, one at a time, through the session's
  driver (so it never runs beside a removal, a recreate or a setup of the same session). Before
  each worktree the session must still be archived, or nothing more is done. A session with a
  terminal open is skipped whole: a shell in it may be building. An error (permission denied, a
  folder in use) is logged and that folder skipped.
- **What goes** (`calin-git/src/build_folders.rs`, one pure function `decide`). Git lists the
  wholly ignored directories of the worktree (`git ls-files --others --ignored --exclude-standard
  --directory`), topmost only: nothing tracked, nothing untracked that is not ignored, and nothing
  below what it lists is looked at. One of them is deleted only when all of these hold:
  1. it is a directory, not a link (a linked `node_modules` stays), and its real path is the one
     git named inside the worktree;
  2. git listed it as a wholly ignored directory;
  3. its name is one of the build folders of `BUILD_FOLDERS`, or its path ends with one of the
     paths of `BUILD_PATHS` (`.yarn/cache`, `Flutter/ephemeral`, `ios/.symlinks`), or it holds a
     `CACHEDIR.TAG` with the standard signature at its top (the Cache Directory Tagging marker
     Cargo writes in every `target/`);
  4. no file at its top looks like a secret (`.env*`, `*.pem`, `*.key`, `*.p12`, `*.jks`,
     `*.keystore`, `credentials*`, `secrets*`);
  5. no `.git` is in a folder between it and the worktree's root: the build folders of a nested
     repository or worktree (another session's, under `.worktrees/` or `.claude/worktrees/`) are
     never touched. A repository or worktree inside the build folder itself goes with it, work
     that is not committed or pushed included (2026-12-31, replacing a rule that kept the whole
     folder: one test repository in `target/` kept 15 GB). The folder is measured before the
     delete; one that cannot be walked in two minutes is kept. Rules 1 to 5 are read again right
     before the delete, as a folder on the way may have become a link during the walk
     (2026-12-10, after a security review).

  Files are never deleted, at any level (`.env`, `local.properties`, a keystore stay), and the
  folders a deleted one holds go with it. A generic name (`cache`, `lib`, `out`, `config`,
  `keys`) is never in the lists.
- **The repo's `clean` command** (2026-12-10). A repo may declare `clean` in `repos.yaml`
  (design spec, section 3). It runs first, in the worktree, through the setup runner (`sh -c`,
  no input, its own process group, killed with all it started after 5 minutes: deleting even a
  large `target/` takes a minute or two, and the job frees the tree's worktrees one at a time
  behind it), then the rule above runs as usual. It is skipped exactly when the rule is (a
  terminal open, the task unarchived). It is never guessed from a Makefile or `package.json`:
  the clean rules of real repos delete tracked files (`rm yarn.lock`, `flutter clean`) or drop
  a database. A failing or timed-out clean is logged and recorded, and the folders are freed
  all the same; archiving never fails because of it. `git status --porcelain
  --untracked-files=no` is read before and after: tracked files whose line changed are
  recorded, never restored (a file that had changes before and was changed again keeps its
  line, so it is not seen).
- **What is recorded.** For each worktree where something was freed or a clean ran, a
  `build_folders_freed` event in the archived session's log: the session and session repo it
  belongs to, the repo's name, the folders (relative to the worktree), the bytes they held, and
  `clean` (the command, `succeeded` / `failed` with how / `timed_out`, and `changed_tracked`).
  The transcript shows it as one line, for example "Build folders freed in web: node_modules
  (1.2 GB); clean ran; clean changed tracked files: yarn.lock".
- **Unarchiving.** After `session_archived` (`archived: false`), in the background, each repo
  that a `build_folders_freed` since the last archiving names and whose repo has a setup command
  gets that command run again, as **Retry** does (section 2, "Setup progress"); without a setup
  command nothing runs, the next build makes the folders again. A worktree freed after the task
  was unarchived gets its setup the same way, right after.

## 6. Home repo and repos from the web app (2026-11-30)

A first run needs no shell: the home repo is set up, and the repos found in a folder are added
to it, from Settings. One implementation serves the web app and `calin home init`: the scaffold
and the scan live in `calin-core` (`home_init`), `git init` in `calin-git`.

- **Folder picker.** `GET /folders?path=&hidden=` lists the sub-folders of `path` on the
  server's machine: names only, each marked when it holds `.git`, sorted, at most 1000
  (`truncated` beyond). No `path` starts at the user's home. `path` must be absolute (400);
  it is resolved (`..` and links) before it is read and the answer names the resolved path and
  its parent. A link to a folder is listed as a folder. Hidden folders only with
  `hidden=true`. Files are never listed and nothing is ever read from one. Missing is a 404,
  unreadable a 409. One picker component (breadcrumb, list, a typed path, "Select this
  folder") serves Home repo, Scan roots and Clone root in Settings, and both flows below.
- **Set up a home repo.** `POST /home/preview {path}` says what `calin home init <path>` would
  do, writing nothing: whether the folder exists, whether `git init` runs, the files it creates
  and those it keeps. `POST /home/init {path}` does it (the same guarantees: it never
  overwrites a file and never commits; `repos.yaml` is the commented example), then saves the
  folder as the home repo and answers the new settings. A folder where a link would take one of
  the scaffold's paths outside it (`scripts` linked elsewhere) is refused by both, before anything
  is written, through `calin-git`'s path rule. The home page says when no home repo
  is set and links to the set-up in Settings.
- **Add repos from a folder.** `POST /home/scan {path}` lists the git clones directly under
  the folder, as `calin home init --scan` finds them (hidden folders, `.worktrees` among them,
  and the home repo itself are skipped), with name, URL and whether the home repo declares it
  already (same URL, or, without one, same folder name). `POST /home/repos {folder, paths}`
  scans again, adds the clones at `paths` that are not declared to `.calin/repos.yaml` (under
  a name no repo has: `api-2` beside `api`), adds `folder` to the scan roots, and rescans.
  It needs a home repo (409); the web app leads to the set-up first.
- **What the file keeps.** The entries are inserted after the last line of the `repos:`
  block, at its indentation; nothing else in the file changes, comments included. A file that
  lists its repos on the `repos:` line itself (`repos: { a: … }`) is refused, as is a result
  that would not declare every repo the file declared before: nothing is lost, or nothing is
  written. A missing file is written as `calin home init` writes it. Text from the disk (a path,
  a folder name) goes into a comment only with its line breaks replaced, so a folder name cannot
  add a key such as `setup:`; the guess at `setup` and `checks` reads only small regular files.
- **Commit, separately.** Nothing above commits. `GET /home/status` says whether
  `.calin/repos.yaml` has uncommitted changes; Settings shows it with **Commit**, which commits
  that file alone as `chore(home): add repos` (`POST /home/commit`).
- **Access.** Every route above is `Paired` except `GET /home/status` (`SignedIn`: it says one
  yes or no about a file the settings already name) and `POST /home/commit` (`Confirmed`, as
  every commit for the user is). Listing folders and scanning them would be an oracle on the
  machine for any page or process on a loopback port, so they need the paired browser too.
  Set-up and adding repos create files outside the data directory, but overwrite nothing,
  never commit and are undone by deleting what they made, so they are `Paired`, not
  `Confirmed`: the page's own confirm step shows exactly what will be written.

### A repo's default branch (2026-12-28)

New tasks start from a repo's default branch, pull requests target it, and comparisons and clean-up
measure against it. The clone's `refs/remotes/origin/HEAD` is what all code reads. Git writes that
at the clone and does not follow a later change on GitHub, so Settings → Projects can correct it, for
every repo that has a clone. A repo whose `repos.yaml` entry has a `default_branch` takes it from
there ("A repo's branches" below); what follows is for the others, declared or not.

- **Refresh.** `POST /repos/{id}/default-branch/refresh` asks `origin` for its default branch,
  fetches that branch into its remote-tracking ref (the clone may never have seen it) and records
  it, over a branch chosen by hand. Git asks nothing on a terminal and is stopped after two minutes,
  hooks included. Local branches, tags and the checkout are not touched, whatever
  `remote.origin.fetch` says and even if the remote-tracking ref is a symbolic ref to a local
  branch: that ref then becomes a plain one. In dry run nothing is asked.
- **Choose.** `PUT /repos/{id}/default-branch {branch}` records one of `GET /repos/{id}/branches`:
  the branches of `origin` the clone has fetched. Any other name is a 404. It asks no network and
  changes the clone, never GitHub.
- A clone with no `origin` remote answers 409 to all three.
- A repo whose entry declares `default_branch` answers 409 to both writes, naming `repos.yaml`.
- **Only by hand.** No agent tool refreshes or sets it, and a rescan or a home pull sets it only to
  a declared `default_branch`.
- **What the list shows.** Both writes answer with the repo list. A repo registered by hand shows
  what its clone says at the start, at each rescan and after each write; `repos.json` no longer
  keeps a copy, and the one in an older file is ignored.
- **Access.** Both writes are `Paired`, as they decide where agents start. Listing is `SignedIn`.

### A repo's branches (2027-01-02)

An entry of `repos.yaml` may name three branches, each optional:

```yaml
repos:
  calin:
    default_branch: dev   # pull requests target it, new tasks start from it
    dev_branch: dev       # test environment (may be named qa or anything else)
    prod_branch: main     # production environment
```

- **Names only.** Calin does not know what deploys from a branch and never says that one does.
- **The declared default** is written to the clone's `origin/HEAD` each time the repo list is read
  from `repos.yaml`: at the start, at a rescan, after a home pull that moved, after a save and when a
  clone is registered under a declared name. It asks no network. When the clone does not have that branch of `origin`, or has no `origin`, the
  clone is left alone and the repo's `problem` says so; the rest of the list loads. When two
  entries share a clone and declare different defaults, the first one holds and the other has a
  `problem`. Removing the key
  leaves the clone as it is, until a refresh or a choice by hand.
- **A name no branch can have** (`git check-ref-format`, or one with hidden characters) is dropped
  when the list is read, and the repo's `problem` says so.
- **Editing.** `PUT /repos/{id}/settings` carries the three branches with the commands ("Repo
  commands" below): one save is one request and one write. The request holds only what was
  edited, and a key it leaves out stays as the file has it: a change made since the editor opened
  (an accepted proposal, a home pull) is kept. A blank branch removes its key. A name no
  branch can have is a 400. When the repo has a clone, a branch that changes must be one of `GET
  /repos/{id}/branches` (404 otherwise); one that stays as the file has it is not checked again.
- **What the list shows.** `default_branch` is the one in effect: the clone's, or the declared one
  while there is no clone. `declared_default_branch`, `dev_branch` and `prod_branch` are what the
  file says.
- **The editor** is one per repo, with one Save: the branches, then the commands. A repo that is not
  declared has only its default branch there, saved with `PUT /repos/{id}/default-branch`. The
  editor stays open when something was typed while it saved. **Refresh from GitHub** shows only while `default_branch` is not declared.
- **Shared branches.** A session never works on a pull request whose branch is the repo's default,
  test or production branch.
- **Agents are told** the branches Calin knows beside each repo, in the session briefing, the attach
  note and the answers of `list_repos` and `attach_repo`: "pull requests target `dev`; test
  environment `dev`; production `main`", without what is not set. The briefing also says to open
  pull requests against the default branch, and to target the production branch or merge into it
  only when the user asks. No agent tool writes a branch: `propose_repo_commands` is limited to the
  three commands.

### Repo commands (2026-12-10)

A repo's `setup`, `checks` and `clean` (design spec, section 3) are edited from Settings →
Projects, and an agent can propose them; only the user writes them.

- **Editing.** `PUT /repos/{id}/settings {default_branch, dev_branch, prod_branch, setup, checks,
  clean}` sets the branches ("A repo's branches" above) and the three commands of a repo
  `repos.yaml` declares (409 otherwise: a repo registered by hand has no entry to edit). Blank
  commands and check lines are dropped; a blank `setup` or `clean` or an empty `checks` removes
  its key. It goes through the writer of "What the file keeps": the entry must be written one key
  per line (`api:` followed by indented keys) or be empty (`api:`, `api: {}`); a one-line entry
  (`api: { url: … }`) or a `repos:` block on one line is refused, with nothing written. Only the
  line of each key whose value changes is written (with what it holds: a list or a block scalar under it); a key the
  entry lacks is added after its last line; comments and every other line stay. Each command is
  written as a YAML scalar (double-quoted, JSON escapes, unless it is a plain word), must be one
  line of printable text (no control character, tab, `U+2028`, `U+2029`, `U+FEFF`, nor a zero-width or bidirectional formatting character, so the command reviewed is the one that runs: 400) and at
  most 2000 characters, `checks` at most 50 commands. The result is parsed again and must declare
  every other repo and set unchanged and this repo exactly as edited, or nothing is written: a
  value can never add a key or a repo. The file is written only if it did not change since it was
  read. The repo list is then read again, so the commands apply at once, and the answer carries
  it with `HomeStatus`; **Commit** commits the file as for added repos.
- **Proposals.** The agent tool `propose_repo_commands {repo, setup?, checks?, clean?, reason}`
  never writes `repos.yaml`. It checks the values as editing does and that `repos.yaml` declares
  the repo, then keeps one `RepoProposal` per key in `<data dir>/repo_proposals.json`, replacing
  an older one for the same repo and key, and appends `repo_commands_proposed {repo_name, keys,
  reason}` to the proposing session's log; its transcript shows "Proposed setup and clean
  commands for web: …" with a link to Settings → Projects. The store is a file beside
  `repos.json`, not the event log: proposals are machine configuration that is replaced and
  deleted as the user decides, across sessions, which an append-only per-session log cannot do
  without a fold over every log. `GET /repo-proposals` lists them; Settings shows each under its
  repo with today's value, the proposed one and the reason. **Accept** (`POST
  /repo-proposals/{id}/accept`) writes that one key as editing does, then forgets the proposal;
  **Reject** (`DELETE /repo-proposals/{id}`) forgets it. 404 once decided or replaced.
- **Access.** Editing, accepting and rejecting are `Paired`: they set commands Calin runs in
  worktrees, and in local mode only the user's paired browser gets through, so neither an agent
  (whose tool token opens only the tool endpoint, which has no accept tool) nor another local
  process can accept a proposal. They are not `Confirmed`: they change a file in the home repo
  that is reviewed and committed separately, and Commit is the confirmed step. Listing proposals
  is `SignedIn`.
- **Agents are told** in the session briefing and the tool server's instructions to call
  `propose_repo_commands` when they change how a repo installs, builds or cleans.

## 7. Artifacts (2026-12-06)

The Artifacts tool and the Artifacts section of the Info panel show what a task produced: reports,
Markdown, pages, diagrams and images, whatever wrote them (a skill's shell command, a tool, an
agent, a child session).

### The artifacts folder (2026-12-26)

Every session, a child session included, has an artifacts folder: `sessions/<id>/work/artifacts/` in
the data directory. An agent creates every file meant for the user there, so the file is listed
instead of lost in `/tmp`.

- **Made before every start** of an agent, the first one and each resume. A link in its place is
  refused, as is one in place of the work folder, and the start fails: the agent would be let into
  whatever the link points to.
- **Known to the agent** by its system prompt (the path, and what goes there) and by
  `CALIN_ARTIFACTS_DIR` in its process's environment, for scripts and subagents, which do not see the
  prompt.
- **Open to the agent** like a `write` repo: it is one of the directories the agent starts with
  (`--add-dir` for Claude Code, a writable root for Codex), and the permission policy allows file
  tools in it when the session accepts edits, also when the agent works in a repo attached `read`.
  A session that asks about every edit asks about these too.
- **For the few files the user should open**: a file directly in it is a file for the user
  ("Two groups" below). Test pictures, drafts and other intermediate files go elsewhere in the
  work folder, not in a subfolder of it.
- A file that belongs to a repo's change still goes in the repo. Files elsewhere in the worktrees
  and the work folder are listed as other files, except archify pages.

### Why a file was missed (issue 8)

Until this section Calin had no model of an artifact at all: the tool was a placeholder and the
Info panel said "Not available yet". The only list of a session's files is `changes`, which is
git's view: a file git ignores is not in it. A skill such as archify writes
`.archify/<type>-<slug>-<time>/<slug>.html` from a shell command, in a folder repos ignore, so
neither the agent's file-write events nor `git status` ever name it.

### Two groups (2026-12-27)

On real tasks, agents' working files (copies of an app, temporary files, sets of test pictures)
took all 200 places of the list and pushed reports out of it. So each listed file is in one of
two groups, the field `for_user` of `Artifact`:

- **For the user**: a file directly in the session's `work/artifacts/`, or an archify page,
  `.archify/<one folder>/<name>.html` at the top of any directory the list reads, except
  `*.visual-check.html`. Archify is a special case because its skill writes there by default,
  whatever folder the agent was told about, and its pages are always meant to be opened.
- **Other files**: every other file the rule below lists, including those in subfolders of
  `work/artifacts/` and in an `artifacts/` folder inside a repo.

Each group keeps its own 200 most recent files, for a directory, for a session and for the task,
so other files never displace a file for the user.

### The rule

The list includes **untracked** files of an artifact kind last modified since the session
started. Calin skips known automated test output directories. Ignored files such as reports
in `.archify/` still count.

- **Kinds**, by extension only: Markdown (`.md`, `.markdown`), page (`.html`, `.htm`), diagram
  (`.svg`), image (`.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`). Any other file is never an artifact.
- **Directories**: the worktree of each `write` or `live` repo of the session, and its own work
  folder (where a session with no repo works), which holds its artifacts folder. A repo attached `read` is not the session's to
  change. A repo whose worktree was deleted has none listed.
- **Untracked** means absent from the current Git index (`git ls-files`). Edited tracked files
  stay out of the list. Staging a new file removes it on the next refresh. In a work folder
  without Git, every file passes this check.
- **Test output** is identified by directory, since a file does not record what wrote it.
  Calin skips coverage and test reports, snapshots and test screenshots in the paths listed
  in `crates/calin-git/src/artifacts.rs`. Custom output elsewhere can still appear.
- **Since the session began**: modification time at or after the session's `created_at`. This
  drops what a `live` repo already held and what a worktree checkout wrote.
- **Not entered**: `.git`, `.worktrees` (a `live` repo is the clone itself, and Calin keeps other
  sessions' worktrees there), the folders that hold other people's files (`node_modules`, `target`,
  `dist`, `build`, `vendor`, `.venv`, `venv`, `__pycache__`, `.cache`), and any folder below the
  root that holds a `.git` of its own (a nested checkout is another repository's files). Symbolic
  links are neither followed nor listed, a link in place of the work folder included.
- **Walk limit**: 50 000 directory entries in the artifacts folder (its subfolders count with the
  rest), as many in `.archify` and its request folders, and as many in all the rest. A huge tree
  elsewhere never hides a file for the user; more than 50 000 entries in one of these two folders
  can.
- **The task**: a task's artifacts are those of its root session and of every session it
  dispatched, each marked with the session that owns it, newest first.

The list is read from disk each time, so it follows the files and no event is added to the log.
Reading it walks the disk and runs git, so the web app reads it when it opens, when a session of
the task starts or changes status, and when the user presses Refresh in the Artifacts tool; not on
every event of a running agent. A file an agent deletes leaves the
list. A Markdown file the agent merely edited (a README) is listed too: the rule does not tell
a report from a changed doc.

### Finding artifacts

The Artifacts tool shows the files for the user as cards. Below them, the **Other files** section
gives their number and is closed by default; while it is closed, none of its previews is loaded.
A task with no file for the user says so above it. A group that has reached its limit says that only
the 200 most recent are shown. Info lists and counts only the files for the user; when there are
only other files, it says they are in the Artifacts tool.

Beside Refresh, **Search artifacts** filters the loaded cards as you type. It ignores case
and surrounding spaces and matches any part of the filename, path, repo, type or session
title. It covers both groups: the title of **Other files** counts its matches, and while the
section is closed a line above it says how many match. A search with no result among the files for
the user says "No matching artifacts." Clearing the search restores
all cards in the chosen order. Refresh keeps both the search and the order.

**Sort by** orders each group. It defaults to **Newest**, the order the server returns. **Name**
sorts by filename from A to Z. **Value** shows files the main planner references in the closing recap first.
Calin uses the root lead's last completed text when the task is in review or done.
It matches paths and filenames that identify one file across the full list, including child
sessions. When two sessions have the same relative path, use the absolute path to distinguish them.
Ties keep the newest first. Without a recap, Value keeps the original order. Search and sort
leave the saved selection and Info list alone.

### Routes

`GET /sessions/{id}/artifacts` answers `Vec<Artifact>` (`session_id`, `session_title`,
`session_repo_id` and `repo`, both absent for the work folder, `path` relative to that root,
`kind`, `size`, `modified`, `for_user`).
`GET /sessions/{id}/artifacts/file?repo=&path=` answers the bytes (`repo` absent: the work folder). Both are `SignedIn` reads. The file route:

- sends only a regular file of an artifact kind (so it cannot fetch `.env` or source), at most
  25 MiB, and never a symbolic link, whatever it points at (a link `x.html` to `.env` has the
  name of a page and the content of a secret), through the same path-safety function as the
  other file routes: no `..`, no `.git`, no link that leads outside the root, whatever the path
  the agent wrote;
- refuses a repo attached `read` (409), as the list skips it;
- refuses an HTML page (403) when the browser says it is navigating to it (`Sec-Fetch-Dest:
  document`): opened in a tab, a page would run at Calin's address and could show a fake sign-in
  form. The app's frame says `iframe`, including in the full-size dialog and the separate tab;
- takes the type from the extension, never from the file, with `nosniff`;
- sends a policy that makes the file inert (next section).

### Showing an agent's file

Selecting an artifact in Info opens the same full-size dialog as its card in the Artifacts tool.
The row identifies the file by session, repo and path, even when names match. Opening and closing
the dialog leaves the current view, address and the tool's saved selection unchanged. This also
applies to Info below the Flow graph on a phone. Switching tasks dismisses the Info dialog.

The file is untrusted. A page is shown in an `iframe` with `sandbox="allow-scripts"` and no
`allow-same-origin`: its origin is opaque, so it has no cookie, no storage and no access to the
app or its API. The route's own policy repeats it for anyone who opens the address directly:
`default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:;
font-src data:; media-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'self';
sandbox allow-scripts`. A page runs its own inline script and style and nothing else: it loads
nothing from the network (an archify page that pulls a font or a script from a CDN shows without
it) and connects nowhere. A diagram or image is drawn by an `img`, where no script runs; Markdown
is parsed by the app's Markdown parser, which never makes HTML. The app's own policy gains
`frame-src 'self'`; the route sets `X-Frame-Options: SAMEORIGIN` where every other answer says
`DENY`.

Only HTML cards and their full-size dialogs offer the **Open in new tab** icon. Its tooltip and
accessible name say "Open in new tab". It leaves the task and dialog in place and opens
`/tasks/{task}/artifacts/view?open={key}` with no opener or referrer. The key is the URL-encoded
combination of owning session id, session repo id (empty for the work folder) and path, separated
by `|`. On each load, after the usual sign-in and pairing checks, Calin looks up that exact HTML
page in the task's list. A missing or non-HTML entry shows an unavailable message. A match opens
in the same sandboxed frame under a small Calin header that identifies the file.

## 8. Pulling the home repo (2026-12-08)

The home repo is configuration that several machines share, so it is pulled on its own: a change
made elsewhere (a repo added, a workflow edited) applies here without a restart. Only the home
repo is pulled, never the repos it lists.

- **When.** At server start and then every 5 minutes (one constant), while a home repo is set and
  `Settings::home_pull` is not `false` (absent is on). Never in dry run: there the status is a
  made-up "up to date" with no git call, so the page and `make e2e` work without a remote. One
  pull runs at a time: `POST /home/pull` while one runs waits for it and answers its result.
- **What it runs.** `git pull --rebase --autostash --no-edit` in `calin-git` (`pull_home`), with a
  time limit (a hung remote is killed with what it started), no terminal prompt and no editor.
  Uncommitted changes are set aside and put back by git, local commits are replayed on the
  remote's, untracked files stay. A dirty tree or local commits never make it skip.
- **What it never does.** `reset`, a forced checkout, `clean`, a dropped stash, a force of any
  kind. A rebase or merge the user started, or unresolved conflicts, are left alone: the outcome
  says so.
- **Outcomes.** `up_to_date`; `pulled` (new commits came in); `nothing_to_pull` with a reason (not
  a git repository, no commits, detached `HEAD`, no upstream branch, work in progress);
  `conflict` with git's words, first lines only: a rebase that stopped is aborted with
  `git rebase --abort`, so the checkout is as it was; when git cannot put the uncommitted changes
  back, they stay in the stash and the working files hold conflict markers, and the message says
  so; `failed` with git's words (offline, refused, timed out).
- **What it reloads.** When `HEAD` moved: the workflow files and the repo list (`.calin/repos.yaml`,
  with a rescan), the same as `POST /repos/refresh`. The Claude catalog is read from the files at
  each request and needs nothing.
- **Status.** `GET /home/pull` answers `enabled`, `running`, `last_attempt_at`, `last_pulled_at`
  (the last time a pull finished well, `up_to_date` or `pulled`), `head` (short hash), `outcome`
  and `next_at`. The time and hash of the last good pull are kept in `<data dir>/home-pull.json`
  so they survive a restart; the rest lives in memory. Settings shows them under the home repo,
  with the on/off choice and **Pull now**.
- **Access.** `GET /home/pull` is `SignedIn`. `POST /home/pull` is `Paired`: a pull rewrites the
  user's checkout and runs the repo's git hooks, which is code from the repo, so it needs the
  paired browser like the other routes that write in the home repo. It is not `Confirmed`: it
  discards nothing, and the timer does the same on its own.

## 9. The home terminal (2026-12-08)

A terminal whose working directory is the home repo and that belongs to no task: a place to run
`git`, edit the repo's files or start an agent CLI by hand, from any screen. It is the task
Terminal tool (the section "The panels" of the guide) with another owner.

- **One implementation.** A terminal has an owner: a session, or the home repo. The shell, the
  environment, the frames and the limits are the same for both; only the starting directory and
  the variable `CALIN_SESSION_ID` (set for a session, absent for home) differ.
- **Directory.** The home repo of the settings, read when the terminal opens, so a home repo
  changed in Settings applies to the next terminal and leaves the open ones where they are. The
  path was resolved to the clone's root when the settings were saved; opening checks that it
  is still a folder. No home repo set: `409`, and the app says so with a link to Settings.
  A home repo whose folder is gone: `404`.
- **Socket.** `GET /api/v1/terminals/ws`, the protocol of `calin-proto/src/terminal.rs` without
  the session (`cols`, `rows`). It is `Paired`, like the session terminal and for the same reason:
  it gives a shell on the machine and sits in the repo that holds the workflows and the repo list.
- **Limits.** At most 8 open at once (the session limit, counted for home apart from every
  session); no idle time, as for a session terminal. A terminal ends when the user closes it, when
  its socket drops (sign-out included) or when the server stops. The refusal is a frame.
- **In the app.** The address `/terminal` shows it full size, with the tabs, **New terminal** and
  close of the task tool (one component). Its shells stay alive while the app is open: leaving
  `/terminal` and coming back shows the same shells with their scrollback (kept in the browser;
  a reload ends them, as it does a task's shells). Where it is reached from: a status-bar button,
  the key ALT H, the search action **Home terminal**, and on a phone the same action (the bottom
  bar keeps its five places).

## 8. What a session's changes are measured against (2026-12-08)

`SessionRepo.base_ref` is the commit a session's worktree started from: the merge base of the
session's branch and the start point (section 2, "Where a task starts": the default branch's tip for
a root session, the parent's commit at the dispatch for a child). It stays as recorded. Measured against it alone, a pull request's view
and Calin's view of the same session drift apart: commits that landed on the target after the
session started show as the session's changes, and so does everything a rebase or a merge of the
target brought in.

By default the changes of a `write` repo (`GET /sessions/{id}/changes`, `GET .../diff`, and everything
that counts or lists them) are what GitHub shows for a pull request: the changes since the merge
base of the target branch and the session's branch (three dots), plus the uncommitted work in the
worktree. One function holds the rule (`SessionManager::reference`, `calin-core/src/workspace.rs`):

- **A pull request exists** for the session's branch in the repo, open on that head
  branch in the last list the work watcher read: its base branch.
- **None yet**: the repo's default branch, `calin_git::default_branch` (the
  remote's `HEAD` as last fetched, else the branch checked out in the clone).
- **A child session** without a pull request of its own keeps `base_ref`, the parent's commit it
  started from: its work is merged by its parent, not by a pull request, and the parent's commits
  it builds on must not show as its own. With a pull request of its own it is measured like a root.
- **Fallback, never an error**: `read` and `live` repos, a repo without an `origin` remote, a
  detached `HEAD`, a target branch that exists neither as `origin/<target>` nor locally, or git
  failing: `base_ref` as before.

The target is read from what the clone already has, with no network: `origin/<target>` when it
exists (the freshest copy), else the local branch. Nothing here fetches. The clone's remote-tracking
refs move when something else fetches (a session started from a pull request, the user's own `git
fetch`); a read never does. A branch name from GitHub or from git reaches git only inside a full ref
name, after the same checks a fetch gets, so a name that starts with `-` is not read as an option.
While the worktree is deleted the branch in the clone stands for it, against the same merge base.

`RepoChanges` says what it did: `base_ref` is the commit used, `target` the branch it is the merge
base of, and `pull_request` the pull request's number. Both are absent when `base_ref` is the
session's start. The Changes panel and the Changes tool name it: "Changes against `dev`", or
"Changes against `main` (no pull request yet)".

### Choosing a comparison branch (2026-12-17)

In Changes, each `write` repo has a branch picker on desktop and phone, even when its file
list is empty. **Automatic** uses the rule above. The browser remembers an explicit choice
for this task and repo until the user chooses Automatic. It affects only the comparison.
The recorded base, pull requests and cleanup stay the same.

`GET /sessions/{id}/repos/{session_repo_id}/branches` lists distinct local and already
fetched origin branch names, excluding the symbolic origin HEAD. A name selects the origin
branch first, then the local one, even in a clone with no remote. Calin never fetches or
checks out a branch for this. A comparison uses the merge base and includes uncommitted work.

`GET /sessions/{id}/changes` accepts an optional `targets` query parameter containing a JSON
object mapping session repo IDs to branch names. The file's `GET .../diff` takes the same
branch in `target`. If a selected branch disappears, is invalid or has no merge base,
its repo has no comparison base or files and the diff returns a conflict. The other repos
remain usable. Changes names the unavailable choice and offers Automatic. Refreshes and
late responses must keep the file list, counts and open diff on the same comparison.

When the selected file leaves the list, the desktop opens the first remaining file.
A phone returns to the list. An empty list clears the file selection on both layouts.
A comparison change closes the line editor. Saved comments on removed lines follow the
comparison branch, base commit and quoted line. Older comments without a comparison
belong to Automatic. All saved drafts remain available to send together.

On desktop and phone, Changes sends all drafts in one message to the task's root
planner. Reviews from a child session's URL include that session's ID so the planner
can identify the worktree. Changes has no recipient picker. It ignores saved
recipients and keeps the original attribution on sent comments. If the planner
is missing or cannot take a message, Changes disables sending, explains why and
keeps the drafts.

## 10. When a task is done (2026-12-30)

`done` says that nothing is left to do: the user archived the session, or a task's work was
merged. Calin never merges or closes anything to get there.

- **Archiving.** Archiving a session, from `review`, `failed` or `cancelled`, makes it `done`.
  Unarchiving always returns it to `review`. A session archived before this rule gets its `done`
  when the server starts: one event, dated as the session's last one, so that no list changes its
  order. Imported sessions are left as they are.
- **By itself.** A task (a root session, neither archived nor imported) in `review` becomes `done`
  when all of these hold:
  1. The task and the sessions below it have at least one linked pull request that is merged, and
     none that is open. A link counts whatever made it, except an impact report's. One closed
     without a merge holds nothing back; one GitHub was not asked about yet counts as open.
  2. One of those merged pull requests was not merged yet when the task was last `done`. So a
     follow-up on a done task ends in `review` and stays there unless it merges a new one, and an
     unarchived task is not `done` again at the next read of GitHub.
  3. Every step is `done` and every to-do in the steps is checked. A task without steps passes.
  4. Nobody works or waits: the attention of the task's team is `review`, its lead has no turn,
     input or question pending, and no report is on its way up the team.
- **What is on record.** GitHub's state is only in memory, so each move to or from `done` carries
  `merged`: the linked pull requests that count as merged from then on. When archiving, one whose
  state is not known counts. A pull request that GitHub says was merged before the last such move
  (`merged_at`) counts too, on record or not.
- **When it is decided.** The session's driver decides, and `done` is written only if no session of
  the task has a newer event than those it decided on: a link or a child's turn that comes in
  between has it decide again. It is asked each time the task or a session
  below it changes (a turn, a step, a to-do, a link, background work), each time the pull requests
  of a repo change (a read of GitHub, a merge from Calin's dialog), and when the server starts.
- **Afterwards.** The idle agent's process ends. Archiving also ends those of every session below
  it, at any depth, in the background: they keep their status, and a stop that fails is logged and
  does not fail the archive (2026-12-31). Archiving a task is written only if no session of it has
  a newer event than those it was decided on. A report that still reaches a session below an
  archived one is recorded and wakes nobody, and an agent that got to work there all the same is
  let go once it rests. Background work of a session that is archived goes
  on: the session's attention is `working` until it ends, and the process ends then, unless the task
  was unarchived meanwhile. A done task that is not archived takes a message, a repo and a tick as one in `review` does:
  the message starts its agent again on its conversation. It cannot be stopped, since nothing of it
  runs. No notification is sent for `done` or for unarchiving.
- **How the work ended is kept.** An archived run that failed still counts among an automation's
  failures in a row, and a task's duration in Usage ends with its work, not when it became `done`.
