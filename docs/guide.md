# Calin user guide

This guide is for someone who has the `calin` binary, or can build it, and wants to use it. It
describes what is implemented today. Where something has only been tested against a stand-in, it
says so. For how the code is laid out, read [AGENTS.md](../AGENTS.md); for progress, read
[status.md](status.md).

## 1. What Calin is

Calin is a self-hosted orchestrator for coding agents. One server process runs agent CLIs (today,
Claude Code) with your existing login, each session in git worktrees of its own. Everything an
agent does is recorded as an append-only event log and shown live in a web app that is served by
the same binary and works on a phone. A session can span several repositories, and agents can
start child sessions, message each other and ask you questions; Calin draws that as a graph.
Nothing merges on its own: every session ends in a review step where you decide.

There are two ways to run it:

- **On your machine.** `calin serve` listens on `127.0.0.1:4680`. Nobody signs in; only local
  processes can reach it.
- **On a server.** The same binary behind a reverse proxy with TLS, with sign-in through an
  OpenID Connect provider and an allow-list. See [section 9](#9-running-on-a-server).

There is no desktop app yet.

## 2. Quick start on your machine

### Build

You need a C compiler, [Go](https://go.dev/dl) 1.21 or newer (it downloads the version in
`server/go.mod` by itself) and [Vite+](https://viteplus.dev), which
brings its own Node and Bun. From a checkout of Calin:

```sh
make install    # web dependencies
make build      # the web app, then target/go/calin with the app inside it
```

Use `make build`, not plain `go build`: that one embeds the web app of the last `make build`, however
old, or none at all, which its log then says.

### Look around in dry run

```sh
CALIN_DRY_RUN=1 target/go/calin serve
```

Open <http://127.0.0.1:4680>. In dry run every agent is a built-in simulated agent: no agent CLI,
no login, no network. It streams text, asks for a permission, shows a plan, and appends to a file
called `calin-mock-notes.md` in its working directory, so the Changes panel has something to show.

The app is dark. On a wide screen it has a left panel with GitHub and the current
tasks, the task in the centre, a right panel and a status bar; on a phone it is one column with a
bar at the bottom. Section 12 describes each screen and its address. Sections 3 to 11 describe
what Calin does; some of them still name controls of the previous app.

A few words in the prompt make the simulated agent do more:

| In the prompt | What the simulated agent does |
| --- | --- |
| `demo: orchestrate` | Dispatches two child sessions, tells you so, answers each child's report and then sums up. |
| `demo: orchestrate demo: note` | The same, and the second child also sends its parent a note before reporting. |
| `demo: orchestrate demo: steps` | The same, and the lead also declares the task's three steps and its to-do list. |
| `demo: checklist` | Waits for you to check two manual items in **To do**. Checking the second one resumes the lead. |
| `demo: ask` | Asks you a question with two suggested answers, then repeats your answer. |
| `demo: overload` | Simulates repeated overload on `mock-1` so you can watch the session continue on `mock-2`. |
| `demo: limit` | Starts on the work, then runs out of its plan's 5-hour window: the session goes on with the fallback in Settings, or waits and then continues by itself (unless the task is set to wait for you). Once per agent, so the resumed turn works. |
| `demo: gh <address>` | Runs `gh pr create` or `gh issue create` and prints the GitHub pull request or issue address you give (`https://github.com/<owner>/<repo>/pull/<n>` or `/issues/<n>`): the task is linked to it when its repo is in the catalog. |
| `demo: background` | Starts a command in the background and ends the turn: the task shows working while it runs, and to review about 5 seconds later when it ends. |
| `demo: busy` | Starts a long command (`sleep 600`) and keeps it open until you interrupt the turn: the graph and the Agents tab show what the agent runs and for how long. |
| `demo: ponder` | Writes, with no tool call, until you interrupt the turn: a message you send meanwhile stays queued in Calin, so you can take it back with Arrow up or its pencil button. |

Start a session with `demo: orchestrate` and open the **Graph** panel to see the tree grow.

The simulated agent really writes `calin-mock-notes.md`. Try dry run with no repo attached, or
with a throwaway clone, rather than with a repository you care about.

### A real session

Install [Claude Code](https://docs.anthropic.com/en/docs/claude-code) and sign in to it once in a
terminal. Then start Calin without `CALIN_DRY_RUN`:

```sh
target/go/calin serve
```

When `claude` is on your `PATH` (or `CALIN_CLAUDE_BIN` names it), sessions run on Claude Code.
When `codex` is (or `CALIN_CODEX_BIN` names it), Codex is offered too, and is the default when
Claude Code is missing. Without either, sessions run on the simulated agent. `GET /api/v1/health`
lists the runners the server found, the default first. Codex runs signed in the way its own CLI
is (`codex login`); a ChatGPT plan reports tokens and its 5-hour and weekly windows, but no cost.

In the web app, pick the repos to work in (or none), write a prompt and start. Without a home repo
you can register a clone by hand from the repo list ("Register a repo"). The next section sets up
a home repo, which is the intended way to work.

### Updates

A released Calin looks for a newer release on GitHub when it starts and then every 15 minutes.
**Settings → Behaviour** sets how often (`update_check_minutes`, at most 1440, a day; 0 is never),
and a change applies at once. A Calin you built yourself says its version is `dev`: it never looks
and never updates. Nor does a dry run.

The same page says when the last check ran and why it failed, and **Check now** looks at once.

The update icon is always in the status bar, after **Google Cloud**. A click looks for a new version at
once, and opens the update's dialog when there is one. When Calin already found one, the icon has a
green dot and a click opens the dialog, with the release notes. On a phone the icon is in the top bar
of the main pages, only when there is a new version.
Nothing installs by itself: you press **Update** there to confirm. Calin then

1. downloads the new binary beside the one that runs, compares its size and SHA-256 with the
   release's, and runs it once with `--version`;
2. keeps the running binary as `calin.previous`, in the same folder, and puts the new one in its
   place (a symlink keeps leading to it);
3. stops as on Ctrl+C and starts the new version in the same terminal or service, with the same
   options.

Meanwhile every open tab is locked and says how far the update is. Each reloads by itself once the
new version answers. A tab still locked after 7 minutes offers **Reload**. Text you have not saved in
the file editor is lost in every tab, so save it first.

**Tasks that run are stopped.** They show as failed, as after any restart; send each a message to
continue it. The dialog says how many there are.

A failure before the second step changes nothing. When the new version ends before it answers on its
address, Calin puts the previous one back, starts it, and says so with the reason. Three failures
need you, with `calin.previous` to put back by hand (`mv calin.previous calin`): a new version that
starts and then hangs, one that is killed or crashes too early or too hard to notice, and one that
fails only after it started to answer.

When the user Calin runs as cannot write to the binary's folder, as in a `calin server install`
service, Calin shows the update with the reason and the commands to run instead of the button.

## 3. The home repo

The home repo is one git repository that every session starts from. It holds:

- `.calin/repos.yaml`: the repositories you work in, by name, and named sets of them;
- `.calin/workflows/*.yaml`: the workflows a session can run;
- your agent skills and instructions, which a script links into Claude Code's global
  configuration so they load in every session.

Calin itself keeps only runtime state. What is in the home repo is your configuration, versioned
like any other code.

### Create one from the web app

On a first run the home page says that no home repo is set, with **Set up a home repo**. It leads
to **Settings → Home repo catalog**:

1. **Set up a home repo.** Type the folder's full path, or **Browse…** the server's folders (a
   folder holding `.git` is marked "git repo"; **Show hidden folders** lists dot-folders too). A
   folder that does not exist yet is created. **Show what will be written** lists what Calin will
   do there (create the folder, `git init`, the files below) and what is already there and kept.
   **Set up the home repo here** does it and saves the folder as the home repo. It is the same
   scaffold as `calin home init` below: nothing is overwritten and nothing is committed.
2. **Add repos from a folder.** Pick a folder (**Browse…** then **Scan this folder**, or type it
   and **Scan**). Calin lists the git repos directly in it, with their `origin` URL, all ticked
   except those the list has already. **Add N repos to the home repo** inserts them into
   `.calin/repos.yaml` after the repos it lists (comments and everything else in the file stay as
   they are; a name already taken becomes `name-2`) and adds the folder to the scan roots, so the
   repos show in the Repos pill at once. A file that lists its repos on the `repos:` line itself
   is refused, and nothing is written.
3. **Commit.** Nothing above commits. While `.calin/repos.yaml` has uncommitted changes, Settings
   says so beside **Commit**, which commits that file alone as `chore(home): add repos`.

**A repo's base.** The base is the repo's default branch: new tasks start from it, and pull requests
and comparisons target it. Calin reads it from your clone, which does not notice when the default
branch changes on GitHub. In **Settings → Projects and repos**, the pencil in the **Base** column
opens two ways to correct it, for any repo with a clone. **Refresh from GitHub** takes the default
branch GitHub has now, and replaces a branch you chose by hand. Or pick a branch and **Save base**:
the list holds the branches of `origin` your clone has already fetched. Both change Calin's clone,
never GitHub, and nothing refreshes the base by itself. A clone with no `origin` remote uses the
branch it has checked out.

**A repo's commands.** In **Settings → Projects and repos**, **Edit** beside a repo the home repo
declares opens its **Set-up** (run in each new worktree), **Checks** (one per line) and **Clean**
(run in a worktree when its task is archived, before its build folders are freed). **Save
commands** writes them to `.calin/repos.yaml`, changing only those lines; they apply at once, and
**Commit** commits them. A command is one line. A clean command must delete only what a build or
an install makes again, never a tracked file: `rm -rf node_modules .next` is fine, `rm yarn.lock`
or `flutter clean` is not. Calin never guesses it. An agent that changes how a repo installs,
builds or cleans proposes new commands instead of editing the file: the proposal shows under the
repo with today's value, the proposed one and the agent's reason, and only **Accept** (which
writes it like **Save commands**) or **Reject** from your paired browser decides it. A newer
proposal for the same command replaces the older one.

**Browse…** also sits beside the Home repo, Scan roots and Clone root fields. Only a paired
browser can list or scan folders.

### Keep it up to date

Calin pulls the home repo by itself, at start and then every 5 minutes, so a change made on
another machine (a repo added, a workflow edited) applies here without a restart. Only the home
repo is pulled, not the repos it lists. **Settings → Projects and repos** shows, under the home
repo's folder, when it was last pulled (hover for the exact date) and the short hash it is on, how
the last pull ended when it did not go well, and when the next is due. **Pull now** pulls at once;
the checkbox **Pull the home repo automatically** (kept by **Save**) switches the timer off. In dry
run nothing is pulled and the page shows a made-up "up to date".

The pull is `git pull --rebase --autostash`. A dirty tree or local commits never make it skip:
uncommitted changes are set aside and put back, local commits are replayed on top of the remote's,
untracked files stay. It never resets, cleans or forces anything.

| Shown | Meaning |
| --- | --- |
| Nothing | The pull went well: up to date, or new commits came in. |
| Nothing to pull: … | Not a git repository, a detached `HEAD`, no upstream branch, or a rebase or merge of yours in progress. |
| Conflict: … | A rebase stopped on your local commits: it was aborted and the checkout is as it was. Or your uncommitted changes do not fit what came in: they are kept in the stash (`git stash list`) and the files hold conflict markers until you resolve them. Pulling goes on after that. |
| Failed: … | Git's own words: the remote could not be reached, a login was refused, or the pull timed out. |

Git never asks for a password here: a remote that needs a passphrase or a login must work without
a prompt (an ssh agent, a credential helper).

### Create one from a shell

```sh
calin home init ~/code/home --scan ~/code
```

`calin home init [DIR]` works in `DIR` (default: the current directory). It creates the folder if
needed and runs `git init -b main` if it is not a repository yet; an existing repository's history
is left alone. It never overwrites a file: anything already there is reported as kept, so running
it twice is safe. It never commits. It writes:

| Path | What it is |
| --- | --- |
| `.calin/repos.yaml` | The repo list. With `--scan`, every git clone directly under the scanned folders, with the URL of its `origin` remote and commented-out guesses for `setup` and `checks`. Without `--scan`, a commented example. |
| `.calin/workflows/implement-and-check.yaml` | Implement the task, run the changed repos' checks, give the agent the failing output up to three times, end in review. |
| `.calin/workflows/implement-review.yaml` | The same, with the work committed and then reviewed in a fresh context, up to two rounds of changes. |
| `.calin/workflows/cross-review.yaml` | Claude Code implements, Codex reviews (`approve` or `changes`), the changed repos' checks decide; up to three rounds of fixes. |
| `README.md` | What the repository is for. Only written when there is no README. |
| `scripts/link-claude.sh` | Links `skills/`, `agents/`, `commands/` and `CLAUDE.md` into `${CLAUDE_CONFIG_DIR:-$HOME/.claude}`. |
| `skills/`, `agents/`, `commands/` | Empty folders with a `.gitkeep`, when they do not exist. |

`--scan` can be given several times. It looks one level deep, skips hidden folders and the home
repo itself, and names each repo after its folder; when two folders have the same name, the
second becomes `name-2` and a comment says why. A password or token in an `https` remote is
not copied into the file.

The command ends with the next steps: review `repos.yaml`, commit, then point Calin at the
repository.

### Point Calin at it

The web app's set-up does this itself. After `calin home init`, commit first, then open
**Settings** in the web app:

- **Home repo**: the absolute path of the repository.
- **Scan roots**: the folders that hold your clones, for example `~/code` spelled out in full.
- **Clone root**: where Calin clones a declared repo that has no clone yet. Empty means
  `<data dir>/repos`.
- **Sessions running at once**: how many sessions may prepare or run at the same time (default
  4; others wait as `queued`).

The same from a shell, while the server runs:

```sh
curl -X PUT http://127.0.0.1:4680/api/v1/settings -H 'Content-Type: application/json' \
  -d '{"home_repo":"/home/you/code/home","scan_roots":["/home/you/code"]}'
```

`PUT` replaces every setting, so include all the ones you want. Paths must be absolute; the home
repo must be the root of a git work tree and each scan root an existing folder, or the request is
refused. Saving the settings re-reads `repos.yaml` and rescans. Settings also has a button that
does just that, and it shows what the home repo declares, what was found locally, what is not
cloned, and each workflow with its problems if it has any.

### Export and import the configuration

**Settings, Export and import** (`/settings/export`) moves your configuration to another browser
or machine as one JSON file, `calin-config-<date>.json`: `calin_config` (the format, 1),
`exported_at`, `app_version`, `interface` and `server`. Two check boxes choose the parts:

- **This browser's layout** (`interface`): column widths and column order of every table, the
  sorts and views of the issue and pull request tables, folded sections, panel sizes and hidden panels. The interface layout is never
  stored on the server; the file is its only copy.
- **This server's settings** (`server`): the object `GET /settings` returns.

Never in the file: drafts, where you were in each task, review comments, this
browser's pairing key, sign-in sessions, device tokens, and the OIDC and push environment
variables. Scheduled tasks (`automations.json`) are not exported; workflows are files of the home
repo, which git keeps.

**Import** reads the file and shows what it holds before anything changes: its date and version, the
layout parts, and each server setting that differs from the current one (old → new). The paths
(`home_repo`, `scan_roots`, `clone_root`) are marked as paths on the machine that exported the file
and are unchecked by default, because the file does not say which machine it came from. **Apply**
replaces only the checked parts: the layout takes effect at once, without a reload, and keeps drafts
and open tasks; the settings go through the same `PUT /settings` as the Settings pages, so the
server's own checks decide and its refusal is shown on the page. A browser that is not paired cannot
save settings (it can still import a layout). A file that is not valid JSON, is not a Calin
configuration, or has a newer `calin_config` than this Calin reads is refused and changes nothing;
keys it does not know are ignored.

### The repo list

```yaml
repos:
  api:
    url: git@github.com:you/api.git
    setup: cargo fetch
    checks: ["cargo test", "cargo clippy"]
  web: { url: git@github.com:you/web.git, checks: bun run check }
  notes: {}
sets:
  storefront: [api, web]
```

- The name is how sessions, sets and workflows refer to a repo, and it is the repo's folder inside
  a session. It must be unique and must not be `.`, `..` or contain `/` or `\`. An entry with an
  invalid or repeated name is skipped, and the home repo shows a problem in Settings.
- `url`: the repo's git URL.
- `setup`: a shell command run in each new worktree of the repo before the agent starts, for
  example to install dependencies.
- `checks`: shell commands that validate a change, run by a workflow's `check` step. One string is
  a list of one.
- `sets`: named groups. In the new-session form a set selects all its repos at once, each as a
  worktree. A name that is not a repo is ignored.
- Every field is optional. Unknown keys are ignored, so a file written for a newer Calin still
  reads. A file that does not parse never breaks anything: the repo list then holds only the
  repos you registered by hand, and Settings shows why.

### How repos are matched to clones

Each machine finds its own clones, so the same file works on a laptop and on a server:

- A repo with a `url` is matched to a clone under the scan roots (searched up to three levels
  deep, skipping hidden folders, `node_modules` and `target`) whose `origin` remote is the same
  repository. Spellings are compared loosely: `git@github.com:you/api.git`,
  `ssh://git@github.com/you/api` and `https://github.com/you/api` all match each other; the host
  ignores case, the path does not.
- A repo without a `url` is matched by name: a folder of that name directly under a scan root.
- A declared repo with no clone is listed as not cloned. If it has a `url`, **Clone** (in the repo
  list) clones it into the clone root; until then it cannot be attached.
- The home repo itself is always listed, first, marked "home".

## 4. Sessions

A session is one piece of work: a prompt, an agent, and a set of repositories. There is no
project to switch: every session starts from the home repo and spans whatever repos it attaches.
In the sessions list each row names the repos its session touched, the primary one first; an eye
marks a repo attached read only and a pencil one edited in place, and "+N" stands for the repos
that do not fit (pointing at it names them).

### Why a session waits

Every session says what it needs from you in one word (`attention` on each session the API
returns): **question** (an agent asked you something, or a workflow gate waits), **permission**
(an agent waits for your permission to use a tool), **limit** (the runner's plan ran out),
**silent** (an agent runs, has no tool call open and has produced nothing for 15 minutes),
**error** (the session failed), **review** (the agents are done), **working**, **done**, or
**stopped**. A session that started child sessions speaks for its whole team: when one of its
children waits on you, or still works, its row says so even while its own lead rests. A child that
failed or finished reports to the agent that started it, not to you.
**Silent** only tells you: Calin neither interrupts nor restarts the agent. The task moves to
**Needs you** and, in public mode, a notification is sent under the choice "A task needs you". It
goes as soon as the agent says something. Look at its conversation and interrupt the turn if it is
stuck; what waits for the agent then runs. An agent that waits for you, for a limit, for a command
or for the sessions it dispatched is never silent.
A session whose turn is over keeps saying **working**, not **review**, while its agent has work
running in the background: a subagent, or a shell command started with `run_in_background`. It
says **review** once the last one ends. A command that never ends keeps the task in progress until
you stop the task. A command still running when the agent's process ends is over. (The
session's status stays `review` throughout.)

### Model and effort

Open the agent's conversation and select **model** beside **effort** in the message box.
Choose a model offered by that agent's runner or restore the runner's default. The picker
shows your choice for the next turn. The conversation header shows the model the agent
last used. If the agent is working, it finishes the current turn and handles any messages
it already received. Your next message continues the same conversation with the new model.
The agent keeps its effort, and other sessions keep their own settings. A later workflow
step can still select its own runner or model.

The API accepts a model ID in `PUT /sessions/{id}/model`. Send `{"model": null}` to restore
the runner's default.

Each lead agent runs at an effort: **low**, **medium**, **high** or **xhigh** (Claude Code's
`--effort`, Codex's reasoning effort). A new session takes the effort its request names, else
Settings' default for its runner (`default_efforts`), else the runner's own. A child session
takes the effort `dispatch` names, else its parent's when it runs on the same runner.

You can change a running agent's effort (`PUT /sessions/{id}/effort`); it applies from the
agent's next message. Claude Code takes its effort once per process, so Calin stops the agent
between turns and starts it again on the same conversation (`--resume`) with the new effort.
Codex is started again the same way and is also given the effort on every turn.

### Advisor

Claude Code can give an agent an **advisor**: a stronger model the agent consults at key moments,
for example before it commits to an approach. It costs more, because every consultation reads the
whole conversation again, with no cache. Calin therefore keeps it off, and each task has an option
to turn it on for its **main agent**, the lead of the task. Child sessions never have it, whatever
the task says.

- **Where.** The check box **Advisor for the main agent**, unchecked by default, on the new-task
  page (field **Options**) and later in the task's Info tab (section **Options**, folded until you
  open it). The task's child sessions show no such option.
- **What on means.** Calin does not turn the advisor off for the main agent. Whether it has one is
  then up to your own Claude Code settings (`advisorModel`, `/advisor`): Calin cannot give an
  advisor that you have not set up. Off means Calin starts Claude Code with
  `CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1`.
- **When a change applies.** The variable is read when the agent's process starts, so a change
  applies from the main agent's next start (after a stop, a resume or a restart). Calin does not
  restart a running agent for it.
- **Limits.** Claude Code's own subagents run inside the main agent's process and inherit its
  advisor (its documentation: "Subagents inherit the configured advisor"), and nothing lets Calin
  keep it from them. Only Claude Code has an advisor: other runners ignore the option. When
  `CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1` is set in the environment of the Calin server itself, every
  agent inherits it, so the option cannot turn the advisor on: the page then shows it as
  unavailable and says why.

The API: `advisor` on `POST /sessions`, `PUT /sessions/{id}/advisor` (a paired browser, like the
other routes that change what an agent does), `Session::advisor` (absent means off), and the
`advisor_changed` event.

### The repo set and the three modes

When you start a session you choose its repos. The first one is the **primary** repo: it is the
agent's working directory. The others are granted to the agent as additional directories. With no
repo, the agent works in an empty folder inside the session's own directory.

Each repo is attached in one of three modes:

| Mode | In the web app | What the agent works in |
| --- | --- | --- |
| `write` | Worktree | A new git worktree on the session's own branch, inside the repo's `.worktrees/` folder, started from the repo's default branch. The default for every repo except the home repo. |
| `read` | Read only | The clone itself; edits are refused. |
| `live` | Edit in place | The clone itself, edited on whatever branch it is on. The default for the home repo. |

A new worktree starts at `origin`'s default branch as your clone last fetched it, whatever branch
the clone has checked out. When your local copy of that branch has all of those commits and more,
it starts from the local one, so work you did not push is included. When your clone does not record
a default branch for `origin`, the worktree starts at the commit the clone has checked out. Nothing
is fetched when a task starts. A child session starts from its parent's commit instead, and a session on a pull request
from that pull request's branch.

The new-session form is the home page: the prompt, then a row of pills, each of which opens its
choice: **Repos** (the repo picker), **Issues**, **Workflow**, **Runner**, **Model** and
**Permissions**. A pill shows what is chosen; Escape or a tap outside closes it. **Start**, or
Ctrl+Enter (Cmd+Enter on a Mac), starts the session.

Each session's row and header name its runner and model (`claude · opus`); a subagent's group
in the transcript names its model. In **Settings**, "Defaults for new sessions" sets the runner
and, per runner, the model a session gets when it names none: the composer starts there, and so
do automations and anything else that starts a session. "Default permissions" there is the
permission mode a new session starts with, Autonomous unless you change it; the Permissions pill
starts on it every time (a pick applies to that session only). A pull request, impact or
CI session and a session started through the API without a mode get it too; an automation keeps
the mode saved with it, and a child session the mode of its parent.

**Runner** offers the runners whose CLI is installed and not signed out. **Model** offers
"Default" for the runner's own choice, then the newest model of each family, strongest family
first. Calin holds no list of models: the family and the version come from the name the runner
gives ("Opus 5.6" is version 5.6 of Opus), and the strongest family is the one whose newest version
has the highest output price in the public catalog (see [Usage and plan limits](#usage-and-plan-limits)).
So a new version takes its family's place at once, and a new family takes its own place once the
catalog has its price; until then it follows the priced families, in the runner's order, as every
family does when there is no price at all. Models with no version in their name come last. An
"N more" button shows the rest: the older versions, and the exact ID of a version already in view
(`claude-opus-5-6` beside Opus 5.6). A chosen model always stays in view. The choices in Settings, in a scheduled task and when resuming
on another runner work the same way; the chat model menu and the fallback agents to add list
everything in that order. Calin asks each CLI at most once a minute and keeps the last list if the
request fails.

With a home repo set, the new-session form starts with the home repo selected, first, in `live`
mode, so a session starts where you would start Claude by hand. Pick a different mode or primary
repo when you want one.

The session's branch name is `calin/<slug of the title>-<6 characters of the session id>`, the
same in every repo, so related branches are easy to find.

### Permission modes

| Mode | What waits for you |
| --- | --- |
| Ask | Every tool call. |
| Accept edits | Commands; file edits inside the session's repos are allowed. |
| Autonomous | Nothing. On Claude, every request is still recorded. On Codex, see below. |

**Autonomous on Codex is full access to the machine as you.** Codex runs with no sandbox, network
included, and never asks: it can read, change or delete anything your user can, outside the
session's repos too. Ask and Accept edits keep Codex in its sandbox (read only, or writes inside
the session's repos) and send every request to Calin.

A request that waits shows as a card on its tool call; the session is `waiting` until you allow
or deny it. **Allow for this session** (`allow_session`) allows it and every later request of the
same tool, by its name (for example every `Bash` command), in that session, requests of that tool
waiting now included. Calin answers those itself, as the policy (`by: policy`), so each call is
still recorded; the agent CLI is told `allow` for one call at a time and never gets a
session-wide rule. Both CLIs have such rules of their own (Claude Code's `updatedPermissions`
with `destination: "session"`, Codex's `acceptForSession`), but their scopes are theirs and the
calls they cover would no longer reach Calin. A request the policy refuses, such as an edit in a
repo attached read only, stays refused. A session-wide allow never covers a file outside the
session's repos, a path under `.git`, or a request to widen the agent's own rights (Codex's
`permissions` request): those are asked again each time.

### Attaching a repo later

While a session is running, waiting or in review you can attach another repo from the session
page. The agent can do the same through Calin's `attach_repo` tool (`write` or `read`); it is told
how in its system prompt, and it gets the path to work in. Either way the attachment appears in
the transcript and the graph. A repo attached read only can be attached again in write mode: its
worktree then takes the place of the read-only checkout in the session. The primary repo keeps its
mode.

### Formatting a message

Your messages are drawn as Markdown in the conversation, as the agents' are. Text between triple
backticks shows as code: in the sentence when it fits on one line, as a block with a **Copy code**
button when it has several. The agent receives your message exactly as you typed it, and **Copy
message** copies it that way.

### The height of the message box

On the desk, the message box of a task has a handle on its top edge: drag it up and the text field
gets taller, down and it shrinks back (at least two rows, at most 60% of the window). Focus the handle
for the arrow keys (Shift for bigger steps, Home and End for the limits); a double click brings the
default back. A text longer than the field scrolls inside it. The height is kept in this browser, one
for every task, and is part of the exported configuration. A phone has no handle. The new task page's
field keeps its own height.

### Attaching files and images

The composer and the message box take files: the paperclip button, first in the box's tool row, opens the file picker (on a
phone, the photo library, the camera or your files), and you can also paste a screenshot or drop
files on the box. Each file uploads at once and shows as a chip with its size; remove one with its
✕ before sending; a file the server refuses stays as a red chip that says why. A message may be
files alone, and sending waits until every file is up. The files belong to the box: they go with the
next message (also one that is queued, see below) and go to the agent you are writing to, so a
conversation switch or leaving the page drops them, where the typed text stays as a draft. A send
that fails keeps them. The new task page works the same way, except that it keeps its files when you
leave: they come back with the text and the options (see "New task"). A file you left unsent for a
day comes back as a red chip that asks you to attach it again.

Accepted: PNG, JPEG, GIF and WebP images, PDF files, and any text file (code, logs, Markdown,
CSV, SVG and HTML count as text). At most 20 MB per file, 10 files and 50 MB per message, and
40 files or 200 MB waiting to be sent at once (send or remove some to upload more; files left
unsent for a day are removed). What a file is comes from its content, not its name.

The agent gets the files' paths with your message and opens them with its file-reading tool
(Claude Code sees images and PDFs that way). It may read them in every permission mode and never
change them. The files live in Calin's data directory, never inside a worktree, so a commit cannot pick them up by accident. In the transcript an image shows as a
thumbnail and anything else as a chip you can download; the trash button, pressed twice, deletes a file from the
server (the message stays and says the file was deleted).

### Archiving a session

When a session is over (in review, done, failed or cancelled), **Archive** in its header
takes it out of the session list. Its transcript, worktrees, branches and links stay, and its
address and every link to it still open it. Its state becomes **Done**; unarchiving returns it to
review. In the background, archiving frees the disk the task's
worktrees use for build outputs and installed dependencies (`target/`, `node_modules/`, `.venv/`
and the like, only when git ignores them; never a file, nor a session with a terminal open), and
the transcript says what was freed. A git repository created inside such a folder goes with it, so
keep work you want outside build folders. A repo with a **Clean** command gets it run first in each
worktree; the transcript says how it ended and names any tracked file it changed (nothing is put
back). Unarchiving runs each freed repo's setup command again, so
its dependencies come back. When every repo of the task
(its child tasks included) is merged or empty, archiving first asks **Archive, and clean up N
worktrees and M branches?**, listing each worktree and branch and where it goes ("on this machine",
"and on origin"). **Archive and clean up** archives first, then cleans the selected items.
**Archive only** keeps the worktrees and branches. **Cancel** does nothing. If any repo has
unmerged work, Calin archives the task without asking, unless the task has containers: the dialog
then offers those alone. See "Cleaning up merged work" below.
An archived session opens
without being unarchived: the titles under **Archived** in the left panel and on `/archived` link to
it. The server takes no message for it, so sending one from its page unarchives the task first; when
the unarchive is refused, nothing is sent and the draft stays. The session list has two tabs at its top:
**Sessions**, and **Archived** with the number of archived sessions. Each archived row has its own
**Unarchive** button. The tab you chose is remembered in this browser, and **Order** applies to
both.

### When a task is done

A task in review moves to **Done** by itself once its work is merged: at least one of its linked pull
requests (or of the tasks it started) is merged, none is still open, every step is done and every
to-do is checked, and none of its agents works or waits for you. A pull request closed without a
merge does not hold it back. Calin sees a merge when it reads GitHub, or at once when you merge from
Calin. It sends no notification for it.

A done task still takes messages: its agent starts again where it left off. The task then stays in
review until it merges another pull request, or until you archive it. **Stop** is not offered on a
done task, as nothing of it runs.

### Renaming a session

`PUT /sessions/{id}/title` renames a session (one line, at most 200 characters): a
`session_renamed` event, shown in the list at once. The agents' branch names stay as they were.

A session that was given no title is named after its issue when it starts from one, else after
the first line of its prompt. The lead of a root session then replaces that first line, once,
with a summary of the request of at most 60 characters (`name_task`). A title you gave or
changed, and an issue's title, are never replaced.

### Pinning a session

**Pin** keeps a session at the top of the task list, whatever its state; **Unpin** puts it back
in its group (`POST /sessions/{id}/pin` and `/unpin`). A pin is stored with the session (a
`session_pinned` event), so every browser sees it. Pinning works in any state, archived included.

### Resuming on another runner

A session that waits for a plan limit to reset, failed or was stopped can go on with a runner and
model you choose: `POST /sessions/{id}/resume` with `{ "runner": "codex", "model": "gpt-6" }`.
Another runner starts a new lead in the same worktrees, handed a summary of the session so far;
the same runner keeps its conversation. Without a runner, resume only runs a turn held for a limit.

### Cleaning up worktrees

Settings store how long worktrees and archived sessions should be kept (`worktree_retention`:
`keep_finished`, `idle_days`, `archived_days`; 0 means no limit). **Nothing acts on them yet**:
no job reclaims worktrees or deletes sessions, and they never delete a branch.

**Settings > Worktrees** lists the worktrees on disk across all repos. **In use** means
the session is queued, preparing, running or waiting. **Idle** means the agent has finished
its turn, including sessions in review. An idle worktree can still contain
uncommitted files or unpushed commits. Archive the task before cleaning up its worktrees.

- **Uncommitted files** include staged changes, unstaged changes and untracked files.
- **Unpushed commits** count commits on the session branch since its starting point that
  Git cannot reach from any remote branch as of the last fetch. A squash or rebase can give
  the merged changes new commit IDs. The cleanup preview checks the merge separately.
  When Calin keeps a branch, its unpushed commits stay on that branch. Only commits that
  would disappear with the worktree require the commit checkbox.

The transcript stays readable. If the branch stays, you can still review its commits and use
**Recreate worktree**. Sending a message also recreates the worktree when the branch exists.
A recreated worktree runs the repo's setup command again, as when it was first
made: the session waits for it, and a notice above the transcript says which repo is being set
up, for how long, and the last lines the command printed. When the setup fails, the notice
stays with the log and a **Retry** button. Files and Terminal need the worktree back first.

### Cleaning up merged work

**Clean up** (Settings → Worktrees, above the list) removes the worktrees of archived tasks, and
deletes the branches Calin made for them once they are merged. Archiving a merged task offers
the same for that task alone (see "Archiving a session"). The dialog lists every worktree and
branch it would touch and why ("pull request #7 is merged", "merged into main", "merged by its
parent task", "empty: nothing was committed on it"), and, folded, what it leaves alone and why
(an active task uses it, not merged, a pull request still open). Nothing is deleted before you
click.

- **What is deleted.** A worktree's folder. A branch only when it is one Calin made for that task
  (`calin/<title>-<six characters of the task id>`), never the default branch, never one checked
  out anywhere or used by a task that is not archived, never the base of an open pull request,
  and only when merged: its pull request is merged on GitHub (the only sign after a squash or a
  rebase merge) with every commit of the branch in what it merged, into the default branch; or
  its last commit is in the branch it targets; or, for a child task, its work is in its parent's
  merged branch. A commit made after the merge keeps the branch ("1 commit after pull request #7
  was merged"), and so does any open pull request on it. A branch with no commit at all is
  deleted too, said "empty". The branch goes on this machine, and on `origin` when `origin` has
  it at the commit Calin last saw and holds nothing more, and once Calin has read the repo's pull
  requests since it started. If someone pushed to it since, or `origin` refuses (a protected
  branch, no permission, offline), the branch stays there and the dialog says why; the one on
  this machine is still deleted.
- **A branch your agent made itself** in the worktree (a `tp-…` branch, say) is never deleted:
  the dialog names it with what is known of it ("merged into main; on origin"), and archiving
  offers the clean-up only when it is merged too.
- **Confirm once for the whole batch.** The preview leaves out items with uncommitted files
  or commits at risk by default. You can include uncommitted files without agreeing to discard
  commits. If an item has both, it stays out until you allow both. Review the counts and the
  local and remote branches listed before you confirm. Removing a worktree also removes its
  ignored files, such as `.env` and build output. The preview shows how many.
- **Containers.** Agents label the containers they start (`calin.session=<session id>`), and the
  dialog lists those of the task, or of every archived task from Settings. Each has its own box,
  unticked. Removing one stops it and loses the data inside it. Its volumes stay, except that the
  engine may delete the anonymous ones of a container started with `--rm`. A container without the label is not listed.
- **Changes during cleanup.** Calin checks the selected items again. It skips an item if
  the branch it plans to delete has moved or either count of unsaved work has increased.
  The remaining items can still go ahead.
- **Afterwards** the transcript stays readable and Changes shows when the branch was deleted.
  Send a message to continue the task. Calin unarchives it and reuses the old branch if it
  still exists. If cleanup deleted the task branch, Calin starts it again from the last known
  default branch and asks the agent to use the handoff or review the task history and code.
- The retention settings, automations and agents never delete a branch.

Routes: `GET /api/v1/worktrees/cleanup?task=<id>` reads the plan (one task's tree, or without
`task` everything no active task uses) and changes nothing; `POST /api/v1/worktrees/cleanup`
carries it out and needs the web app's confirmation, like a merge.

### Keyboard shortcuts

Ctrl+K (⌘K on a Mac) opens the command palette: type part of a command or of a session's title and
press Enter. Other keys: Alt+N a new session, Ctrl+B fold the sidebar, Alt+↓ and Alt+↑ the next and
previous session (with Shift: the next one that needs you), Alt+1 to Alt+5 the session's panels,
Alt+M the message box, Ctrl+Enter send, Alt+Shift+S stop, Alt+A and Alt+D allow or deny the
pending request, and in the workflow editor Ctrl+Z and Ctrl+Shift+Z undo and redo. On a Mac, Alt
is the ⌥ Option key and Ctrl is ⌘, and Calin shows them that way. Every control
with a key shows it in its tooltip. Settings → Keyboard lists them
all; press a key to change it, in this browser. Keys never fire while you type unless they
have Ctrl, Alt or ⌘, and the terminal keeps the keys its shell reads.

### Interrupt, stop, continue

- **Interrupt** ends the current turn. A message that waited (yours, or a child's report) starts the
  next turn at once; with nothing waiting, the session goes to review. An agent that has not ended
  its turn 15 seconds after the interrupt is stopped and started again on its conversation, and
  the tool calls it left running show as failed.
- **Stop** ends the agent and marks the session cancelled. It also stops its child sessions.
- **Continue**: a message sent to a failed or cancelled session restarts the agent, which resumes
  its conversation.

#### Talking to an agent while it works

A message sent while the agent is working goes into its turn, the way you talk to Claude Code: the
agent reads it when its current step ends (the tool call that runs), in the same turn, and nothing
is interrupted. Calin keeps it until the agent runs a tool call and hands it over then, which is as
early as the agent can read it. Reports and notes from other sessions reach the lead the same way.
Until the agent has your message, its card says **Queued** and when it will be delivered:

| Note | Why the message waits |
| --- | --- |
| delivered when the agent finishes its current step | The agent is writing: Calin hands the message over at its next tool call, and it reads it when that call ends. Once handed over (the agent is running a tool call), it can no longer be taken back |
| delivered when the agent's turn ends | The runner cannot take a message mid-turn (Codex), or the turn was interrupted or ran out of the plan's allowance |
| delivered when the repos are ready | The session's worktrees are being made |
| delivered when a slot frees up | The session is queued: as many tasks as the settings allow are running |
| delivered when the workflow gives the agent its turn | A workflow node that is not the lead's is running |

The note goes away once the agent has the message. A message the agent's turn ended before it could
read starts the agent's next turn at once; several start it one after the other, oldest first.

#### Completing a skill

In **New task** or chat, type `$` anywhere to list skills, or `/` to include commands.
Keep typing to narrow the list. Tap a suggestion or use the arrow keys and press **Enter**
or **Tab** to insert it. **Escape** hides the list and keeps what you typed. Type another
`$` or `/` to open it again.

#### Taking a queued message back

While Calin still holds a message of yours, you can take it back and change it, as in Claude Code.
In the empty message box, **Arrow up** takes back every message of yours that is still queued and
puts them in the box, oldest first, separated by a blank line, with their files; the caret goes to
the end. Edit and send again: the agent only ever gets what you send then. On a phone, or for one
message, the pencil button on the queued message (**Edit this queued message**) takes back that
message alone and adds it to what the box holds. A message the agent was handed meanwhile stays
where it is: the box says so in a muted line and stays as it was. A message you took back leaves
the conversation. Arrow up does nothing while the box has text or the list of skills and commands
is open.

### The repo strip

Under the session's title, the repo strip lists the session's repos, primary first: each with its
branch, the lines it changed and its pull request. Choose a repo to scope the Changes, Files and
Terminal panels to it; **All repos** shows everything again. The choice is part of the address
(`/s/<id>/changes?repo=api`), so it survives a reload and moving between panels. **Attach repo** is
at the end of the strip. On a phone the strip is one control naming the scope; tap it for the list.

The lines come from the same list the Changes panel reads. It is read again when a turn ends, when
a repo is attached, and while the Changes panel is on screen; between those, the strip can lag
behind the files the agent is writing.

**What the changes are against.** With **Automatic**, the Changes panel shows what a pull request of the session's
branch would show: the changes since the point where the branch left its target, plus uncommitted
work, so commits that landed on the target meanwhile do not count, and a branch that was rebased
or merged with the target shows only its own work. The panel names the target: "Changes against
`dev`" when the repo has a pull request into `dev`, "Changes against `main` (no pull request yet)"
for the branch a pull request would go to. Calin uses the copy of the target it already has
(`origin/<branch>`), and never fetches to draw this. A child session without a pull request of its
own is measured against the commit it started from. Repos attached read-only or live, a repo without
an `origin` remote and a detached head keep the start commit, and say nothing.

To compare with a different branch, open **Changes** and use **Compare with** under the
repo name. Each write repo has its own choice, even when it has no changes. The list includes
local branches and branches already fetched from `origin`. If both have the same name,
Calin uses the copy from `origin`. The choice changes the file list, counts and diff in this
browser for this task. It leaves the checkout and pull request alone. Choose **Automatic**
to clear the choice, including when a branch disappears.

### The panels

Beside the transcript a session has these panels:

- **Changes**: what changed in each repo against the merge-base with the repo's base branch,
  grouped by repo, with a diff per file.
- **Files**: a file tree with one root per attached repo, and an editor. Saving writes into the
  worktree and is recorded in the log as your change. A `read` repo cannot be written.
- **Terminal**: shells in the session's repos, several at a time (up to eight per session). The
  variable `CALIN_SESSION_ID` tells a program which session it runs in. The shell is your
  `$SHELL`, run interactively, so its start-up files run first: "Starting a shell…" stays until
  it prints its prompt, and says so when they take longer than a second and a half.
- **Home terminal** (`/terminal`, not a panel of a task): a shell in the home repo that belongs to
  no task, from any screen: the terminal button of the status bar, ALT H, the **Home terminal**
  action of the search, and on a phone the link under the inbox's counts. It has the tabs, **New
  terminal** (up to eight) and close of the Terminal panel. Its shells stay alive while the app
  is open: leave the page and come back, and the shell and its scrollback are as you left them
  (a reload ends them). A home repo changed in Settings applies to the next terminal. With no home
  repo, the page says so and links to Settings. `CALIN_SESSION_ID` is not set there. It needs a
  paired browser, like the Terminal panel.
- **Graph**: the session graph, the timeline, and the workflow run; see sections 6 and 7.

## 5. Reviewing and delivering

When a session reaches review, you read its changes. Calin itself commits only at a workflow's
`commit` node (section 7), and never pushes or opens a pull request: ask the agent to do it, with
`git` and your `gh` login. Calin links the pull request to the task that opened it, and follows
its state, checks and review ("Links to issues and pull requests", in section 8).

In the task list, select the pull request count to open the task card. On a phone the card
opens below the row. The card groups the pull requests linked to the task by repo.
Select **Open the pull request** on a computer or **Open** on a phone to see the pull
request on the GitHub page.

What Calin never does: merge on its own, force-push, or delete a branch you did not confirm. The
only branch it ever deletes is one it made for a task, once merged, from the clean-up dialog
("Cleaning up merged work"). Changes the agent makes to the home repo in `live` mode stay in that
checkout for you to commit.

In dry run GitHub is never called: its pages show made-up pull requests, whose URLs are under
`https://example.invalid/`. If `gh` is missing or not signed in, the health endpoint says why.

## 6. Orchestration

Agents talk to Calin through a tool endpoint it serves on loopback, scoped to their session tree:

- **Child sessions** (`dispatch`): an agent starts a child session with a title, a brief and a
  subset of its `write` repos (all of them by default). The child gets its own worktrees, on new
  branches starting at the parent's current commits, and runs with the parent's permission
  mode and, unless the agent names others, the parent's runner and model: `dispatch` takes an
  optional `runner`, `model` and `effort`, so a Claude lead can have Codex review its work, or
  the reverse. At most four children of one session run at a time and the tree goes at most three
  levels below the task (**Settings → Agents → Team** changes both); a session at the last level
  cannot dispatch. A child can dispatch only when its role may (**May dispatch** on the role; by
  default only the lead role, the planner), so a planner can dispatch planners and make a tree. Stopping a session stops everything below it.
- **Reports** (`report`): when a child reaches review or fails, its report (or its last text) and
  its branch names go back to the agent that dispatched it, one level up.
- **Cancellation** (`cancel_child`) lets the lead stop a session it dispatched directly.
  Stopping an active child sends a report to its parent and stops any active descendants.
  A message asking an agent to stop can stay queued until its turn ends. Cancellation
  reaches the session manager directly.
- **Notes and questions** (`send_message`): a note to the parent, to any other session of the
  same team (a child, a sibling, the root, by id), or to you. A note to an agent becomes its next
  input; a note to you only appears in the transcript. With `question`, a message to another
  agent is a question (`question` messages), which that agent answers with a note; questions to
  you go through `ask_user`.
- **Questions** (`ask_user`): the session becomes `waiting` and shows the question, with
  suggested answers if the agent gave some. Your answer is the agent's next input. The question
  is drawn as Markdown (it can be a whole plan). While it waits, the question (and a permission
  request) stays just above the message box, where later messages cannot push it out of sight; a
  long one scrolls in at most half of the screen, and the conversation keeps a line where it was
  asked. When several wait, they are asked one at a time, oldest first, with their place ("2 of
  3"). **Another answer** takes several lines: Enter
  is a new line, CTRL or CMD with Enter sends. Once answered, the question stays as it was
  asked, with your answer under it, also drawn as Markdown.

**Steps** (`set_steps`): the lead of a root session declares the task's steps, each with a title,
a state (pending, running, done, failed, needs user) and an optional detail, and sends the whole
list again whenever one moves. The root session's detail (`GET /sessions/{id}`, `steps`) serves
them in order with when each one started and finished and the time spent in each finished one. A
step is known by its title: renaming it starts its timing again. A child session cannot declare
steps. Calin refuses to mark every step done while a child or deeper descendant is still
active. The lead can finish the remaining work or cancel an unneeded child before trying
again. In dry run, `demo: steps` makes the mock declare three steps and work through two.

**To do** shows each step's checklist in the Info tab. On a phone, open Flow and scroll
below the graph. The lead checks off its own work. You can tick manual items there,
and your checks survive a reload or an update from the lead. If the lead sends only
a native plan, its checklist is read-only.

An item blocking a step uses the same color as **needs you** on that step. When you
tick its last blocker, Calin puts the step back in progress and tells the lead to
continue. The lead still has to finish the step. Questions and permission requests
need separate answers.

**The team** (`GET /sessions/{id}/team`, from any session of the tree): one row per session of
the tree, the root first, with its lead agent's id, the session's title as the agent's name, its
role, runner, model and effort, its own state (the one-word attention above, not the team's), how
many messages its lead sent or received, and what its agents spent (cost and tokens).

**Roles.** Settings hold a list of roles, each with a name, instructions that are added to the
agent's system prompt, **When to dispatch it** (`description`), a **Model and effort hint**
(`hint`), **May dispatch** (`can_dispatch`), and an optional runner, model and effort. A new
install has six: **planner**, **explorer**, **coder**, **debugger**, **tester** and **reviewer**
(`GET /settings` shows them; save the list to change it, an empty list means no roles). None sets
a runner, model or effort: the lead chooses those for each child, the hint helping it, so the
roles work on any runner. The planner puts its plan to you with a question before it changes more
than a few lines or dispatches anything. The lead of a new session takes the lead role
(**Settings → Agents → Team**, `lead_role`, the planner by default) unless the request names
another role (`role` in `POST /sessions`). `dispatch` takes a `role` too. A role's runner, model
and effort are defaults: what the request or the `dispatch` call names wins, and a role's model
and effort apply only on the role's own runner. Each session and its lead agent carry the role
name (`Session.role`, `Agent.team_role`); `Agent.role` stays `lead` for a session's lead. In a
role's editor, **What this role is told** shows its whole saved system prompt as the lead or as
a child (`GET /roles/{name}/prompt?as=lead|child`), and **Reset to its default** puts back a
default role's text. **Add the missing default roles** adds the defaults your saved list lacks
(`GET /roles/defaults`), and keeps the roles you edited.

**Your team.** An agent that may dispatch is told, in Calin's own part of its system prompt, what
it chooses from: each role with its description and hint, each runner with its models and current
limit windows (a runner that is not signed in is marked so), and how many children run at once.
The `team_options` tool gives the same list with fresh limits, then what each session of the team
spent and where it stands. The same part asks every agent to keep messages lean: a brief points to
files and lines instead of pasting them, a note goes out only when it changes what its receiver
does, and a child's report gives the outcome, the files changed, the checks with counts and what is
left open, without narration or pasted code (`docs/specs/2026-12-15-lead-orchestration.md`).

**Staying available.** Whatever its role, the lead of a task (not a child session) is also told,
in Calin's own part of the system prompt, that it is your contact: it must not wait on a long
command itself (it dispatches that work to a child session or runs it in the background), it
ends its turn instead of waiting, and it answers a message you send while it works before it
goes on. This text is not in the role's instructions, so it holds when you rewrite a role.

**Compaction suggestions.** Under **Settings → Agents → Team**, set **Suggest compaction above**
to a whole percentage from 1 to 100. The default is 25%. A session using 50,000 tokens in a
200,000-token window reaches that threshold exactly. At 50,001 tokens it qualifies for a
suggestion. Calin skips estimates and unknown window sizes.

The root planner receives the suggestion during its next interaction. It can ignore, defer,
decline or request compaction for its own session or a descendant. Calin checks the current
threshold again before sending an approved request at a safe turn boundary. The suggestion
itself never runs compaction or starts an extra turn. Providers can still compact independently.
**Settings → Usage** lists requests, confirmed outcomes and provider-initiated compactions.

**Tool output.** Agents are asked to filter long results and read only the ranges they need.
For Claude Code, Calin defaults to 16,000 characters for Bash and 10,000 tokens for MCP.
Claude Code saves larger results to a file. Existing user limits take precedence.
Set `CALIN_BASH_OUTPUT_CHARS` or `CALIN_MCP_OUTPUT_TOKENS` to change a default, or use
`0` to leave that limit to Claude Code. Codex keeps its own output limit.

Under **Settings → Usage**, expand **Saved outputs** to compare original and delivered
text for results with both sizes in bytes. Retrievals count successful Claude Code
`Read` calls on the last 64 files tracked in the same process. Shell reads and reads after
a restart are outside this count. These figures cannot tell you how many tokens you saved.

**Agents and skills.** **Settings → Agents** lists every Claude Code agent, skill and slash command
with its description and where it comes from (`GET /catalog`): your Claude Code folder (`~/.claude`,
or `CLAUDE_CONFIG_DIR`), the home repo's `.claude` folder and installed plugins (their names read
`plugin:name`). Only the `name` and `description` of each file's front matter are read. A file that
is too large or malformed, and a link that leads out of those folders and the home repo, is left
out. A project entry hides a user entry of the same name. Built-in agents such as `general-purpose`
are not files and are not listed.

**Reading an agent's file.** Each row has **Open** (the name is the same link). It opens the whole
file at full size (the screen on a phone): the front matter in a small block, the Markdown drawn as
a document (never as HTML), **Raw** for the exact text, and the cross (**Close**) or Escape to leave. The
entry is in the address (`/settings/agents?open=agent/user/reviewer`, that is kind, source and
name), so a reload or a shared link opens it again. The server finds the file from that identity
with the same folders, links and name check as the list (`GET /catalog/file?kind=&name=&source=`),
never from a path the browser sends; it reads at most 512 KiB (a note says when the rest is cut)
and refuses a file that is not text. Each row and the dialog carry the Zed and VS Code buttons for
the file (its absolute `path` is in `GET /catalog`, as a session repo's path is); like the other
editor buttons they are disabled with the reason when this browser is not on the computer that runs
Calin.

A role can name one of the agents (`agent` in the role, **Edit** on the role in Settings). A session
or child started in that role on Claude runs as that agent (`claude --agent`). Without a choice
nothing changes, and another runner ignores it. A role whose agent no longer exists is refused when
a Claude session starts in it, with the agent's name in the message. The default roles are the
steps of the main way of working: the lead of a session is the planner and dispatches the others.
A workflow file's own `agent` nodes still name a runner and a model, not a role.

Subagents that Claude Code or Codex runs inside its own process are shown as agents of their own too.
Child sessions appear in the session list, nested under their parent.

The **Graph** panel draws agents, repos and you as nodes, with edges for spawned, messaged,
questions and changed; each agent node carries how many messages it sent or received and how
many tool calls it started (`message_count`, `tool_call_count` in `GET /sessions/{id}/graph`).
In dry run, `demo: question` with `demo: orchestrate` makes the second child ask the lead a
question. Selecting a node filters the transcript to that agent. A scrubber replays the session
from its log. **Timeline** shows one lane per agent, with turns and tool calls as spans and
messages as arrows between lanes. Both cover the whole tree of the session.

## 7. Workflows

Without a workflow, a session runs the built-in `quick` workflow: one agent turn on your prompt,
then review. A workflow file in the home repo's `.calin/workflows/` decides more: which prompts the
agent gets, which commands check its work, when to loop, and when to ask you. Choose one in the
new-session form.

### The format by example

```yaml
version: 1
name: Implement, test, review          # shown in the app; the id is the file name
description: Optional one-liner.
budget_usd: 5                          # optional
nodes:
  - { id: start, type: start }
  - { id: implement, type: agent, prompt: "{{task}}" }
  - { id: tests, type: check }                              # each changed repo's own checks
  - { id: retry, type: loop, max: 3 }
  - id: fix
    type: agent
    prompt: |
      The checks failed (attempt {{nodes.retry.iteration}} of {{nodes.retry.max}}):
      {{nodes.tests.output}}
  - { id: gate, type: gate, message: "Is the result good?" }
  - { id: ok, type: end, status: success }
  - { id: gave-up, type: end, status: failed }
edges:
  - { from: start, to: implement }
  - { from: implement.done, to: tests }
  - { from: tests.pass, to: gate }
  - { from: tests.fail, to: retry }
  - { from: retry.repeat, to: fix }
  - { from: retry.exhausted, to: gave-up }
  - { from: fix.done, to: tests }
  - { from: gate.approve, to: ok }
```

The rules:

- The file name without `.yaml` (or `.yml`) is the id. It follows the node id rule below, and
  `quick` is taken.
- `version` is `1`; `name` is required. Unknown keys are errors, so a typo never changes
  behavior silently.
- Node ids match `[a-z][a-z0-9-]*`, are unique and at most 40 characters.
- An edge goes from `node` (its only port) or `node.port` to a node id. A port has at most one
  edge.
- One `start` node, at least one `end` node, every node reachable from `start`.
- Every cycle leaves a `loop` node through its `repeat` port, so every run ends.
- A port with no edge ends the run when taken: as failed for `failed`, `fail`, `exhausted` and
  `reject`, as success otherwise.
- Only `true` and `false` are booleans; `yes` and `no` are strings.

A file that does not validate is listed in Settings with every problem and its line, and cannot
be chosen. Calin reads the files again when they change.

### Node types

| Type | Fields | Ports | Outputs |
| --- | --- | --- | --- |
| `start` | | `next` | |
| `end` | `status`: `success` (default) or `failed` | | |
| `agent` | `prompt` (required), `fresh`, `verdicts`, `runner`, `model` | `done`, `failed`; or one per verdict, plus `failed` | `summary`, `verdict` |
| `check` | `command`, `repo`, `timeout_seconds` (default 600, at most 86,400) | `pass`, `fail` | `output`, `exit_code` |
| `loop` | `max` (required, 1 to 20) | `repeat`, `exhausted` | `iteration`, `max` |
| `gate` | `message` (required) | `approve`, `reject` | `comment` |
| `ask` | `question` (required), `options` | `answered` | `answer` |
| `parallel` | `branches`: 2 to 4 of `{ id, prompt, repos? }` | `done`, `failed` | `summary` |
| `commit` | `message` (required) | `done`, `nothing`, `failed` | |

- `agent` gives the lead agent a turn. With `fresh: true` the prompt goes to a new child session
  that starts from the session's current commits (so commit first if the work is not committed)
  and reports back. `runner` and `model` pick what the step runs on, with or without `fresh`:
  without it, another model of the lead's runner continues the same conversation, and another
  runner starts a new lead in the same worktrees, handed a summary of the session so far (two
  CLIs cannot share a conversation). The lead stays there for later steps; the transcript says
  each move. With `verdicts`, the agent is told to
  end with `VERDICT: <word>` and the node leaves through that port, or through `failed` if there
  is none.
- `check` with `command` runs it in `repo`'s worktree (the primary repo by default). Without
  `command`, it runs the `checks` from `repos.yaml` of each changed `write` repo, stopping at the
  first failure; with nothing to check it passes. `output` is the last 16 KiB of the last command.
- `gate` and `ask` make the session wait for you.
- `parallel` starts one child session per branch and waits for all of them.
- `commit` commits in every `write` repo.

### Editing workflows in the app

Settings → Workflows has **New workflow**, and **Edit** and **Copy** on each file. The editor shows
the workflow as a graph with a form for the node you pick: its fields, and where each of its ways
out leads. Each card shows the kind, the id, and what matters (runner and model, the command, the
loop's limit). The row over the graph adds a node of any kind. Each way out is a dot on its card:
drag it onto a node to wire it. Pick a node and a **+** appears beyond each free way out: the next
kind you pick is added and wired there. Delete (or Backspace) removes the picked node; Ctrl+Z
(⌘Z) and Ctrl+Shift+Z undo and redo. The graph always fits its frame; wheel or pinch to zoom, drag
to pan, 0 to fit again. The YAML tab is the file itself; both stay in sync, and the engine checks
every change as you type: a problem outlines its node in red and names it in the list (tap it to
go there). Review and save shows the change, then **Save** writes the file into the home repo,
and **Save and commit** also commits that file alone. Calin never pushes it. Editing the graph
rewrites the YAML, so comments in the file are lost then: the editor asks first.

### Templates

`prompt`, `command`, `message`, `question` and each branch's `prompt` may contain
`{{task}}` (the session's prompt), `{{session.title}}`, `{{session.branch}}` and
`{{nodes.<id>.<output>}}` (from that node's newest run; empty if it has not run). Anything else
between `{{ }}` is an error when the file is loaded.

### Budgets and runs

Only costs reported by runners count toward `budget_usd`. Calin's Codex estimates do not.
When the session tree's reported cost passes `budget_usd`, the current node is interrupted and the run ends
as failed. Whatever happens, a run ends with the session in review; you decide what to do with the
work. A message you send during a run reaches the agent at its next turn. After the run, the session
is an ordinary one.

The **Workflow** view in the Graph panel shows the graph with the active node, the edges taken,
loop counters and each node's outcome. A gate appears as a question with Approve and Reject.

A run interrupted by a server restart is closed as failed, not resumed.

## 8. Issues, automations and usage

### Issues

When `gh` is available, the new-session form has an **Issues** pill for a repo: search, pick
one, and add instructions of your own. The agent gets the issue's title, body and URL in its
prompt, and the issue's repo becomes the primary repo. Other trackers are not supported.

A task can start from **several issues**, even several of one repo: paste each issue's link in the
new-task box (up to 10). The agent gets one section per issue, in the order they appear in your
text, each with its title, URL and description; the first issue is the task's own (the task is
named after it); the others are linked to the task as issues it started from, and cannot be
unlinked. `POST /sessions` takes them as `issues`; the older `issue` still works and counts as the
first. More than 10 is refused with a 400, and an issue that cannot be read fails the start with a
message that names it.

### Links to issues and pull requests

A session links to the issue it started from and the pull requests its agents opened. When Calin
lists a repo's pull requests, it also links any whose head branch is the session's branch.
A link can point to any repo in the catalog, even one the session has not attached.
`GET /api/v1/links` lists links by session, repo, item or branch.

**Reviewing an existing pull request.** Ask the lead to review a pull request in your first
message or a follow-up. Give its GitHub URL or the repo and PR number. The lead calls
`link_pull_request` before handing off the review. The pull request appears in
**Info → Pull requests** and on the task card. If the target is unclear, the lead asks you
which pull request to review. If the lookup fails, it tells you why. Linking changes nothing
on GitHub. The lead can also link a pull request its own task opened when Calin did not.

To remove a review link through the API, use
`DELETE /api/v1/sessions/{id}/links?repo_id={repo_id}&kind=pull_request&number={number}`.

**What an agent creates is linked at once.** When an agent runs `gh pr create` or `gh issue
create` in a shell call (also inside a longer line, with `-R`, in `bash -c '…'`, or as a plain
`gh api` call that posts to `repos/<owner>/<repo>/pulls` or `…/issues`) and the call succeeds,
Calin reads the address `gh` printed, from the call's output only, and links the session that
ran it: a child session's pull request goes to the child (the task's Info panel also lists it), and a
subagent inside the lead's process goes to the lead's session. Nothing is asked of GitHub, so the
pull request shows on the task, its row and the GitHub tables' Task column as soon as the call
ends; until a listing says its title it shows the `--title` of the command, else its number. The
repo of the address must be in the catalog. The Info panel's Issue section marks the issue the
task started from ("started from") and the ones it created ("created here"). That link is also
what makes the watcher read the repo, so a merge is seen. It is a display relation only: nothing
merges or closes because of it. Limits of this rule: a call that failed is not read,
`--web` prints no address, an output cut at 64 KB loses it, and a script or an alias hides the
`gh` words. For pull requests, the next rule covers most of these cases.

**A pull request opened any other way is linked too.** When a turn that ran tool calls ends, or
a script prints the address of a pull request of a catalog repo, Calin asks GitHub once for the
pull requests you created lately and looks for the task that opened each one. A task counts when
one of its calls names the branch (`--head`, a `git push`, `git switch -c`, what a script or a push
printed), printed the address while the pull request was created, or when its worktree is on that
branch; and when one of its calls may have opened it. Commands that only read, such as
`gh pr list` or `git log`, do not count. If several tasks fit, `gh pr create` for that branch wins,
then a call that was running at that moment; if that does not settle it, no task gets the link.

This happens beside the agent, usually within seconds; if GitHub or a task's log cannot be read,
Calin tries again later. The account is the one `gh` is signed in as on the server. Limits:

- A pull request you open by hand is not taken for a task's own, unless that task's branch is its
  branch and the task runs something at that moment that could have opened it.
- Calin cannot link one whose branch and address no call or worktree of the task shows, one opened
  by another account or in a repo outside the catalog, or one opened from the background more than
  two hours after its call. Ask the lead to link those.

### The Work page

**Work** (sidebar, and the bar at the bottom of a phone) lists the pull requests, issues and CI
runs of every repo of the catalog whose `origin` is on GitHub, or of one repo picked in its
filter. Pull requests include those opened outside Calin. Each row says its state, repo, author,
when it changed, its checks and review, and names the sessions linked to it; a chip opens the
session. A pull request knows the issues it refers to: those GitHub says it closes, those its
description closes with a word such as `Closes #12`, `fixes owner/repo#12` or an issue link, and
any `#12` or `owner/repo#12` in its title (a bare `#12` is its own repository; the pull request is
never its own issue, at most 20 are kept). Calin reads this from the lists it already asks for, so
it costs no request, and it works for a pull request aimed at a branch other than the default,
where GitHub itself says nothing. The pull requests table shows them in an **Issue** column, each a
link to the issue's preview, and the issues table's **Pull requests** column lists the pull
requests that refer to the issue, besides those that share a task with it. That column shows only
the pull requests the page has loaded: the open ones of every repo of the catalog. States look as
on GitHub, an icon and a word in GitHub's color: a pull request open in
green, draft in gray, merged in purple, closed in red; an issue open in green, closed as completed
in purple, closed as not planned in gray (a closed issue whose reason GitHub did not give reads
as completed). Repos that GitHub would not answer for are named above the list with the reason,
grouped by reason ("Could not read 12 repos: …", the names in a fold; a single repo is named
once); a repo whose issues are turned off simply has none. When GitHub's hourly limit is reached,
one muted line says so ("GitHub's hourly limit is reached. The lists show what was read at 14:05;
reads resume at 15:30."): the lists keep what was read and Calin asks GitHub for nothing until
then. **Mine** (assigned to you or written
by you; the view a table opens on) or **All** narrows a table; the choice is kept. The tables sort by a column as in section 12 (the first order is most
recently updated first). The page asks GitHub for the issues assigned to you only, which is one search for all repos
(`GET /work/issues?assignee=me`). Everyone's issues are read, one call per repo, only when you
choose **All** or open the search; a "Loading the others…" line says so while they come, and the
rows already shown stay. When a GitHub project is set (see below), the issues table also
has **Priority** (the second column, right after **Repo**), **Status** and **Sprint** (after
**Task**), taken from that project's `Priority` and `Status` single-select fields (sorted by the
order of their options, which for Status is the board's order) and `Sprint` iteration field
(sorted by start date); an issue without a value sorts last. An issue's own `Priority` field
(GitHub's organisation issue fields, which a project's `Priority` field can mirror with no options
of its own) is used first, in its own options' order; the project's field is the fallback. They come from one GraphQL call per
repo, and an issue shows them only for that project. Status and Priority are chips in the colour
GitHub gives the option (gray, blue, green, yellow, orange, red, pink or purple: coloured text on
a faint background of that colour); an option with no colour is a neutral chip, and no value is
"None" in muted text. On a phone's card the priority chip sits beside the state, and the status
chip is on the line under. **Status** is the project's column; the **State** column (open or
closed) is the issue's own. Without a project, the columns are left out. When a project is set but cannot be read, they are
left out too and the list shows no error: one muted line above the table says why. A token without the
scope says to run `gh auth refresh -s read:project` on the server's machine (with a button that
copies it); a project that is not found with this GitHub login says to check it in
**Settings → Behaviour**. An issue that is in no project the list shows does not hide the columns
as long as the project exists. Click a
row for the item in full: its description and comments (shown as text, never as HTML), each
check with a link to its log, the reviews and reviewers asked, and the changed files. The pull
request popover of a session's repo strip leads there too. In dry run the page shows made-up
pull requests, runs and issues.

On an item's page you can act on it, each with one click: comment (posted with your `gh`
login), close or reopen an issue, start a session from an issue, mark a draft ready, ask for a
review, start a session on the pull request's own branch to **review** it (read and report, no
changes) or to **fix** it (pushing its branch updates the same pull request), and **send
failing CI to the agent**: the newest failed run's job names and the end of its log go to the
linked session, or to a new fix session. Failed runs on the CI tab have **Re-run failed jobs**.
**Merge…** opens a dialog that names the pull request, the method (squash, merge commit or
rebase) and the head commit; only its button merges, only while the head is still that commit,
and the branch is kept. Nothing else in Calin merges.
The dialog preselects **Create a merge commit**, or, when the repo does not allow merge commits,
the first method it allows, and says why. Once a pull request is merged (from Calin, or seen by
the refresh), Calin proposes for each session linked to it, when all of that session's pull
requests are merged or closed: **Delete the worktree** and **Archive the session**. Each is
ticked only when it is safe (nothing unsaved, nothing still running), and says why otherwise.
Nothing happens until you press **Do it**; **Not now** hides the offer for that session in this
browser. The offer shows on the pull request's page, on the session's page and on the
Worktrees page.

### Actions only this browser can take

An agent runs as you, on your machine, and could call Calin's API like the web app does. So
merging, commenting, closing or reopening an issue, marking ready, asking for a review,
re-running CI, moving project items, deleting worktrees and attachments, and saving workflow
files each need a one-time confirmation that only the web app's own page gets, at your click.

- **On your machine** (no sign-in), the first browser that opens Calin is **paired** with it.
  Another browser shows "Not paired" in **Settings → This browser**. To pair it, open
  **Settings → This browser** in a paired browser and press **Make a pairing link**: it shows a
  QR code, a link with **Copy link**, the code itself and when it expires (10 minutes, one use;
  **Make a new one** ends the earlier code).
  In the other browser, scan the QR code, open the link, or type the code in its **Settings →
  This browser**; the link opens a page that says what pairing does and pairs only when you press
  **Pair this browser**. The code travels after `#` in the link, so no server log records it.
  Calin in local mode answers on this computer only, so the link names a loopback address: a
  phone opens it only through a tunnel to this computer on the same port (the page says so).
- **With sign-in**, your browser session is what counts; a device token cannot take these
  actions.
- **Authorised devices**, under **Settings → This browser**, lists every paired browser: what it
  is (from its user agent when it paired), whether it was the first or paired with a code, when it
  paired and when Calin last saw it, and which one is this browser. The revoke button (`link_off`)
  asks first, then unpairs it at once: it cannot act any more, its open pages stop getting live
  updates, and a pairing code it made stops working. You can revoke this browser too; it then
  needs a new code to pair again. The only paired browser cannot be revoked: otherwise the next
  browser to open Calin would pair by itself. With sign-in, the same card lists your signed-in
  browsers and device tokens: sign one out, revoke a token, or make one (its secret is shown once).

What makes an agent act (starting a session, sending a message, answering a permission request
or a question, resuming, sending failing CI, and creating or running an automation)
also needs a paired browser on your machine, but **no confirmation**: nothing to click, and a
session in Autonomous mode keeps running without asking. A browser that is not paired is told
so when it tries; pair it as above. With sign-in, a browser session or a device token is enough.
Automations, workflows and an agent's own sub-agents start inside the server and need nothing.

If a script or an agent opened Calin before you did on a fresh data directory, your browser says
it is not paired: stop the server, delete `browsers.json` in the data directory, and start it
again. This keeps everything that only speaks HTTP to Calin from acting for you; it cannot stop a
program running as you that drives your browser or reads its cookies.

Pull request and CI state stays current: every few minutes Calin reads again
the repos of pull requests linked to sessions that are not over, and the repos the Work page
showed lately, once per repo. **Settings → GitHub refresh, in minutes** sets how often (default
5; 0 turns that off). What the Work page reads (issues too) is kept for that long and for 2
minutes at least, even with 0, so the page's own refresh every 30 seconds costs GitHub nothing
between two reads. When an agent merges a pull request with `gh pr merge`, Calin reads its task's
pull requests again at once, so the right panel shows the merge without waiting for the next
read. The Work page says when GitHub last answered and has **Refresh** to ask now.
At most 4 repos are asked at once. When GitHub's rate limit is reached Calin asks `gh api
rate_limit` (free) when the hour ends and reads nothing until then; with less than a tenth of the
hour's budget left it keeps what was read until the hour ends. A repo that keeps failing is asked
less and less often by the watcher. Session rows show each pull request's state ("#12 Checks failing").

### Impact reports

On a pull request's page, **Impact report** starts a session that reads the change (the repo
attached read only) and writes a report for an architect and a product owner: what changes for
users, which parts and people are affected, the risks, what to test, and the changed paths as
evidence. The report shows on the pull request's page once written; **Post as a comment** puts
it on the pull request.

### A GitHub project (optional)

**Settings → GitHub project** names one project for the home repo (`owner/number` or its URL).
Without one, nothing of projects shows. With one, the Work page has a **Project** tab with its
items in columns by status; each card leads to its issue or pull request and its sessions, and a
menu moves it to another status. An issue's page has **Add to project**. With **Move project
items when a session's pull request opens or merges** on, Calin moves the item of a pull request
a session opened to the review column, then to done once merged. Reading a project needs the
`read:project` scope of your `gh` login (`gh auth refresh -s read:project`); moving or adding an
item needs the `project` scope (`gh auth refresh -s project`). Without the scope the tab and the
issues page say which command to run. Under the project field, **Settings → Behaviour** shows the
saved project's title when Calin can read it, else the same reason. In **Settings → Doctor**,
**GitHub project** shows “Checking…” while Calin reads the board. The other checks can finish
first. When the read finishes, Doctor shows the project title or explains why the check failed.

### Automations

The **Automations** page starts sessions by themselves:

- on a **schedule**, a five-field cron expression in the server's local time (no `@daily`, no
  seconds); missed times are not made up;
- on a **new issue** in a repo (optionally with a label) or a **new pull request**, found by
  asking GitHub through `gh` every five minutes. When you enable one, what already exists is
  marked as seen, so enabling never starts a backlog.

Each automation has a prompt template (`{{date}}`; for issues and pull requests also
`{{number}}`, `{{title}}`, `{{body}}`, `{{url}}`, `{{author}}`), a workflow, repos and a
permission mode, which must be Accept edits or Autonomous since nobody is there to answer. At
most one session of an automation is active at a time; a fire that finds one is skipped. After
three failed runs in a row an automation switches itself off and says why; archiving a failed run
does not reset that count. **Run now** starts one at once.

On the **Scheduled tasks** page (Settings) each row has a switch, a play button (run now), an edit
button and a delete button. The form, for a new or an edited task, chooses the schedule from
**Every day**, **Weekdays**, **Weekly** (pick the days), **Every N hours** or **Custom** (a cron
expression), shows the cron expression it makes and the next five runs, and has two options:
**Archive its tasks when they finish** (an archive icon marks the row; the task is archived when it
reaches review or done, not when it waits for you or fails) and **Run once, then switch off** (the
row says "once"; a run by hand does not use it up, and switching the task on again arms it for one
more run). Automations are kept in `automations.json` in the data directory. In dry run, schedules
fire and GitHub triggers do not poll.

The **Model & effort** column shows each task's saved choices, such as `gpt-6 · high`.
Select the column heading to sort by model. For the same model, effort starts at
Default, followed by low, medium, high and xhigh.

Choose a **Tool** to see its models. You can set **Effort** to low, medium, high or xhigh
even if you leave **Model** on **Default**. Calin resolves defaults when the task runs.
Switching tools resets both the model and effort to **Default**. Changing the model keeps
your effort choice. Editing the schedule keeps your choices, even if the tool no longer
lists the saved model. **Run now** uses the same settings as scheduled runs.

Issue and pull request triggers have been tested only against a stand-in for `gh`.

### Usage and plan limits

The **Usage** page (`/settings/usage`) shows three figures (today, this period, and the change
against the period before it), the agent plan's limit windows with their reset times ("5-hour
window: 62% used"), then the use over a period. Costs are estimates. For Codex, Calin uses
current standard OpenAI API rates from [models.dev](https://models.dev/) for each model's
input, cached tokens and output. This shows what the tokens would cost at those rates.
Your subscription and special pricing tiers may differ. Historical estimates can change as
rates change. Other runners supply their own costs.

When Codex or Claude Code is installed, the server fetches the public catalog at startup and
daily, except in dry run. The prices of Claude models only order the model choices. The request
sends no task data. A failed refresh keeps the last rates in memory until restart.
When a price is missing, Flow shows tokens and Usage marks the cost unknown.

Limits are not kept on disk: the server asks each
agent CLI for them when it starts (Claude Code and Codex answer without running an agent or a
model), and again when a page asks and the last answer is more than five minutes old. Agents that
run report them too. A CLI that is signed out or uses an API key has none to report: the Usage page
then shows its note instead of meters. The home page shows a summary line: what needs you, what is running, and the
limit closest to full.

**Task comparison** groups matching sessions under their original task. The medians include
all matching tasks, even when the table only lists the first 200. Compare similar work by
choosing a repo, role, model or runner. The previous period has the same length. **All**
has no comparison period. Duration measures elapsed time from creation to the latest review,
completion, failure or cancellation for a task that had stopped by the end of the period.

Expand **Tokens, tools and outcomes** to inspect cache reads, cache writes, new input,
context size, failed sessions and returns to work. Input already includes cached tokens.
Context shows how much the model held at each observation. It can shrink after compaction.
Group by **Task** and expand a row to inspect that task and its agents.

When a provider counter drops, Calin starts counting a new series and preserves earlier
usage. A restart and a provider correction can look alike. If a counter resets or a provider
omits pricing, the comparison shows **Unknown** for the affected cost and the chart uses
tokens. A dash means Calin lacks the measurement. Older logs may lack cache details.

- **Filter**: the period (today, 7, 30, 90 days or all) and chips for repo, runner, model and
  role. A chip that is on is filled and has a cross; click it to take it off, or use **Clear
  filters**. Filters add up: a task has to match every dimension that has a chip on, and one of
  that dimension's chips.
- **Group by**: day, task, repo, runner, model or role. This is one choice and does not change
  the filters. Over a long range the days become weeks (above 92 days) or months (above 400).
- **Chart**: cost per day as stacked bars by the grouping (the six biggest groups, the rest as
  "Other"), with a switch to tokens. Hover or focus a bar for its exact values.
- **Table**: the groups with cost, share, tokens and tasks. Grouped by
  task, a row unfolds to the task's roles and a role to its agents. A subagent's use is counted
  in the agent that ran it.
- The period, grouping, measure and filters are in the address
  (`/settings/usage?period=30&by=task&measure=tokens&repo=api&role=coder,tester`), so a reload or
  a shared link shows the same view. `by=task` is the root sessions.

The status bar (and the phone's inbox, on its own line) shows one group per runner that reported a
window, Claude first, then Codex, then the others by id: the runner's mark, the 5-hour ring with the
percentage used inside and the time before it resets, a thin divider, then the 7-day ring and its
time: `[mark] (18) 2 h 43 | (53) 2 d 5 h`. Times read "2 h 43", "2 d 5 h", "12 min". A window the
runner does not have is left out. Claude and Codex have their brand marks; another runner shows
its initial in a small circle. The ring turns orange from 80% and red while requests are refused.
Hover a group for the full words ("Claude Code: 5-hour window 18% used, resets Tue 14:59; 7-day
window 53% used, resets Fri 18:59"). In the status bar the groups sit in the middle, always with
their times, and today's cost is on the right, before the buttons. On the phone's line the times
go first when it is narrow (below 340 px with one runner, 620 px with two or more), and the
tooltip keeps them. The countdown updates every minute without a reload. Clicking the cost or a
group opens Settings → Usage.

The status bar also shows the use of the machine the server runs on, on the right, before today's
cost: a chip icon with the processor's share, all cores together (`23%`), a memory icon with the
memory in use, the memory the machine has and the share in use (`10.0 GB / 46.8 GB (21%)`), then a
disk icon with the space left, the disk's size and the share in use (`846 GB / 929 GB (9%)`). The
memory in use is Calin's and everything else's, without the caches the system can take back. The
disk is the one that holds Calin's data directory; its space left is what Calin can still write, and
everything else counts as in use.

The tooltip has one block for each of the three: its icon, its share as a bar (orange from 80%) and
its numbers. The memory's block adds what Calin uses: its server and every process it started that
still runs below it (agent CLIs, terminals, git, with their children), then each apart. On Linux,
memory that several processes share is split between them (their proportional set size), so it counts
once; on macOS each process counts its physical footprint, the figure Activity Monitor shows.

The disk's block adds an estimate of what Calin uses: the worktrees (the `.worktrees` folder of
each repo Calin knows, on another disk too), the task files (the tasks' own folders in the data directory: logs,
attachments, artifacts and everything agents write in their work folder, with the uploads not sent
yet) and the database. What agents write elsewhere, as in `/tmp`, is not counted. The files' sizes
are added up, so data the disk stores once for several files counts for each. The server measures
in the background, at most every 10 minutes and only while someone looks at Calin; the last measure
stays until the next one ends, and the lines are absent before the first.

The numbers are read every 10 seconds while the tab is visible and once when it shows again; a
failed read keeps the last value, and a number the system does not give is left out. When the bar is
narrow the repeated units go first (`10.0 / 46.8 GB (21%)`), then the disk's sizes, then the
memory's, leaving the percentages, then the disk and the memory's percentage, then the processor,
leaving the memory icon. **Settings → Doctor** shows the
same blocks, also on a phone, which has no status bar. The server reads `/proc` on Linux and runs
`ps`, `sysctl` and `vm_stat` on macOS (at most once every 5 seconds); `GET /system/memory` answers
any signed-in browser.

When `gcloud` (the Google Cloud CLI) is installed on the server's machine, a **Google Cloud**
button sits at the left of the status bar, after the task counts; on a phone it is on the home
screen, beside **Home terminal**. A warning dot on it means `gcloud` is not signed in. Pressing it
runs `gcloud auth login` on the server, with no terminal: when this page is on the server's
machine (`localhost`), `gcloud` opens its own browser; from any other address, Calin starts it with
`--no-launch-browser`, opens Google's page in a new tab and asks for the verification code Google
shows. While it waits, a card over the button says so, with **Open the sign-in page**, the code
field and **Cancel**; five minutes without an answer stop it. A notice says who signed in, or why
it failed. **Settings → Doctor** has a **Google Cloud** check: a line that `gcloud` is not
installed (not a warning), the account when signed in, or a warning with `gcloud auth login` and a
**Sign in** button. The server asks `gcloud` at most once a minute, and never reads the access
token. `GET /gcloud` answers any signed-in browser; starting, answering and stopping a sign-in
need a paired browser. Set `CALIN_GCLOUD_BIN` to use another `gcloud` than the one on `PATH`.

The desk has no bar across the top. The left panel starts with the name Calin and the version in
the corner (a link to the inbox), then two buttons at the panel's other edge, **Search** (CTRL K)
and **New task** (CTRL J); they stay while the panel's sections scroll. With the left panel hidden
(ALT E), the two keys still open Search and New task.

The **refresh** button after the groups (Refresh the usage) asks every agent CLI for its limits
now, instead of waiting for the five-minute rule, and reads today's cost again. The icon spins
while it runs. If it fails, the old numbers stay and the button's tooltip says "Could not refresh:
…" for a few seconds. The server refuses to ask the same CLI again within ten seconds of the last
forced question and then returns what it has (`GET /usage/limits?fresh=true`).

### When a model is overloaded

When Codex reports that a model is at capacity, the conversation shows the retry.
After two consecutive overloads without progress, Calin tries another model on the
same runner. It keeps the session and worktrees. A final capacity refusal can trigger
the switch immediately. Ordinary network errors and usage limits have separate handling.

For the next ten minutes, new child sessions avoid the overloaded model. This applies
even when the lead names the model or the child would inherit it. The exclusion expires
automatically and clears on a Calin server restart. If all models are excluded, Calin
refuses new child sessions on that runner. If you choose a model while Calin switches,
your choice takes precedence. Stopping the session cancels the switch.

### When a plan runs out

When the lead agent's plan runs out in the middle of a turn (Claude's 5-hour or weekly window,
Codex's usage limit), Calin does not lose the turn. In **Settings → Fallback at the plan limit**,
switch the fallback on and list runner and model pairs in the order to try them (the arrows, or
Alt+Up and Alt+Down on a row, reorder them). The first pair whose runner is installed, signed in
and not out itself takes the turn over in the same worktrees, handed a summary, and the
transcript says so: "`claude` reached its 5-hour limit; continued on `codex` · `gpt-6`." This
works in plain sessions and in workflow steps.

With the fallback off (the default), empty, or with no pair left, the session waits: a bar above
the message box says which window is spent and when it resets, and **Resume** runs the turn
again. Calin recognizes a spent plan from what each CLI says; that reading comes from the CLIs'
own code and schema, and has not been seen on a real spent plan yet.

**It continues by itself.** Each task has a check box, **Continue when usage is back**, checked by
default; unchecked, the task waits for you. Choose it on the New task page (field **Options**), and
change it any time in the task's Info tab (section **Options**) or on the card that shows in the
conversation when it waits. With it on, the transcript says "Calin will continue this task at
18:02" and the card says "Continues automatically at 18:02". Calin waits for the reset plus 45
seconds, then runs the held turn, as **Resume now** would, and says "Usage is back: continued
automatically." If the CLI gave no reset time, Calin tries again after 30 minutes, at most four
times, then leaves the task waiting for you. A turn that hits the limit again waits again, never
sooner than a minute. If the computer slept through the reset, the task continues within a minute of
waking. Resuming, messaging or stopping the task first cancels the timer. A task
that waits on a limit survives a server restart and is armed again. A child task takes its root's
setting when an agent dispatches it. Fallback keeps priority: this only applies when the task
waits.

### What a session costs, and your plan's use

There is no budget to set: a session runs until its work is done or you stop it. What you see,
at any time, on the line under a session's title (on a phone too), is:

- its **estimated cost** ("≈ $0.42"), the session and its child sessions together, as the
  runners report it. On a subscription plan it is a value, not a bill. Codex reports no cost on
  a ChatGPT plan, so a Codex session shows its tokens instead;
- your plan's **5-hour** and **weekly** use ("5h 12% · 7d 3%") for the runners the session uses,
  the fuller one when several report a window. A window no runner has reported yet is not shown.

Tap the line for the details: the tokens and cost of the session and its children, who cost what
(agents and child sessions, highest first), and every plan window with its reset time. The
session list can be ordered **Needs you first** (the default), **Recent** or **Cost** (highest
first); the choice is remembered in the browser. In a session, **By cost** beside the agent
filter orders the agents the same way. A workflow file's own `budget_usd` still ends its run
when the session tree costs more.

## 9. Running on a server

### Reaching Calin over a private network

Calin can also answer your own devices over a private network such as
[Tailscale](https://tailscale.com) or [Headscale](https://headscale.net), without sign-in and
without a domain. Each machine on that network has an address (`100.x.y.z`) and, with MagicDNS, a
name. Give Calin the exact origins your phone or laptop will type:

```sh
tailscale ip -4                     # on the machine Calin runs on, say 100.64.0.5
CALIN_PRIVATE_URLS=http://calin-perso.tail.example:4680,http://100.64.0.5:4680 calin serve
```

Calin keeps listening on `127.0.0.1:4680` and also listens on `100.64.0.5:4680`. Through these
origins **only a paired browser gets anything**: an unpaired one sees a "Pair this browser" screen
and nothing else. Then:

1. On the machine itself, open `http://127.0.0.1:4680`. That browser pairs by itself if it is
   the first; a browser on the private network never does.
2. There, open **Settings → This browser → Make a pairing link**. The link and its QR code use the
   first private origin; pick another when you set several.
3. Scan the QR code with the phone, or open the link there, and press **Pair this browser**.

The rules:

- Each `http` origin whose host is an address is an address Calin listens on. It must be a
  Tailscale address (`100.64.0.0/10` or `fd7a:115c:a1e0::/48`); a LAN address (`192.168.x.y`),
  a public one or `0.0.0.0` stops the server at start. A name (MagicDNS) needs an address entry on
  the same port.
- If the private network is not up yet when Calin starts, Calin serves loopback at once and tries
  the address again every few seconds. **Settings → Doctor → Network** says whether it listens.
- Plain `http` is encrypted inside the tunnel. Outside it, it is not: keep the VPN always on on
  your phone and laptop. With the VPN off, a hostile Wi-Fi can answer for `100.x.y.z` (or for a
  name public DNS resolves) and steal the pairing. Prefer the address origin, or a name in a
  domain you own.
- `https` origins are accepted for later, served by a TLS proxy on the same machine that keeps
  the `Host` and adds `X-Forwarded-For`; Calin never terminates TLS. In this mode Calin refuses a
  forwarded request on `127.0.0.1` that does not name a private origin.
- Only devices of the private network (and this computer) are answered on the private address,
  even if another machine on your LAN routes it here.
- Wrong pairing codes are limited per device; five in a row end every open code.
- The same browser on `127.0.0.1`, on the address and on the name is three pairings: cookies and
  storage belong to each name.
- It cannot be combined with public mode. Notifications are not sent in this mode.
- Who reaches the address at all is your network's access rules (Headscale ACLs), not Calin's.

The design and the threat model are in `docs/specs/2026-12-05-private-network.md`.

### Public mode

Setting `CALIN_PUBLIC_URL` switches Calin to public mode. The server still listens only on
loopback; a reverse proxy on the same machine terminates TLS and forwards to it. Every request
must come from a signed-in browser or carry a device token. The server refuses to start unless
all of these are valid:

| Variable | Meaning |
| --- | --- |
| `CALIN_PUBLIC_URL` | The exact origin users type, `https://calin.example.com`. |
| `CALIN_OIDC_ISSUER` | Your OpenID Connect provider's issuer URL. Register `<CALIN_PUBLIC_URL>/auth/callback` with it as the redirect URI. |
| `CALIN_OIDC_CLIENT_ID` | The client id registered with the provider. |
| `CALIN_OIDC_CLIENT_SECRET` | Optional. Without it, Calin relies on PKCE alone. |
| `CALIN_ALLOWED_USERS` | Who may sign in, comma-separated: email addresses, or `sub:<subject>`. Must not be empty. |

An email matches only when the provider says it is verified. Signed-in browsers stay signed in
for 30 days from their last use. Removing someone from `CALIN_ALLOWED_USERS` ends their sessions
and device tokens at the next start.

### Installing

```sh
calin server install --domain calin.example.com \
  --issuer https://your-tenant.eu.auth0.com/ --client-id <id> --allow you@example.com
```

This writes a systemd unit, an environment file (mode 0600) and a Caddy site to a staging folder
(`calin-install` by default) and prints the commands to run as root. It changes nothing on the
machine itself. Options: `--client-secret-file` (read from a file so the secret stays out of your
shell history), `--user` (default `calin`), `--data-dir` (default `/var/lib/calin`), `--binary`
(default `/usr/local/bin/calin`), `--port` (default 4680), `--repos-dir` (folders the service may
write to, default `/srv/calin`; repeatable), `--staging`.

`calin server check --domain ... --issuer ...` verifies the result: the service, the public URL,
the provider, and the CLIs. It shows that `claude` is installed, not that it is signed in.
`calin server uninstall` prints how to remove an installation; it deletes nothing.

After the first sign-in, sign in to `claude` and `gh` as the service user through Calin's own
Terminal panel.

### Device tokens

For scripts, create a token in **Settings → Device tokens**. It is shown once, as `calin_...`.
Send it as `Authorization: Bearer <token>`:

```sh
curl -H "Authorization: Bearer $CALIN_TOKEN" https://calin.example.com/api/v1/sessions
```

Tokens and signed-in browsers are listed and revoked in Settings. In local mode there are none.

### The phone app and notifications

Served from its domain, the web app can be added to a phone's home screen. **Settings →
Notifications → Notify this device** subscribes the browser to push notifications: when a session
waits for you, reaches review or fails. Each kind can be switched off. Push needs public mode.

None of this has been tried on a real phone, with a real provider and domain, or on a real server
yet; the generated Caddy file has never been checked by Caddy.

### Warnings

- **Whoever signs in gets a shell** on the machine, through the Terminal panel and through the
  agents. Keep the allow-list short.
- **Agents are not sandboxed.** They run as the service user with a full shell. Run the service as
  a dedicated user without sudo, which is what the install does.
- **The reverse proxy** must keep the `Host` header and set `X-Forwarded-For`. A proxy that does
  neither makes outside requests look local, and the agents' tool endpoint answers only to local
  requests. Caddy's defaults are safe.
- Providers behind a private certificate authority, and outbound proxies, are not supported.

## 10. Reference

### `calin` commands

| Command | What it does |
| --- | --- |
| `calin` or `calin serve [--bind ADDR:PORT] [--home DIR]` | Run the server. `--bind` defaults to `127.0.0.1:4680` and must be a loopback address; private network addresses come from `CALIN_PRIVATE_URLS`. |
| `calin home init [DIR] [--scan DIR]...` | Scaffold a home repo (section 3). |
| `calin server install ...` | Write the service files and print the root commands (section 9). |
| `calin server check ...` | Verify an installation. |
| `calin server uninstall` | Print how to remove an installation. |

`calin --help` and `calin <command> --help` list every option.

### Environment variables

| Variable | Effect |
| --- | --- |
| `CALIN_HOME` | Data directory. Default `~/.calin`. `--home` overrides it. |
| `CALIN_DRY_RUN=1` | Run every agent on the simulated agent. |
| `CALIN_MOCK_DELAY_MS` | Delay between the simulated agent's chunks. Default 40. |
| `CALIN_CLAUDE_BIN` | Path of the Claude Code CLI. Default `claude` on `PATH`. |
| `CALIN_CODEX_BIN` | Path of the Codex CLI. Default `codex` on `PATH`. |
| `CALIN_GH_BIN` | Path of the GitHub CLI. Default `gh` on `PATH`. Never run in dry run. |
| `CALIN_GCLOUD_BIN` | Path of the Google Cloud CLI. Default `gcloud` on `PATH`. |
| `CALIN_CONTAINER_BIN` | Path of the container engine to use. Default `podman` and `docker` on `PATH`; none in dry run. |
| `CALIN_LOG` | Log filter, for example `debug` or `calin_core=trace`. Default `info`. Logs go to stderr. |
| `CALIN_PRIVATE_URLS` | Private network mode: the origins your other devices type, comma-separated (section 9). |
| `CALIN_PUBLIC_URL`, `CALIN_OIDC_ISSUER`, `CALIN_OIDC_CLIENT_ID`, `CALIN_OIDC_CLIENT_SECRET`, `CALIN_ALLOWED_USERS` | Public mode and sign-in (section 9). |
| `CALIN_PUSH_CONTACT` | Public mode, optional: a `mailto:` address push services can reach the operator at. Default: the public URL. |
| `CALIN_UNSAFE_DEV_ALLOW_HTTP_LOOPBACK=1` | Development and browser tests only: allows plain `http` on loopback for the public URL, the provider and push. Never on a real server. |
| `CALIN_UNSAFE_DEV_UPDATE_URL` | Development and browser tests only: a stand-in for GitHub's releases, plain `http` on loopback, also read in dry run. Never on a real server: it decides which program replaces Calin. |
| `CLAUDE_CODE_ENABLE_TODO_TOOLS=1` | Enables Claude Code's native task tools for every model. Calin's step checklists work without this setting. |
| `CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1` | Claude Code's own. Calin sets it for every agent whose task has the advisor off (the default), see "Advisor". Set in the server's own environment, it turns the advisor off for every agent and the task option cannot turn it on. |

Inside a task's Terminal panel, `CALIN_SESSION_ID` is set to the session's id; the home terminal has none.

### The data directory

Everything here is machine-local and can be rebuilt or recreated, except your settings, the repos
you registered by hand, automations and sign-in state:

```
~/.calin/
  calin.db                   SQLite index, rebuilt from the logs if missing
  calin.lock                 held by the running server
  settings.json              home repo, scan roots, clone root, sessions at once
  repos.json                 repos registered by hand, and the ids of declared repos
  automations.json           automations, their runs and what their triggers have seen
  auth.json                  public mode: signed-in browsers and device tokens (hashed)
  push-vapid-key.json        public mode: the push key pair
  push-subscriptions.json    public mode: devices subscribed to notifications
  repos/                     default clone root
  sessions/<id>/
    events.ndjson            the session's event log, append-only
    session.json             what the session was created with
    work/                    working directory of a session with no repo; worktrees made
                             before 2026-11-30 (one folder per repo name)
      artifacts/             files agents create for you: reports, plans, pages, pictures
    attachments/<id>/<name>  files sent with the session's messages
  uploads/                   files picked but not sent yet; removed after a day
```

A session's worktree of a repo lives in that repo, at `<repo>/.worktrees/<title slug>-<session
id>`, so it sits beside the code it changes. Calin adds `/.worktrees/` to the repo's own
`.git/info/exclude` the first time (never to the tracked `.gitignore`), so git never lists it.
If the repo's checkout is read-only, attaching it fails and says so.

### The API

The web app uses a REST API under `/api/v1` and one WebSocket; the route table is in
[`server/internal/proto/api.go`](../server/internal/proto/api.go). It is not versioned for
outside use yet.

## 11. Limits and known gaps

What is not there:

- No desktop app.
- Two agent runners: Claude Code and Codex. The Agent Client Protocol is not used.
- GitHub is the only issue tracker.

What has not been tried for real:

- Pull requests, issues and the issue and pull request triggers ran only against a stand-in for
  `gh`.
- Sign-in with a real provider and domain, an install on a real server, the installed app and
  notifications on a real phone. Push to a real push service is untested from the server, and a
  failed push is not retried.

Rough edges you may meet:

- If a Claude session has no step checklist, **To do** can still show Claude's native plan when the model uses its task tools.
- Stopping a session leaves its running tool calls shown as open; a tool call cut short by an
  interrupt shows as failed.
- Descendants stopped with their parent and children that fail during a server restart
  send no report.
- A workflow run or a session cut short by a server restart is marked failed; continue it with a
  message.
- Idle worktrees are never cleaned up; disk use grows with sessions.
- The remote is always `origin`; forks are not handled.
- An agent that edits files through its shell instead of its edit tool still shows in Changes,
  but the count on the Changes tab may lag.
- Some errors from saving settings or an automation do not name the field.
- The usage range starts at your browser's midnight while days are the server's.
- Log lines survive a crash of the process, not a power cut.
- Timeline marks and some arrow targets are smaller than a comfortable touch target.

## 12. The web app

The web app is `apps/app`, built from the validated redesign (`docs/design/redesign/`). `make
build` builds it and embeds it in the binary, which serves it on every address that is not an API
or sign-in route.

### Run it

```bash
make build && CALIN_DRY_RUN=1 target/go/calin serve   # the app at http://127.0.0.1:4680
make dev-server   # or, while changing the app: the server with the mock runner, on 127.0.0.1:4680, data in target/dev-home
make dev-app      # and the app on http://localhost:5174, /api proxied to the server
```

In public mode, a browser that is not signed in sees only the sign-in screen; Sign in returns to
the address that was asked for. The settings menu names who is signed in and has Sign out. Device
tokens and the browser's sign-in sessions have no page in the app yet (`/api/v1/tokens` and
`/api/v1/auth/sessions` work).

In local mode the first browser that opens Calin is paired; the new app pairs itself when it is
that first browser. A browser that is not paired still reads the task list, but gets no live
updates and cannot archive; where it is refused, a link leads to **Settings → This browser**,
which explains pairing and takes a code. A paired browser makes a pairing link there (QR code,
link, code, expiry); the link opens `/pair`, which pairs on a button press, then opens the task
list. Below it, **Authorised devices** lists the paired browsers (this one tagged) and revokes one
after a confirmation; with sign-in it lists the signed-in browsers and the device tokens instead,
and makes a token. `make check` checks, tests and builds the new app too.

The layout follows the window: 1024 px wide and more is the desk (left panel, centre,
right panel, status bar); below, the phone (one column, a top bar with Back, a bottom bar with
Inbox, GitHub, New task, Search and Settings). Both serve the same addresses and the same data.

Every table of the app sorts by any of its data columns. Click a column's header: once for
ascending (an arrow ↑ shows), again for descending (↓), a third time for the table's first order.
On a phone, where a table is a list of cards without headers, **Sort by** above the cards and its
direction button do the same. Issues and pull requests keep their order when you leave the page;
the other tables keep it until you leave.

On the desk, a thin line separates every two columns, and every second row has a slightly lighter
background, so a row reads across. Every cell, header label included, has the same 12 px margin
on both sides, so no text touches a line, and the header's lines continue into the rows in one
straight line. Each line is a handle that sizes the column on its left, as in a spreadsheet: drag
it to the right and that column widens while the columns after it move; drag it to the left and
it narrows, and they follow. No other column changes size. A column goes from 32 to 960 px. The
wide column (the title) takes the rest of the row until you size it from the line on its right;
from then on it has a width like any other, and the last column takes the rest of the row. Focus
a line and press the arrow keys for steps (Shift for bigger
ones, Home and End for the limits), or double-click it to bring its column back to its first
width. The widths are kept per table. A table wider than its card scrolls inside the card.

On the desk, every table lets you move its columns. Press a header's label and drag it sideways
(past about 5 px; a press that does not move is still a click that sorts): the column follows the
pointer, a vertical bar in the accent colour marks where it will land, and letting go drops it
there. Escape, or letting go above or below the header row, cancels; a drag never sorts and a drag
on a line still resizes. When the table is wider than its card, a drag near its left or right edge
scrolls it. From the keyboard, focus a sortable header's button and press **Alt+←** or
**Alt+→** to move the column one place; a screen reader hears "Priority moved to position 2 of
11". The wide column stays the wide column wherever it goes, and a line sizes the two columns
that are side by side now. The new order is the default from then on: it is kept in this browser,
per table, comes back at the next visit, and travels with the layout in **Export and import**.
A column the saved order does not know (a later version added it, or the GitHub project columns
appeared) shows at its usual place next to its usual neighbours. **Reset columns**, a small
button in the table's top right corner (it shows when the pointer or the focus is in the table,
and is enabled only when the order or a width differs from the first ones), brings back the first
order and widths of that table. A phone keeps its cards and its "Sort by" list as they are: the
saved order does not change them.

### Addresses

Everything the user looks at is in the address, so Back and Forward return exactly there, and an
address can be shared. Defaults are left out, so one view has one address.

| Address | View |
| --- | --- |
| `/` | Home: the task list on a phone; on a desk the new-task page (the name Calin at the head of the left panel leads here), or the set-up while nothing is set up |
| `/tasks/{task}` | A task, on its Flow tool |
| `/tasks/{task}/{tool}` | A task's tool: `flow`, `changes`, `terminal`, `editor`, `artifacts` |
| `/tasks/{task}/artifacts/view?open={key}` | A single HTML artifact in its own tab |
| `?agent={agent}` | On a task's Flow: the agent whose conversation is open |
| `?panel={tab}` | On a task: the right panel's tab, `info` (default), `changes`, `files`, `agents` |
| `?file={repo}/{path}` | On a task's Changes or Editor: the open file, by repo name and path in the repo |
| `?repo={repo}` | On a task's Terminal: the worktree the shell runs in, by repo name |
| `/github/{list}` | GitHub: `issues`, `pulls`, `deployments` |
| `?preview={owner}/{repo}/{number}` | On GitHub: the issue or pull request previewed |
| `&full=1` | With `preview`: the preview is open at full size, in a dialog over the page |
| `/new` | New task |
| `/new?text={text}` | New task with its text filled in (an issue's link, from "Start a task") |
| `/archived` | Every archived task |
| `/setup` | Set up Calin on this machine |
| `/search` | Search (also CTRL K) |
| `/terminal` | The home terminal: a shell in the home repo, owned by no task (also ALT H) |
| `/settings` | The settings menu |
| `/settings/{page}` | A settings page: `projects`, `agents`, `worktrees`, `behaviour`, `scheduled`, `connectors`, `doctor`, `usage`, `browser` (This browser), `notifications`, `appearance`, `shortcuts`, `export` (Export and import); `usage` also reads `period`, `by`, `measure`, `repo`, `runner`, `model` and `role` from the query; `agents` reads `open` (`<kind>/<source>/<name>`) for the file open at full size |
| `/pair` | Pair this browser; a pairing link adds `#code={code}`, which the page takes out of the address |
| `/dev/components` | Every base component in every state, for visual checks |

Only `apps/app/src/app/address.ts` builds and reads these. What this browser remembers instead
of the address (folded sections, hidden panels, drafts, the place in each
task) is one store kept in local storage under `calin.app.ui.v1`. A draft is the text of an
input that was not sent (the new task box, a chat box per agent, an answer, a comment): it comes
back when the input opens again and goes when the text is sent. The 12 newest drafts are kept,
each cut to 8000 characters. The new task page also keeps the options you changed and the files you
attached until the task starts. A task's place is its last address, plus small values a tool
saves for itself with `ui.setPlace(task, key, value)` (a chat's scroll position, a selected
item); opening a task by a bare link (`/tasks/{task}`) from elsewhere goes to that address.
A chat also keeps the last block this browser showed: when a later visit finds more, a wavy
**New** line stands before the first block that came since. The chat opens at the end (or where
you left it), not at the line. While the line is off screen, a **Jump to new** pill floats above
the message box, with an arrow towards the line: it scrolls the line to the top and stops the
chat following the end. Its cross removes the line and goes back to the end. Once the line has
been on screen, the pill is gone for this visit. What arrives while the chat is open and visible
counts as read.
Search and filter fields and secrets are never kept.

This browser keeps the store above (`calin.app.ui.v1`), comparison branches
(`calin.app.comparisons.v1.<task>`), unsent line comments (`calin.app.review.v1.<task>`) and its
pairing key (`calin.browserKey.v1`) in local storage. Only part of the store is configuration, listed in
`CONFIG_KEYS` in `apps/app/src/app/ui.ts` (folded sections, hidden panels, issue and pull request
views, panel sizes, column widths, changed shortcuts): Settings, Export and import carries it. A new configuration
key is added to `CONFIG_KEYS` and to `loadUi`, and is then exported and imported with no other
change. The rest is working state and is never exported.

Search (`/search`) finds tasks, pull requests, issues and actions by every word of the query; ↑ ↓ move, Enter opens,
Esc goes back.

Keys: CTRL J new task, CTRL K search, ALT H home terminal, ALT E left panel, ALT A right panel, and on a task ALT C
Changes, ALT T Terminal. On a Mac, Option is the Alt key and ⌘ does what Ctrl does;
the tooltips and the Shortcuts page then print ⌥ and ⌘. Keys are matched by their physical place, so they work on
every keyboard layout, and are named as on a US keyboard. In a terminal, Ctrl with a letter goes to the shell
(Ctrl+J is a newline there); on a Mac, ⌘J still opens New task from it. What AltGr types never runs a shortcut.

To change a key, open **Settings → Shortcuts**, click the keys of a row and press the new ones. They are saved at once,
in this browser, and used without a reload. Escape, or leaving the button, keeps the old ones; **Reset** on a changed
row brings the default back. Keys need Ctrl (⌘) or Alt, Shift may be added, and keys that another shortcut has, or that
save (Ctrl+S) or send (Ctrl+Enter), are refused with the reason. A browser may keep some keys for itself, such as ⌘T
and ⌘W: Calin never gets those.

In the settings, Ctrl+S (⌘S) is a click on **Save**, also while you type in a field. Where a form has a Save button of
its own (a repo's base or commands, a scheduled task), that one is pressed when the focus is in the form, and only then.

### Where each screen lives

Each screen is in its own folder under `apps/app/src/features/`, with one entry file
(`index.tsx`) that the shell imports: `tasks`, `flow`, `changes`, `terminal`, `editor`,
`artifacts`, `details` (right panel Info, Files and Agents), `github`, `newtask`, `archived`, `setup`,
`search`, `settings`, `dev`. A screen not built yet shows a dashed placeholder that names its lot.
To fill one, replace the placeholder in that folder's entry file and keep its exported names;
nothing outside the folder changes. Shared parts: `src/ui/` (base components and the icon map),
`src/model/` (what a session means as a task), `src/app/` (the shell, the addresses, the data).

### Task states

`apps/app/src/model/task.ts` is the one place that turns a session into a task's state and
group. It reads `Session.attention`, which the server fills in from the session's status, the
reason it waits, and its team (a root session covers its whole team).

| Attention | State | Group |
| --- | --- | --- |
| `question` | Question | Needs you |
| `permission` | Permission | Needs you |
| `limit`, `error` | Error | Needs you |
| `silent` | Silent | Needs you |
| `review` | To review | Needs you |
| `review`, for an agent of the team whose dispatched sessions still run | Waiting for agents (a team agent's node only; a task keeps its own state) | none |
| `working` | Working | In progress |
| `working`, for a session in review, or archived, whose agent left a subagent or a background command running | Working | In progress |
| `done`, `stopped` | Done | Done |
| pinned (`Session.pinned`, any state) | its state | Pinned, first |
| archived (always `done`) | Done, or Working while its background work runs | Archived |

Pinning is `POST /sessions/{id}/pin` and `/unpin` (any signed-in browser); archiving needs the
paired browser, and its refusal is shown under the list.

A task row's card shows the state's reason, then each repo of the task with its pull requests
(number, state, CI tag) and the buttons Zed, VS Code and Open the pull request. On a desk the card
opens to the right of the row after the pointer rests on it, and the repo and pull request counts
hold it open; on a phone the counts open the same content under the row, with "Open" and without
the editor buttons. The editor buttons stay greyed with their reason until the server can open an
editor (`apps/app/src/model/externalEditor.ts`).

### Flow, agents and the task's info

The Flow tool (`/tasks/{task}`) draws the task's team from `GET /sessions/{id}/graph` and
`/team`: the planner (the root session's lead) in the centre, You and every other session's lead
around it. A node shows the agent's role and task, runner, model and effort, its state, and its
message and tool-call counts. Links are of three kinds, each with its count: prompt (a dispatch,
a note down the tree, a message from You), report (a report, a note up the tree or to You),
question (an agent asking another agent, or You). Drag to move, scroll or pinch to zoom toward
the pointer, `+` `−` `0` on the focused graph; the star takes the shape that fits the room. The
graph is read again when an agent of the team does something.

**Active time** in the task list counts the time any member of the team spends preparing or
running. If two agents work together for five minutes, the task gains five minutes. Each
agent's node and chat header show that agent's own session time. The clock pauses during a
wait or review and picks up where it left off when work resumes.

If a session fails, the bottom of its node shows the reason and **Retry**, even if the agent
never started and has no conversation. **Retry** stays on the graph and restarts only that
session on the same runner, using the same worktrees. If the agent never opened a conversation, Calin
finishes preparing the repos and gives it the original task or child brief. Otherwise the agent
continues its conversation. If the retry fails, the node shows the new reason. To retry, use a
paired browser and unarchive the task if needed.
If setup failed before a workflow began, start a new task with that workflow. Calin cannot
recover its original definition and will not skip its steps.

Under its state, a node and an Agents row say what the agent does now, in one short line. The
server sends the facts as `activity` on each team member and on each agent node of the graph
(`AgentActivity`: the oldest open tool call with its kind, title and start, how many are open,
the time of the agent's last output, the start of the running turn, and the sessions it waits
for); the page does the clock, and the durations tick every 5 seconds without a reload.

| Line | When |
| --- | --- |
| `Running cargo test · 4 min`, then `+2` | A tool call is open (the oldest one shows; `+2` is how many others are open) |
| `Thinking · 40 s` | A turn runs with no tool open; the time is since the last output |
| `Waiting for coder, tester` | The agent's own turn ended while sessions it dispatched still run (queued, preparing, running or waiting). The state reads **Waiting for agents**, not "To review" |
| `Silent for 16 min`, in the question colour | The state reads **Silent**: no tool is open and nothing came out for 15 minutes. The hover text says "No output since 14:02. The agent runs no command: it may be stuck. You can interrupt the turn from its conversation." |
| `Silent for 6 min`, in the question colour | A tool is open and nothing came out for more than 5 minutes (`SILENT_AFTER_MS`). The node's hover text says "No output since 14:02. The agent may be waiting on a long command. You can interrupt the turn from its conversation." |

"Output" is any item that starts, goes on or ends: text, reasoning, a tool call. A session that is
queued or preparing shows no line: the server does not record why (the reason of `waiting` is the
only one it keeps). A graph looked at in the past (`at`) carries no activity.

A subagent of the CLI is not a node of its own: its node lists the ones that run now, one line
each (`↳ what it was asked · 40 s`), and the finished ones stay in the "N subagents" count.

A node, or a row of the right panel's Agents tab, opens that agent's conversation
(`?agent={agent}`): its prompts and messages to and from the other agents, its text, each run of
tool calls on one line that opens to the calls and their results, its subagents folded. A
command still running shows `Running… 2 min 10 s` on its row, and on the run's line while it is
closed, in the question colour past 5 minutes. A
question, a permission request and a stop (an error, a stop, a usage limit) wait in place with
their buttons; a stop resumes on the same runner or on another runner and model. The box at the
bottom writes to the agent through `POST /sessions/{id}/messages`, which reaches a session's
lead: a subagent cannot be written to, and says so. Answering, writing and resuming need a
paired browser. The task header renames the task (click its title). The box is one bordered field
with a tool row under the text. The paperclip comes first, followed by the open agent's
[model and effort](#model-and-effort). **Stop task** and **Send** sit on the right.
**Stop task** asks for confirmation and appears only while you can stop the task.
On the graph, in other tools, or when you cannot message an agent, the task header
shows **Stop task** instead.

Long conversations open on the newest messages unless you left partway through.
Scroll up or select **Show older messages** to read earlier replies without losing
your place. Calin keeps recent conversations in this tab's memory.

Above the message box, beside the agent's state, one line says what goes on in the background:
"Step 2 of 4: Build the route · 1 needs you · 2 agents · 1 command in background". Select it to
unfold the list, and again to fold it; Calin remembers your choice for every chat. The list has
one row per agent, subagent and shell command, with what it does and for how long. Agents and
subagents link to their conversation. The lead of a task sees its whole team and the task's
current step; a child agent sees only what it started; a subagent's chat has no such line.
The step shows until the task is over or archived, also while the lead rests between turns.
Finished work leaves the list. A failed agent, subagent or command stays until the agent that
started it ends a turn: the one that ran at the failure, else the next one, however late it starts.
A usage limit stays until it resets.

The conversation's header shows how full the agent's context window is: a ring with the
percentage inside and the size ("182k / 1M"). It opens a card titled Context that lists what
uses the window, largest first: each category with its tokens and share, the buffer kept for
compaction and the free space last, and under Messages the tool calls by tool, your messages,
the agent's messages and the attachments. A phone shows the same list as a section under the
header. The Agents tab shows a small ring per agent. Claude reports all of it, asked after every
turn (`get_context_usage`, no model call); Codex reports only the size, so its card says it has
no breakdown; a tool that reports nothing, and a subagent, show nothing. Calin does not
estimate what a tool does not say. The log keeps the newest report as a `context_usage` event.

The right panel's Info tab lists the steps the planner declared with their time, the lead's
to-do list, the pull requests repo by repo with their state and CI, and the linked issues.
A click on a pull request or an issue there opens it at full size over the task
(`/tasks/{task}?pull={owner}/{repo}/{number}` or `?issue=…`): the same preview as the GitHub page,
with its actions, and the **Open in the GitHub page** icon (a diagonal arrow) to go there. The cross
goes back to the task.
Each pull request has a button that opens it on GitHub in a new tab, without the preview; the
pull requests table has the same button after the pull request's number.
On a desk each pull request has the buttons Zed and VS Code, which open the worktree of the
session that opened it (a repo can have several pull requests, each from its own session); a repo
with no pull request yet has them for its worktree in the task.
Artifacts lists what the task and its child sessions produced (workspace spec, section 7).
Select a file to open it at full size over the current view. Close it to pick up where you left off.
On a phone, the Flow page shows the Agents list and the Info sections under the graph.

Agents are told to create every file meant for you in their session's artifacts folder,
`sessions/<id>/work/artifacts/` in the data directory. They also get its path in
`CALIN_ARTIFACTS_DIR`, which your own scripts and skills can use as their output folder. An agent
writes there without asking, unless the task asks about every edit.

The Artifacts tool (`/tasks/{task}/artifacts`) shows each file meant for you as a card with its kind,
where it is and which session made it. Those are the files directly in an artifacts folder, and
archify pages (`.archify/<folder>/<name>.html` at the top of a repo or work folder, except
`*.visual-check.html`). **Other files**, closed until you click it, holds the rest: drafts, test
pictures, notes. A task from before 2026-12-26 may have only other files.
Each group shows its 200 most recent files. The Info panel lists and counts only the files meant
for you. Refresh reads the list again (it is read when a session starts or changes status, not on every event). Open full size shows a page in a sandboxed frame (it runs its own
script and can reach neither the app nor the network), a diagram or image as a picture, and Markdown
as text. On an HTML card or in its full-size dialog, hover over the arrow leaving a square to see
**Open in new tab**. Click it to open the page in the same sandbox under a small Calin header.
You can reload the tab while the file remains in the task's artifact list. What counts as an
artifact, and why `.gitignore` does not matter, is in the workspace spec, section 7.

### GitHub

`/github/pulls` and `/github/issues` list the open pull requests and issues of every repo
(`GET /work/pull-requests`, `/work/issues`, read again every 30 s while the page is open). A title
opens the preview in the address (`?preview={owner}/{repo}/{number}`; the repo is its catalog id
when the server names no `owner/repo`): body, comments, a box to comment, and for a pull request
its checks with Re-run CI, which re-runs the failed runs of its branch and stays greyed ("Re-run
asked") until its checks or its failed runs change. A draft pull request has Mark ready and an open
one has Merge, with the merge method to choose (the ones its repo allows); a merged or closed one has
neither. Mark ready waits for a draft's CI to pass; Merge waits for the CI and for requested
changes to be dealt with (a missing second review does not stop it: the dialog is the
confirmation). The merge opens a dialog that names the pull request, the method and the head commit, keeps the branch, and refuses if the
head moved. An error shows in place, as the server said it. An issue's "Start a task" (the New
task icon before the repo's name in the issues table, the button in the preview and on a phone's
card) opens `/new?text={issue link}`. On a desk the preview is a panel over the right of the tables: drag its
left border to size it (double click for the default 480 px, arrow keys for steps; 320 to 960 px,
at most 60% of the window), and the width is kept in this browser, one for issues and pull
requests, and carried by the configuration export. Its **Open at full size** button (`open_in_full`)
shows the same item in a dialog (`&full=1`, so a reload keeps it); the cross or Escape closes the
dialog and leaves the panel open.

A pull request's preview has two tabs under its header: **Conversation** (the body, checks, the
reviews and comments) and **Files changed**, with the number of files once known. Files changed lists each
changed file with its path, a status word (added, deleted, renamed, modified), its added and
removed lines and its diff, read only: you cannot comment on a line there. A file's header folds
its diff, and a file with a very long diff starts folded. A binary file is listed without lines.
The diff is read when the tab is first opened; when it is too large (more than 200 files or about
1 MiB of diff) the page shows what fits and says "The diff is too large to show in full: open it
on GitHub". An issue has no tabs.

The header of the preview, in the panel and in the dialog alike, stays in place while the body
scrolls, with the tabs. It shows the title, `#number`, the state, the repo and a pull request's
branches as `base ← head` (`base ← fork` when the head is in a fork), at once from the list's row while
the body still says "Loading…". On the right are a pull request's actions (Mark ready, **Copilot review**, the merge
methods, Merge; on a phone they lead the body instead, so the header stays short) and the icon buttons, each with a tooltip:
the GitHub mark (**Open on GitHub**, a new tab), the diagonal arrow (**Open in the GitHub page**,
only in a dialog opened from a task), **Open at full size** (the panel only) and the cross
(**Close**). Why a button is blocked is its tooltip and one muted line under the header. The
buttons of the preview take GitHub's dark theme colours: green for Merge and Comment, grey for
Mark ready, Copilot review, the merge methods and Re-run CI. **Copilot review** asks GitHub Copilot
for a review once you confirm. Once GitHub took the request it reads "Copilot reviewing…" with a
spinner and stays blocked until the review arrives, also when you close the preview and open it
again; meanwhile the open preview reads the pull request again every 30 seconds. Then you can ask
again. It is blocked on a pull request that is not open, and not on a draft. Under the checks, **Reviews** lists who was asked, each review
(who, its verdict, when and its text) and the line comments of the reviews as threads, each with
its `path:line`; a resolved or outdated thread is folded, an open one is not. When the threads
cannot be read, one muted line says so. The last read of each item is kept while the page is
open: opening it again shows it at once and reads it again behind. The read starts at once, by
`owner/repo`, without waiting for the lists; the server reads the pull request and its repo's
merge methods together and keeps the methods for five minutes. Comments and bodies are shown as plain text. Deployments is an empty
state: the server has no deployment data (`apps/app/src/model/deployments.ts`).

### New task

`/new` is one box for what should be done, the role of the task's first agent (one of the
settings' roles; the planner is selected until another is chosen, and the choice is hidden when
the settings have no role), the agent's tool, model and effort (the tools and their models are
what `GET /runners` reports; a first choice comes from the role's own values, then from the
settings' defaults, and "Default" leaves it to the tool), and the
permission mode. There is no
repo picker: the agent picks the repos. "Linked issues" appears only while the text holds a
`github.com/<owner>/<repo>/issues/<n>` link: one row per issue, in order of first appearance, each
issue once (owner and repo compared without case), however many are of one repo. Each issue is
read through the registered repo whose remote names that repo, on its own and once while its link
stays in the text, so a row that cannot be read says so ("Could not read: …") without hiding the
others. The task starts from all the issues that were read (`CreateSessionRequest.issues`); past
10 the page says "and N more not sent". A link to a repo that is not registered is still sent
as text. The text, the options you changed and the attached files stay when you leave the page or
reload it, until the task starts; the next task begins from the defaults. An option you left alone
follows the settings, and a kept role, tool or model that no longer exists gives way to the default.
`/new?text=` fills the box and starts nothing: it begins another task, so the options go back to the
defaults and the files are dropped, then the text leaves the address.
Starting needs the paired browser; the server's refusal is shown under the form. Attached files
are staged with `POST /attachments` and named in the request. After the start, the app opens the
task, and its Flow moves to the chat of the agent that was started as soon as that agent exists
(within a minute of the start; a task opened any other way opens where it was left).

### Archived tasks

`/archived` lists every archived task, newest first: its repos, when it last changed (`updated_at`;
the server keeps no archive date), its first pull request, and Unarchive. A row stays, greyed,
until the page is left. Archiving and unarchiving are paired-browser routes: from a browser that is
not paired the server's refusal ("this browser is not paired with Calin: pair it in Settings, This
browser") is shown under the list, on the left panel and on this page alike. The server also
refuses (409) to archive a task whose agent may still act.

### Set up and first run

`/setup` has three steps: the home repo (pick a folder or name a new one, read what Calin would
write there, confirm: `GET /folders`, `POST /home/preview`, `POST /home/init`), the repos (scan a
folder, tick the clones to add: `POST /home/scan`, `POST /home/repos`, then an explicit Commit of
`.calin/repos.yaml`), and Doctor (a link, with the count the Doctor page shows). Below them the repos
Calin knows, with their set-up command and checks read-only: the server has no route to change
them, they live in the home repo's `.calin/repos.yaml`. The folder routes need the paired browser.
The same content is the desk's centre at `/` while no repo is added or no coding tool is found
(outside dry run the mock runner does not count as a tool); on a phone the inbox says so and links
to `/setup`.

### Icons

Every icon is a Material Symbols icon (outlined, weight 400), bundled as an SVG path from the
`@material-symbols/svg-400` package, through one `Icon` component. `src/ui/icons.ts` maps each
meaning to its Material name; a screen names the meaning. Zed, VS Code, Claude and OpenAI keep their own marks; a runner with none shows its initial in a circle.

| Meaning | Material Symbols | Meaning | Material Symbols |
| --- | --- | --- | --- |
| Question | `help` | Repo | `book_2` |
| Permission | `lock` | Pull request, GitHub | `pull_request` |
| Error | `cancel` | Pin | `keep` |
| To review | `visibility` | Archive | `archive` |
| Working | `play_circle` | Unarchive | `unarchive` |
| Waiting for agents | `hourglass_top` | Edit, run now | `edit`, `play_arrow` |
| Silent | `volume_off` | | |
| Done | `check_circle` | Folded, unfolded | `arrow_right`, `arrow_drop_down` |
| New task | `edit_square` | Open externally | `open_in_new` |
| Zoom in | `add` | Go to the agent that made it | `arrow_outward` |
| Search | `search` | Flow | `account_tree` |
| Inbox | `inbox` | Changes | `difference` |
| Settings | `settings` | Terminal | `terminal` |
| Left panel | `left_panel_close` | Editor | `code` |
| Right panel | `right_panel_close` | Artifacts | `draft` |
| Scheduled tasks | `schedule` | Attach a file | `attach_file` |
| Doctor | `monitor_heart` | Send | `arrow_upward` |
| Back | `arrow_back` | Zoom out | `remove` |
| Permissions | `verified_user` | Copy | `content_copy` |
| Fit | `fit_screen` | Zed, VS Code | their own marks |
| Close | `close` | Interrupt the turn | `stop` |
| Stop the task | `stop_circle` | Revoke a device | `link_off` |
| Delete | `delete` | Claude, Codex | their own marks (simple-icons 15.0.0, CC0) |
| Refresh the usage | `refresh` | Open at full size | `open_in_full` |
| Memory | `memory_alt` | Google Cloud | `cloud` |
| Jump to new, mark above | `arrow_upward` | Jump to new, mark below | `arrow_downward` |
| Open in the GitHub page | `arrow_outward` | Open on GitHub | the GitHub mark (simple-icons, CC0), in the text colour |
| Edit a queued message | `edit` | Preview Markdown | `visibility` |
| Processor | `memory` | Update Calin | `system_update_alt` |
| Disk | `hard_drive` | | |
