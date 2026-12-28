//! REST bodies. Every route lives under `/api/v1`.
//!
//! | Method | Path | Request | Response |
//! | --- | --- | --- | --- |
//! | GET | `/health` | | [`Health`], or [`PublicHealth`] when sign-in is required and absent |
//! | GET | `/system/memory` | | [`SystemMemory`]: memory of the server process and of the processes it started, and the processor and memory use of the machine (read at most every 5 s: macOS runs `ps`) |
//! | GET | `/gcloud` | | [`GcloudStatus`]: whether `gcloud` is installed and signed in (asked at most once a minute; the access token is never read) and the sign-in in progress |
//! | POST | `/gcloud/login` | [`StartGcloudLoginRequest`] | [`GcloudStatus`] after starting `gcloud auth login` (with `--no-launch-browser` when `remote`); a sign-in already waiting is kept; `409` when `gcloud` is not installed |
//! | POST | `/gcloud/login/code` | [`GcloudLoginCodeRequest`] | [`GcloudStatus`]; hands the code to the waiting sign-in; `400` for an empty, long or multi-word code, `409` when none waits for a code |
//! | DELETE | `/gcloud/login` | | [`GcloudStatus`]; stops a waiting sign-in, forgets a failed one |
//! | GET | `/me` | | [`Me`]; 401 when sign-in is required and absent |
//! | GET | `/auth/sessions` | | `Vec<AuthSessionInfo>`, the current one first |
//! | DELETE | `/auth/sessions/{id}` | | `204` |
//! | GET | `/tokens` | | `Vec<DeviceTokenInfo>`, newest first |
//! | POST | `/tokens` | [`CreateDeviceTokenRequest`] | `201` [`CreatedDeviceToken`] |
//! | DELETE | `/tokens/{id}` | | `204` |
//! | GET | `/push/key` | | [`PushKey`] |
//! | GET | `/push/subscriptions` | | `Vec<PushSubscriptionInfo>`, newest first |
//! | POST | `/push/subscriptions` | [`PushSubscriptionRequest`] | `201` [`PushSubscriptionInfo`] |
//! | DELETE | `/push/subscriptions/{id}` | | `204` |
//! | GET | `/push/preferences` | | [`PushPreferences`] |
//! | PUT | `/push/preferences` | [`PushPreferences`] | [`PushPreferences`] |
//! | POST | `/push/test` | | `202`; sends a test notification to the caller's devices |
//! | GET | `/settings` | | [`Settings`] |
//! | PUT | `/settings` | [`Settings`] | [`Settings`], as stored |
//! | GET | `/repos` | | `Vec<Repo>`: the home repo first, then by name |
//! | POST | `/repos` | [`RegisterRepoRequest`] | `201` [`Repo`] |
//! | POST | `/repos/refresh` | | `Vec<Repo>`, after re-reading the home repo and rescanning |
//! | POST | `/repos/{id}/clone` | | `202`; the repo reports `cloning` until it is `available` |
//! | DELETE | `/repos/{id}` | | `204`; removes the registry entry only |
//! | GET | `/folders?path=&hidden=` | | [`FolderListing`]; the user's home without `path` |
//! | POST | `/home/preview` | [`FolderRequest`] | [`HomeSetupPlan`]; writes nothing |
//! | POST | `/home/init` | [`FolderRequest`] | [`HomeSetup`]; the folder is then the home repo |
//! | POST | `/home/scan` | [`FolderRequest`] | [`FolderScan`] |
//! | POST | `/home/repos` | [`AddReposRequest`] | [`AddedRepos`] |
//! | GET | `/home/status` | | [`HomeStatus`] |
//! | POST | `/home/commit` | | [`HomeCommit`]: commits `.calin/repos.yaml` alone |
//! | GET | `/home/pull` | | [`HomePull`] |
//! | POST | `/home/pull` | | [`HomePull`] after pulling the home repo now (a pull already running is waited for); 409 without a home repo; in dry run a made-up `up_to_date`, no git |
//! | PUT | `/repos/{id}/commands` | [`RepoCommands`] | [`RepoCommandsSaved`]; writes the repo's `setup`, `checks` and `clean` to `repos.yaml`, keeping its comments; never commits; 409 for a repo it does not declare or an entry not written one key per line, 400 for a command that is not one line |
//! | GET | `/repos/{id}/branches` | | `Vec<String>`, by name: the branches of `origin` the clone has fetched; 409 without a clone or an `origin` |
//! | PUT | `/repos/{id}/default-branch` | [`DefaultBranchRequest`] | `Vec<Repo>`; the clone's own record of the default branch (`origin/HEAD`), never GitHub's; 404 for a branch `GET /repos/{id}/branches` does not list |
//! | POST | `/repos/{id}/default-branch/refresh` | | `Vec<Repo>` after asking `origin` for its default branch and fetching it, which replaces one set by hand; in dry run nothing is asked |
//! | GET | `/repo-sets` | | `Vec<RepoSet>`, in the home repo's order |
//! | GET | `/repo-proposals` | | `Vec<RepoProposal>`: commands agents proposed, oldest first |
//! | POST | `/repo-proposals/{id}/accept` | | [`RepoCommandsSaved`]; writes the proposal as `PUT /repos/{id}/commands` does, then forgets it; 404 once decided or replaced |
//! | DELETE | `/repo-proposals/{id}` | | `204`; forgets it, writes nothing |
//! | GET | `/repos/{id}/issues?state=&q=` | | `Vec<Issue>`, newest first, at most 50 |
//! | GET | `/repos/{id}/issues/{number}` | | [`IssueDetail`] |
//! | POST | `/confirmations` | [`ConfirmAction`] | `201` [`Confirmation`]; only for the web app's page |
//! | GET | `/browser` | | [`BrowserStatus`] |
//! | POST | `/browser/pair` | [`PairBrowserRequest`] | `201` [`BrowserKey`] and the browser cookie; `204` when already paired |
//! | POST | `/browser/codes` | | `201` [`PairingCode`] |
//! | GET | `/browsers` | | `Vec<PairedBrowserInfo>`, the current one first |
//! | DELETE | `/browsers/{id}` | | `204`; clears the cookie when the browser revoked itself |
//! | GET | `/usage?from=&to=&by=&repo=&runner=&model=&role=` | | [`Usage`]; each filter is a comma-separated list (OR inside one, AND between), `~` means none; `from=0` means since the first record |
//! | GET | `/usage/sessions/{id}?from=&to=&repo=&runner=&model=&role=` | | [`UsageSession`]: one task's roles and agents, same filters |
//! | GET | `/usage/limits?fresh=` | | `Vec<RunnerLimits>`; `fresh=true` asks every runner's CLI now and waits for the answers (a runner forced less than 10 s ago is left as it is) |
//! | GET | `/runners` | | `Vec<RunnerInfo>`, the default first |
//! | GET | `/roles/defaults` | | `Vec<Role>`: the roles a new install starts with; nothing is saved |
//! | GET | `/roles/{name}/prompt?as=lead\|child` | | [`RolePrompt`]: the whole system prompt an agent started in that saved role is given, before any repo is attached; `as` defaults to `lead`; 404 for a role the settings do not have |
//! | GET | `/catalog` | | `Vec<CatalogEntry>`: agents, skills and slash commands Claude Code finds in files, by kind then name, each with the absolute `path` of its file |
//! | GET | `/catalog/file?kind=&name=&source=` | | [`CatalogFile`]: the text of the one entry the catalog lists under that kind, name and source (never a path); 404 when it lists none, 400 for a bad name or a file that is not text; at most 512 KiB, then `truncated` |
//! | GET | `/automations` | | `Vec<Automation>`, by name |
//! | POST | `/automations` | [`AutomationRequest`] | `201` [`Automation`] |
//! | GET | `/automations/cron?expr=` | | [`CronPreview`] |
//! | GET | `/automations/{id}` | | [`Automation`] |
//! | PUT | `/automations/{id}` | [`AutomationRequest`] | [`Automation`] |
//! | DELETE | `/automations/{id}` | | `204` |
//! | POST | `/automations/{id}/run` | [`RunAutomationRequest`] | `201` [`AutomationRun`] |
//! | GET | `/automations/{id}/runs` | | `Vec<AutomationRun>`, newest first, at most 50 |
//! | GET | `/workflows` | | `Vec<WorkflowInfo>`: `quick` first, then by id |
//! | POST | `/workflows/check` | [`WorkflowCheckRequest`] | [`WorkflowCheck`] |
//! | GET | `/workflows/{id}/source` | | [`WorkflowSource`] |
//! | PUT | `/workflows/{id}` | [`SaveWorkflowRequest`] | [`SavedWorkflow`] |
//! | POST | `/attachments?name=` | the file's bytes | `201` [`Attachment`], staged |
//! | DELETE | `/attachments/{id}` | | `204`; forgets a staged upload |
//! | GET | `/worktrees` | | `Vec<WorktreeInfo>`, newest session first |
//! | POST | `/worktrees/remove` | [`RemoveWorktreesRequest`] | [`RemoveWorktreesResult`] |
//! | GET | `/worktrees/cleanup?task=` | | [`CleanupPlan`]: one task's tree with `task`, else everything no active task uses; changes nothing |
//! | POST | `/worktrees/cleanup` | [`CleanupRequest`] | [`CleanupResult`], one outcome per item |
//! | GET | `/links?session=&repo=&kind=&number=` | | `Vec<WorkLink>`, oldest first |
//! | GET | `/work/issues?repo=&state=&assignee=&fresh=` | | [`WorkIssues`]; `assignee=me` keeps the issues assigned to the signed-in user |
//! | GET | `/work/pull-requests?repo=&state=&fresh=` | | [`WorkPullRequests`] |
//! | GET | `/github/attachments/{id}` | | image bytes for a GitHub attachment UUID |
//! | GET | `/work/runs?repo=&fresh=` | | [`WorkRuns`] |
//! | GET | `/project` | | [`ProjectView`] |
//! | POST | `/project/items` | [`WorkRef`] | `204` |
//! | POST | `/project/items/{item_id}/status` | [`ProjectMoveRequest`] | `204` |
//! | GET | `/repos/{id}/pull-requests/{number}` | | [`PullRequestDetail`] |
//! | GET | `/repos/{id}/pull-requests/{number}/diff` | | [`PullRequestDiff`]: the changed files with their patches, capped (`truncated` says so); read only |
//! | POST | `/repos/{id}/issues/{number}/comments` | [`CommentRequest`] | `201` [`WorkComment`] |
//! | POST | `/repos/{id}/issues/{number}/state` | [`IssueStateRequest`] | `204` |
//! | POST | `/repos/{id}/pull-requests/{number}/comments` | [`CommentRequest`] | `201` [`WorkComment`] |
//! | POST | `/repos/{id}/pull-requests/{number}/ready` | | `204` |
//! | POST | `/repos/{id}/pull-requests/{number}/reviewers` | [`ReviewerRequest`] | `204` |
//! | POST | `/repos/{id}/pull-requests/{number}/merge` | [`MergeRequest`] | `204` |
//! | POST | `/repos/{id}/pull-requests/{number}/send-ci` | [`SendCiRequest`] | [`SentCi`] |
//! | POST | `/repos/{id}/pull-requests/{number}/sessions` | [`PullRequestSessionRequest`] | `201` [`SessionDetail`] |
//! | POST | `/repos/{id}/runs/{run_id}/rerun` | | `202`; the failed jobs run again |
//! | POST | `/repos/{id}/pull-requests/{number}/impact` | [`ImpactRequest`] | `201` [`SessionDetail`] |
//! | GET | `/sessions/{id}/report` | | [`ImpactReport`]; 404 unless the session writes one |
//! | GET | `/sessions/{id}/pull-requests` | | `Vec<WorkPullRequest>`: what the session and those it dispatched opened or are linked to, each once |
//! | GET | `/sessions` | | `Vec<Session>`, newest first |
//! | POST | `/sessions` | [`CreateSessionRequest`] | `201` [`SessionDetail`] |
//! | GET | `/sessions/{id}` | | [`SessionDetail`] |
//! | GET | `/sessions/{id}/conversation` | `?full=true` for all events | [`ConversationSnapshot`] (paired) |
//! | POST | `/sessions/{id}/messages` | [`SendMessageRequest`] | `202`, empty body after sending, or `200` [`IdleOffer`] before sending when `idle` is `check` |
//! | POST | `/sessions/{id}/inputs/{input_id}/withdraw` | | [`WithdrawnMessage`]; appends `input_withdrawn`; see "Messages" |
//! | POST | `/sessions/{id}/interrupt` | | `202`, empty body |
//! | POST | `/sessions/{id}/stop` | | `202`, empty body |
//! | POST | `/sessions/{id}/resume` | optional [`ResumeRequest`] | `202`, empty body |
//! | PUT | `/sessions/{id}/title` | [`RenameSessionRequest`] | `204`; appends `session_renamed` |
//! | POST | `/sessions/{id}/archive` | | `204`; 409 while its agent may still act |
//! | POST | `/sessions/{id}/unarchive` | | `204` |
//! | PUT | `/sessions/{id}/model` | [`SetModelRequest`] | `204` on success, `400` for an invalid name, `409` for an archived session |
//! | PUT | `/sessions/{id}/todo` | [`SetTodoRequest`] | `204` on success, `409` for a stale or agent item, an archived session or a blocked resume |
//! | PUT | `/sessions/{id}/effort` | [`SetEffortRequest`] | `204`; the lead's effort from its next message |
//! | PUT | `/sessions/{id}/auto-resume` | [`SetEnabledRequest`] | `204`; appends `auto_resume_changed` unless unchanged |
//! | PUT | `/sessions/{id}/advisor` | [`SetEnabledRequest`] | `204`; appends `advisor_changed` unless unchanged; applies from the lead's next start; 409 for a child session |
//! | POST | `/sessions/{id}/pin` | | `204`; appends `session_pinned` unless already pinned |
//! | POST | `/sessions/{id}/unpin` | | `204` |
//! | POST | `/sessions/{id}/permissions/{request_id}` | [`ResolvePermissionRequest`] | `202`, empty body |
//! | POST | `/sessions/{id}/questions/{question_id}` | [`AnswerQuestionRequest`] | `202`, empty body |
//! | GET | `/sessions/{id}/graph?at=` | | [`Graph`] of the session's whole tree |
//! | GET | `/sessions/{id}/team` | | `Vec<TeamMember>`: every session of the tree with its lead, the root first, then by creation |
//! | GET | `/sessions/{id}/timeline` | | [`Timeline`] of the session's whole tree |
//! | GET | `/sessions/{id}/workflow` | | [`WorkflowRun`]; 404 when the session runs no workflow |
//! | POST | `/sessions/{id}/repos` | [`AttachRepoRequest`] | `201` [`SessionRepo`] |
//! | POST | `/sessions/{id}/ship` | [`ShipRequest`] | `202`, empty body |
//! | POST | `/sessions/{id}/pull-requests/refresh` | | `202`, empty body |
//! | POST | `/sessions/{id}/links` | [`WorkRef`] | `201` [`WorkLink`] |
//! | DELETE | `/sessions/{id}/links?repo_id=&kind=&number=` | | `204` |
//! | GET | `/sessions/{id}/changes?targets=` | | `Vec<RepoChanges>`, one per attached repo. Optional JSON map of write session repo IDs to branch names. An unavailable comparison has a null base and no files. |
//! | GET | `/sessions/{id}/artifacts` | | `Vec<Artifact>`: what the session and those it dispatched produced, newest first |
//! | GET | `/sessions/{id}/artifacts/file?repo=&path=` | | the artifact's bytes, sandboxed; no `repo` means the session's work folder |
//! | GET | `/sessions/{id}/repos/{session_repo_id}/branches` | | `Vec<String>`, local and origin branches of a write repo, without fetching |
//! | GET | `/sessions/{id}/repos/{session_repo_id}/diff?path=&target=` | | [`FileDiff`], 409 if the optional comparison branch is unavailable |
//! | GET | `/sessions/{id}/repos/{session_repo_id}/tree?path=` | | `Vec<TreeEntry>`, one level |
//! | GET | `/sessions/{id}/repos/{session_repo_id}/file?path=` | | [`FileContent`]; a file over 5 MiB is `too_large`, without its text |
//! | PUT | `/sessions/{id}/repos/{session_repo_id}/file?path=` | [`WriteFileRequest`] | [`FileContent`]; a text over 5 MiB is a 400 |
//! | POST | `/sessions/{id}/repos/{session_repo_id}/worktree` | | `201` [`SessionRepo`]; recreates a deleted worktree |
//! | POST | `/sessions/{id}/repos/{session_repo_id}/setup` | | `204` once the repo's setup command ran again in its worktree, passed or not |
//! | GET | `/sessions/{id}/attachments/{attachment_id}` | | the file's bytes |
//! | DELETE | `/sessions/{id}/attachments/{attachment_id}` | | `204`; appends `attachments_deleted` |
//! | GET | `/sessions/{id}/terminals/ws` | WebSocket upgrade | see `terminal.rs` |
//! | GET | `/terminals/ws` | WebSocket upgrade | the home repo's terminal, owned by no session; `409` when no home repo is set (workspace spec, section 9) |
//! | GET | `/ws` | WebSocket upgrade | frames of `ClientMsg` / `ServerMsg` |
//! | POST | `/mcp/{token}` | JSON-RPC 2.0 | the tool endpoint agents call; see below |
//!
//! Three routes live outside `/api/v1`, because a browser navigates to them:
//! `GET /auth/login?next=` (redirects to the provider), `GET /auth/callback`
//! (finishes sign-in and redirects to `next`) and `POST /auth/logout`
//! (`204`). In local mode they answer 404.
//!
//! Errors are an [`ApiError`] with status 400 (invalid input), 404 (unknown
//! session, repo, request or path) or 409 (not possible in the current state).
//!
//! In the routes of a repo's issues, pull requests and runs, `{id}` is the
//! catalog id or the repo as GitHub names it, `owner/repo` (URL-encoded): a
//! merged pull request is in no open list, so the app knows it by that name
//! only. Answers and what is recorded name the catalog id.
//!
//! ## Semantics
//!
//! - **Messages** are accepted while the session is `running`, `review`,
//!   `waiting`, `failed` or `cancelled`. For the last two the lead agent is
//!   restarted and continues its conversation. A `done` session answers 409.
//!   During a turn of an agent whose runner takes input mid-turn (Claude
//!   Code, the mock) a message goes into that turn: the agent reads it at
//!   its next step, when its current tool call returns. Calin holds it
//!   until a tool call of the lead's own runs and writes it then: the CLI
//!   reads a message written while that call runs when it returns, and one
//!   written later only at the call after (recorded on Claude Code 2.1.333,
//!   `fixtures/claude/2.1.333/mid-turn-at-tool-use` and `-at-tool-result`).
//!   What is still held when the turn ends starts the next turn, in order.
//!   A message that has to wait (that next step, the turn of any other
//!   runner, the repos, a ship, a slot, a workflow node) is followed by an
//!   `input_queued` event saying what for (`written` once it is the
//!   agent's to read), and by `input_handed` once the agent has it.
//!   Reports, notes and answers are delivered the same way, so that none
//!   overtakes a message held before it.
//! - **Withdrawing a message** (`POST .../inputs/{input_id}/withdraw`)
//!   takes back a `user_message` that still waits in Calin, whatever for:
//!   it is never handed to the agent, `input_withdrawn` is appended (the
//!   `user_message` stays in the log), and the answer is the text as the
//!   user typed it with its files, staged again. It is decided by the
//!   session's driver, the one task that hands inputs, so a message is
//!   either handed or withdrawn, never both. A message that no driver holds
//!   any more and that was never handed (a restart, a stop or a failure
//!   dropped it) can be taken back too. 404 for an input that is not a
//!   `user_message` of the session; 409 once it was handed, written to the
//!   agent, or already withdrawn.
//! - **Interrupt** ends the current turn. What waits then starts the next
//!   turn at once; with nothing waiting the session goes to `review`. A turn
//!   that has not ended 15 s after the interrupt has its agent stopped and
//!   started again on its conversation. 409 unless the session is `running`
//!   or `waiting`.
//! - **Stop** ends the agent and sets `cancelled`. 409 once the session is
//!   `done`, `failed` or `cancelled`.
//! - **Permissions**: 404 for an unknown `request_id`, 409 when it was already answered.
//!   `allow_session` allows the request and, by policy, every later request
//!   of the same tool name in the session (and the ones of it that wait):
//!   the agent is told `allow` one call at a time. It never covers a file
//!   outside the session's repos, a path under `.git`, or a request to widen
//!   the agent's rights: those are asked again.
//! - **Settings** and **renaming** are paired-browser routes: the roles'
//!   instructions go into every new agent's system prompt, and a title is
//!   quoted into what other agents are handed.
//! - **Repo commands** (`PUT /repos/{id}/commands`, accepting or rejecting a
//!   proposal) are paired-browser routes: they set commands Calin runs in
//!   worktrees, and no agent or local process may accept a proposal an agent
//!   made. Listing proposals only needs a signed-in caller.
//! - **A repo's default branch**: setting and refreshing it are paired-browser
//!   routes, as new tasks start from it. Listing branches only needs a
//!   signed-in caller.
//! - **`path` query parameters** are relative to the repo root, use `/`, and
//!   must stay inside it: an absolute path, a `..` segment, or a symlink that
//!   leads outside is a 400. An empty or absent `path` on `tree` lists the root.
//!   `.git` is never listed, read or written.
//! - **Writing a file** to a `read` repo is a 409.
//! - **Settings**: `PUT` replaces the stored settings. `home_repo` must be the
//!   root of a git work tree and each scan root an existing directory (400).
//!   Changing them re-reads the home repo's `.calin/repos.yaml` and rescans.
//! - **The repo list** is the union of repos registered by hand and repos the
//!   home repo declares. A declared repo is matched to a local clone by its
//!   git URL, searched under the scan roots; with no match it is listed with
//!   `available: false`. The home repo itself is listed with `home: true`.
//!   A missing or invalid `repos.yaml` never fails a request: the list then
//!   holds only the hand-registered repos, and the home repo's `problem` says why.
//! - **Cloning** is only possible for a declared repo that is not available
//!   and has a `url` (409 otherwise). A declared repo cannot be deleted (409);
//!   it disappears when the home repo stops declaring it.
//! - **Attaching mid-session**: allowed while the session is `running`,
//!   `waiting` or `review`. 409 otherwise, when the repo is already attached,
//!   or when it is not available. The one repeat allowed is a repo attached
//!   `read`, other than the primary repo, attached again in `write` mode: its
//!   worktree takes the place of the read entry. The repo is ready when the
//!   response arrives,
//!   and a `repo_attached` event is appended (its `agent_id` is set when an
//!   agent asked for it through the tool endpoint, absent when the user did).
//!   The session's `attached_repos` includes it from then on, and a
//!   `session_upserted` frame says so at once.
//! - **The tool endpoint** speaks the Model Context Protocol over HTTP
//!   (JSON-RPC 2.0, one request per POST, JSON response). `{token}` identifies
//!   one agent of one session and is only ever given to that agent. It offers
//!   `list_repos` (every repo, with whether it is attached and available) and
//!   `attach_repo` (`name`, optional `mode` of `write` or `read`), which
//!   returns the path the agent can now work in. An unknown token is a 404.
//! - **Shipping** is accepted while the session is `review` or `shipping`
//!   (409 otherwise, and 409 with the reason when GitHub cannot be used: see
//!   `Health::github_problem`). It returns at once and works in the background,
//!   repo by repo, over every `write` repo that differs from its base:
//!   uncommitted work is committed on the session branch, the branch is pushed
//!   (never forced, and never when it is the repo's default branch), and a
//!   pull request against the repo's default branch is opened, or the open one
//!   for that branch is reused. Each step that happens is an event:
//!   `pull_request_opened` per repo, then `pull_request_updated` once every
//!   description links its sibling pull requests. A repo that fails gets an
//!   `error` event naming it and the others carry on. When at least one pull
//!   request exists the session becomes `shipping`. `live` and `read` repos
//!   are never committed to, pushed or shipped. Shipping again pushes new
//!   commits to the existing pull requests.
//! - **While `shipping`** the server watches each pull request and appends
//!   `pull_request_updated` when its state, checks or review change. When all
//!   of them are merged or closed the session becomes `done`. A message sent
//!   while `shipping` starts a turn as it does in `review`.
//! - **Dry run** never pushes and never calls GitHub: shipping records
//!   pull requests with made-up URLs under `https://example.invalid/`.
//! - **Subagents.** When an agent starts a subagent inside its own process,
//!   the session gets an `agent_spawned` for it (kind `subagent`, its
//!   `parent_agent_id` set, role from the subagent's type), every event the
//!   subagent produces carries its `agent_id`, and an `agent_status` closes it.
//! - **Child sessions.** An agent can dispatch a child session through the
//!   tool endpoint. The child is an ordinary session with `parent_session_id`
//!   and `root_session_id` set, the same runner and permission mode as its
//!   parent, and its own worktrees: for each repo it is given (a subset of the
//!   parent's `write` repos, all of them by default) a new branch starting at
//!   the parent's current commit in that repo. The brief is the child's
//!   prompt, recorded as a `dispatch` message: `message_sent` in the parent,
//!   `message_received` in the child. When the child comes to rest in
//!   `review`, `failed` or `cancelled`, its report (what it passed to the
//!   `report` tool, else its last text, with a line saying so when it was
//!   stopped or failed without reporting) goes back the same way as a
//!   `report` message and is delivered to the dispatching agent as its next
//!   input, with the child's branch names. A child stopped because its parent
//!   was stopped sends nothing.
//!   At most `Settings::max_children` children of one session run at a time
//!   (4 by default; a tool error beyond that). A child can dispatch only when
//!   its role may (`Role::can_dispatch`; by default only the lead role,
//!   `planner`), so a tree goes at most `Settings::max_depth` levels of
//!   children below the root (3 by default); a session at the last level and
//!   a child whose role may not cannot dispatch (tool errors). An agent that
//!   may dispatch is told its team in its system prompt: each role's
//!   description and hint, each runner with its models and current limits. A report goes to the
//!   session that dispatched the child, one level up. Stopping a session
//!   stops its running descendants, at every level. `cancel_child`
//!   (`session_id`) lets the agent that dispatched a child stop it while it
//!   is not settled, as the user would, then its running descendants; see
//!   `docs/specs/2026-12-15-lead-orchestration.md`, section 4. Children appear in
//!   `GET /sessions` like any session.
//! - **Compaction.** Only the root planner has `decide_compaction` for a
//!   suggestion on its own or a descendant's session. See
//!   `docs/specs/2026-12-15-context-compaction.md`.
//! - **Notes.** `send_message` on the tool endpoint sends a `note` to the
//!   parent session's agent, to the agent of any other session of the same
//!   tree (same root: a child, a sibling, the root) by id, or to the user.
//!   With `question: true` it is a `question` message to another agent (a
//!   400-like tool error for `user`). A message to an agent is delivered as
//!   its next input; a note to the user only appears in the transcript. A
//!   recipient outside the tree is a tool error that lists the tree's sessions.
//! - **Questions.** `ask_user` records `question_asked` and the session
//!   becomes `waiting`. The tool call returns at once, telling the agent to
//!   end its turn. The user's answer (`question_answered`) is delivered as the
//!   agent's next input. 404 for an unknown question, 409 once it is answered.
//!   A question still open when the session is stopped is closed as `expired`.
//! - **The tool endpoint** therefore also offers `dispatch` (`title`, `brief`,
//!   optional `repos`, optional `runner`, `model` and `effort`: the child's, else the
//!   parent's runner, and the parent's model only on the parent's runner; an
//!   unknown runner is a tool error), `send_message` (`to`: `parent`, `user` or the id
//!   of a session of the tree; `text`; optional `question`), `report` (`summary`) and `ask_user` (`question`,
//!   optional `options`).
//! - **Graph and timeline** cover the whole tree of the session asked for.
//!   `at` (Unix milliseconds) asks for the graph as it was at that moment:
//!   only what had happened by then, with each agent's and session's status
//!   as of then. Without `at` it is the present.
//! - **Workflows** come from `<home repo>/.calin/workflows/*.yaml`, plus the
//!   built-in `quick`. The file format, the node types and how a run moves a
//!   session are specified in `docs/specs/2026-11-27-workflows.md`; section 6
//!   of that document is part of this contract. A file that does not validate
//!   is listed with its `problem` and no `graph`, and naming it in
//!   `CreateSessionRequest::workflow` is a 400, as is an unknown id. A child
//!   session never runs a workflow of its own.
//! - **A gate** is a `question_asked` whose question has `gate: true` and the
//!   options `approve` and `reject`. Any other answer is a 400.
//! - **The queue**: at most `Settings::max_parallel` root sessions are
//!   `preparing` or `running` at a time. A new session beyond that stays
//!   `queued` and starts, oldest first, when a slot frees. A session that is
//!   `waiting`, `review`, `shipping` or settled holds no slot; one that leaves
//!   `review` or `waiting` to run again takes a slot or waits for one as
//!   `queued`. Stopping a queued session cancels it.
//! - **Sign-in** follows `docs/specs/2026-11-27-remote-access.md`, sections 1
//!   to 4, which are part of this contract. In public mode every route and
//!   both WebSocket endpoints answer 401 without a session cookie or a device
//!   token, except `GET /health`, the three `/auth` routes and the web app's
//!   static files. The tool endpoint answers only to requests that came
//!   straight from loopback with no forwarding header, in both modes. The
//!   session and token routes act on the caller's own identity only; an id
//!   that belongs to someone else is a 404. In local mode they are a 409.
//! - **Confirmed actions** follow section 7 of
//!   `docs/specs/2026-11-29-github-work.md`: the routes it lists need a
//!   single-use token in the `x-calin-confirm` header ([`CONFIRM_HEADER`]),
//!   bound to the action, from `POST /confirmations`; without one, or with
//!   one bound to something else, they are a 403. That route answers only a
//!   browser session (public mode) or a paired browser (local mode), and only
//!   with an `Origin`. `POST /browser/pair` and `/browser/codes` are a 409 in
//!   public mode; a wrong or missing code, or a browser that is not paired
//!   asking for a code, is a 403. `GET /browsers` and `DELETE /browsers/{id}`
//!   are paired-browser routes, a 409 in public mode; revoking needs the
//!   app's own `Origin` (403), an unknown id is a 404, and the only paired
//!   browser cannot be revoked (409; same spec, section 7.2).
//! - **Push** follows section 6 of the remote access spec, which is part of
//!   this contract. The routes exist in public mode only (409 in local mode).
//!   Subscribing with an endpoint that is already registered for the caller
//!   replaces it and returns the same `id`. An endpoint that is not `https`,
//!   or keys that do not decode to the right lengths, are a 400. Subscriptions
//!   and preferences belong to the caller's identity; another identity's id is
//!   a 404. A subscription the push service reports as gone is removed.
//! - **Usage, issues and automations** follow
//!   `docs/specs/2026-11-28-integrations.md`, which is part of this contract.
//!   An invalid `from`, `to` or `by` is a 400. Issues need a GitHub remote and
//!   a usable `gh` (409 with the reason otherwise); an unknown issue is a 404.
//!   An automation that does not validate (blank name, an invalid cron
//!   expression, an unknown repo or workflow, permission mode `ask`, a blank
//!   prompt, an unknown template placeholder) is a 400 that says which.
//!   `POST /automations/{id}/run` works whether or not the automation is
//!   enabled, and answers 409 when its previous session is still active.
//! - **Starting from an issue**: `CreateSessionRequest::issue` names it. The
//!   issue's repo is attached as the primary repo unless `repos` already
//!   lists it. An unknown repo or issue is a 400.
//! - **Starting from several issues**: `CreateSessionRequest::issues` names
//!   them, `issue` standing first when both are given, each issue once, at
//!   most [`MAX_FROM_ISSUES`] (a 400 beyond). The agent gets one section per
//!   issue, in order; the first issue is `Session::issue`, the others are
//!   `started_from` links. The first issue's repo is primary, the repos of
//!   the others are attached after it unless `repos` lists them. An issue
//!   that cannot be read is a 400 (or 409) that names it, and nothing starts.
//! - **Runners**: `GET /runners` lists the runners this server can start,
//!   the default first, each with whether its CLI is signed in and the
//!   models it lists. The answer is cached for a minute; a probe that fails
//!   keeps the runner's last models and says why in `problem`. In dry run
//!   only `mock` is listed.
//! - **Attachments** follow `docs/specs/2026-11-29-workspace.md`, section 1,
//!   which is part of this contract: what is accepted, the limits (413 for
//!   a file over the size limit, 400 for a message over its limits), the
//!   sanitised name and the headers the file is served with. An id that is
//!   not a ULID, or names no file, is a 404.
//! - **Worktree clean-up** follows `docs/specs/2026-11-29-workspace.md`,
//!   section 2, which is part of this contract. Removing never deletes a
//!   branch; only the confirmed clean-up does, and only a merged session
//!   branch ("Cleaning up merged work"): an unknown task in its plan is a
//!   404, and every item it cannot do is an outcome with its reason, never an
//!   error of the whole request. Recreating is a 404 for an unknown session
//!   repo, and a 409 when the repo has no worktree to recreate (not `write`,
//!   already there, or its branch is gone).
//! - **Editing workflows** follows `docs/specs/2026-11-29-workspace.md`,
//!   section 4, which is part of this contract. Reading or saving needs a home
//!   repo (409 otherwise); an id that cannot name a file, or `quick`, is a
//!   400, and so is saving a workflow that does not validate; an absent file
//!   is a 404. A save never pushes.
//! - **Links and GitHub work** follow `docs/specs/2026-11-29-github-work.md`,
//!   which is part of this contract. Linking an item that is already linked
//!   is a 409; an unknown repo or item is a 400. Only links that a
//!   `work_linked` event made can be removed (409 for the session's issue and
//!   the pull requests it opened); an unknown link is a 404.
//! - **Effort**: `CreateSessionRequest::effort`, else `Settings::default_efforts`
//!   for the runner, else the runner's own. `dispatch` takes an optional
//!   `effort` too (the parent's on the same runner). `PUT /sessions/{id}/effort`
//!   records `effort_changed` and applies from the lead's next message: a
//!   running agent is stopped between turns and started again on its own
//!   conversation with the new effort. 409 for an archived session.
//! - **Automatic resume** (integrations spec, section 1): `CreateSessionRequest::auto_resume`
//!   (absent = on) says whether a session that waits on a usage limit
//!   continues by itself once the limit has reset. `PUT /sessions/{id}/auto-resume`
//!   changes it in any state; `Session::auto_resume` absent means on. A child
//!   session takes its root's value when dispatched.
//! - **Advisor**: `CreateSessionRequest::advisor` (absent = off) says whether the
//!   lead of a root session may use the Claude Code advisor, a stronger model it
//!   can consult, which costs more. Off starts the CLI with
//!   `CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1`; on leaves it unset, so the user's own
//!   Claude Code settings decide. A child session never has it. `PUT
//!   /sessions/{id}/advisor` records `advisor_changed` and applies from the
//!   lead's next start, with no restart; it is a 409 for a child session.
//!   `Session::advisor` absent means off. Other runners ignore it.
//! - **Title.** `CreateSessionRequest::title`, else the title of its `issue`,
//!   else the first line of the prompt. `name_task` on the tool endpoint
//!   (`title`: one line of at most 60 characters) lets the lead of a root
//!   session replace that first line, once, with its summary of the request:
//!   `session_renamed` with the agent's id. A title the user gave or changed
//!   and an issue's title are kept; a child session's call is a tool error.
//! - **Steps.** `set_steps` on the tool endpoint (`steps`: the whole list,
//!   each `title`, `state` of `pending`, `running`, `done`, `failed` or
//!   `needs_user`, optional `detail` and `todos`) records `steps_set` in a root session;
//!   a child session's call is a tool error, as are more than 50 steps, a
//!   title that is blank, longer than 200 characters or listed twice, a
//!   detail longer than 2000, and a list whose steps are all `done` while a
//!   session below the root is not settled (the error names each one). `SessionDetail::steps` serves the newest list
//!   with each step's start, finish and time spent, kept per title.
//!   Only the user sets a manual item's `done`, kept by step title and item id.
//!   Checking the last blocking item of a `needs_user` step records
//!   `todo_changed` with `resumed` true and returns the step to `running`.
//! - **Roles** come from `Settings::roles` (four are seeded when it is
//!   absent). A new session's lead takes `CreateSessionRequest::role`, else
//!   `planner` when that role exists; `dispatch` takes an optional `role`.
//!   The role's runner, model and effort fill in what the request does not
//!   name (its model and effort only on its own runner), and its
//!   instructions are added to the agent's system prompt. An unknown role
//!   is a 400, or a tool error that lists the roles. A role's `agent` names
//!   a Claude Code agent (`GET /catalog`): a lead or child started in the
//!   role on Claude runs as that agent (`claude --agent`). A role that
//!   names an agent the catalog no longer lists is a 400 for a session on
//!   Claude; on another runner the agent is ignored.
//! - **Catalog**: `GET /catalog` reads only the name and description from
//!   the front matter of Claude Code's agent, skill and command files, in
//!   `~/.claude` (or `CLAUDE_CONFIG_DIR`), the home repo's `.claude` and
//!   installed plugins. A file that is too large, malformed or reached
//!   through a link that leaves those folders is left out. A project entry
//!   hides a user entry of the same kind and name. `GET /catalog/file` reads
//!   the whole file of one entry, found by that same listing (same folders,
//!   same link rule, same name check), and is `SignedIn` like the session
//!   file reads.
//! - **Resume** runs the turn a session holds because its lead's plan
//!   allowance ran out (`waiting` with the reason `limit`; integrations
//!   spec, section 1). 409 unless the session waits on it. With a
//!   [`ResumeRequest`] that names a runner it also goes on after a failure
//!   or a stop: another runner gets a new lead handed a summary, the same
//!   runner keeps its conversation; 409 in any other state or for a runner
//!   this server does not have.
//! - **Renaming**: a title that is blank, not one line or longer than 200
//!   characters is a 400.
//! - **Registering a repo**: the path must be the root of a git work tree
//!   (400 otherwise); a name already in use is a 409. A repo attached to a
//!   session that is not `done`, `failed` or `cancelled` cannot be deleted (409).

use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::{
    Agent, AttachRepoRequest, Attachment, Effort, Event, FromIssue, PermissionMode, PullRequest,
    Session, SessionRepo, TaskStep, WorkLink,
};

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct Health {
    /// Always `calin`.
    pub name: String,
    pub version: String,
    /// True when every agent runs on the mock runner (`CALIN_DRY_RUN=1`).
    pub dry_run: bool,
    /// Runner ids this server can start, the default one first.
    pub runners: Vec<String>,
    /// Why pull requests cannot be opened from this server (the `gh` CLI is
    /// missing or not signed in), or absent when they can.
    #[serde(default)]
    pub github_problem: Option<String>,
    /// Why a task's advisor option has no effect (the server's own
    /// environment turns the advisor off for every agent), or absent when it
    /// has one.
    #[serde(default)]
    pub advisor_problem: Option<String>,
    /// Private network mode: the origins other devices reach this server
    /// on, and whether it listens on each address. Absent in the other modes
    /// (private network spec, section 8).
    #[serde(default)]
    pub private_network: Option<PrivateNetworkStatus>,
}

/// The memory Calin uses, and the processor and memory use of the machine it
/// runs on, as the operating system counts them (`GET /system/memory`).
///
/// The memory of a process is its proportional share on Linux (a page that
/// several processes share is split between them), else its resident memory.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct SystemMemory {
    /// Memory of the `calin` process, in bytes.
    #[ts(type = "number")]
    pub server_bytes: u64,
    /// Memory of every process Calin started and that still runs (agent
    /// CLIs, terminals, git), children and grandchildren; absent when the
    /// system could not list them.
    #[serde(default)]
    #[ts(type = "number | null")]
    pub children_bytes: Option<u64>,
    /// How many processes `children_bytes` adds up.
    #[serde(default)]
    pub children_count: Option<u32>,
    /// Memory in use on the whole machine, by Calin and everything else;
    /// caches the system can take back are not counted.
    #[serde(default)]
    #[ts(type = "number | null")]
    pub machine_used_bytes: Option<u64>,
    /// Memory the machine has.
    #[serde(default)]
    #[ts(type = "number | null")]
    pub machine_total_bytes: Option<u64>,
    /// How busy the machine's cores are, all together, from 0 to 100.
    #[serde(default)]
    pub cpu_percent: Option<u8>,
}

/// What `Health` says of private network mode.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct PrivateNetworkStatus {
    /// The trusted private origins, as configured: what a pairing link may use.
    pub origins: Vec<String>,
    /// Each address the server listens on for them.
    pub listeners: Vec<PrivateListener>,
}

/// One address of private network mode.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct PrivateListener {
    /// `100.64.0.5:4680`, `[fd7a:115c:a1e0::5]:4680`.
    pub address: String,
    /// False while the address is on no interface of this machine (the
    /// tailnet is not up yet): the server keeps trying.
    pub listening: bool,
}

/// How many issues one session can start from.
pub const MAX_FROM_ISSUES: usize = 10;

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct CreateSessionRequest {
    /// What the agent should do. Must not be blank, unless `issue` or
    /// `issues` is given: then it is optional extra instructions, and a
    /// blank one becomes "Work on issue #<number>: <title>" (for several:
    /// "Work on issues #<number>: <title>, #<number>: <title>").
    pub prompt: String,
    /// Shown in lists. When absent: the title of `issue`, else the first
    /// line of the prompt.
    #[serde(default)]
    #[ts(optional)]
    pub title: Option<String>,
    /// Runner id. The server's default runner when absent.
    #[serde(default)]
    #[ts(optional)]
    pub runner: Option<String>,
    /// Model name passed to the runner. The runner's own default when absent.
    #[serde(default)]
    #[ts(optional)]
    pub model: Option<String>,
    /// The lead's effort. The settings' default for the runner when
    /// absent, else the runner's own.
    #[serde(default)]
    #[ts(optional)]
    pub effort: Option<Effort>,
    /// Whether the session continues by itself when a usage limit it waits
    /// on has reset. On when absent.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub auto_resume: Option<bool>,
    /// Whether the lead agent of this task may use its advisor, where its
    /// runner has one. Off when absent. Ignored for a child session.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub advisor: Option<bool>,
    /// The lead's role, from `Settings::roles`: its runner, model, effort
    /// and instructions are the defaults that `runner`, `model` and
    /// `effort` override. `planner` when absent and that role exists; an
    /// unknown name is a 400.
    #[serde(default)]
    #[ts(optional)]
    pub role: Option<String>,
    /// The settings' `default_permission_mode` when absent (`autonomous`
    /// unless changed).
    #[serde(default)]
    #[ts(optional)]
    pub permission_mode: Option<PermissionMode>,
    /// Workflow id. The built-in `quick` when absent.
    #[serde(default)]
    #[ts(optional)]
    pub workflow: Option<String>,
    /// Start from this GitHub issue: its text is given to the agent and its
    /// pull request will close it.
    #[serde(default)]
    #[ts(optional)]
    pub issue: Option<FromIssue>,
    /// Start from these GitHub issues, in order, at most [`MAX_FROM_ISSUES`]
    /// (more is a 400). `issue`, when given, counts as the first of them;
    /// an issue named twice counts once. Each one's text is given to the
    /// agent, in this order. `Session::issue` is the first; the others are
    /// `started_from` links.
    #[serde(default)]
    #[ts(optional, as = "Option<Vec<FromIssue>>")]
    pub issues: Vec<FromIssue>,
    /// Repos to attach, in order. The first one is the primary repo: the
    /// agent's working directory. With none, the agent works in an empty
    /// folder inside the session's own directory.
    #[serde(default)]
    pub repos: Vec<AttachRepoRequest>,
    /// Ids of staged uploads to send with the prompt (workspace spec,
    /// section 1). An unknown id is a 400.
    #[serde(default)]
    #[ts(optional, as = "Option<Vec<String>>")]
    pub attachments: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub task_preferences: Option<crate::TaskPreferences>,
}

/// `PUT /sessions/{id}/title`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct RenameSessionRequest {
    /// One line, not blank, at most 200 characters.
    pub title: String,
}

/// `POST /sessions/{id}/resume`, whose body is optional: without a runner
/// it runs the turn held for a usage limit.
#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq)]
#[ts(export)]
pub struct ResumeRequest {
    /// Go on with a new lead on this runner, handed a summary, in the same
    /// worktrees; the same runner keeps its conversation.
    #[serde(default)]
    #[ts(optional)]
    pub runner: Option<String>,
    #[serde(default)]
    #[ts(optional)]
    pub model: Option<String>,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct SetTodoRequest {
    pub step: String,
    pub id: String,
    pub done: bool,
}

/// The lead's model from its next turn. Send null for the runner's default.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct SetModelRequest {
    #[serde(deserialize_with = "Option::deserialize")]
    pub model: Option<String>,
}

/// `PUT /sessions/{id}/effort`: the lead's effort from its next message.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct SetEffortRequest {
    /// Absent goes back to the runner's own default.
    #[serde(default)]
    pub effort: Option<Effort>,
}

/// `PUT /sessions/{id}/auto-resume` and `PUT /sessions/{id}/advisor`: a
/// per-task option turned on or off.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct SetEnabledRequest {
    pub enabled: bool,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct SendMessageRequest {
    /// Must not be blank, unless `attachments` names at least one file.
    pub text: String,
    /// Ids of staged uploads to send with the text (workspace spec,
    /// section 1). An unknown id is a 400.
    #[serde(default)]
    #[ts(optional, as = "Option<Vec<String>>")]
    pub attachments: Vec<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[ts(optional)]
    pub idle: Option<IdleChoice>,
}

#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum IdleChoice {
    Check,
    Resume(#[ts(type = "number")] u64),
    Fresh(#[ts(type = "number")] u64),
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct IdleOffer {
    #[ts(type = "number")]
    pub after_seq: u64,
}

/// `POST /sessions/{id}/inputs/{input_id}/withdraw`: the message as the user
/// sent it, for the message box.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct WithdrawnMessage {
    /// What the user typed, without what Calin adds for the agent.
    pub text: String,
    /// Its files, staged again: their ids go in the next
    /// [`SendMessageRequest`]. A file deleted since is left out.
    pub attachments: Vec<Attachment>,
}

/// Original events in order, possibly with gaps. Subscribe after `head_seq`
/// even if the last retained event is earlier. When `has_older` is true,
/// `full=true` also returns earlier transcript rows. Events before `recent_from`
/// supply context outside the continuous transcript. Both views count all
/// `user_message` and `question_asked` events through `head_seq`.
#[derive(Serialize, Deserialize, TS, Clone, Debug, Default, PartialEq)]
#[ts(export)]
pub struct ConversationSnapshot {
    #[ts(type = "number")]
    pub head_seq: u64,
    #[ts(type = "number")]
    pub recent_from: u64,
    pub events: Vec<Event>,
    pub has_older: bool,
    #[ts(type = "number")]
    pub prompts: u64,
    #[ts(type = "number")]
    pub questions: u64,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct SessionDetail {
    pub session: Session,
    pub agents: Vec<Agent>,
    /// The session's repo set, the primary repo first.
    #[serde(default)]
    pub repos: Vec<SessionRepo>,
    /// The session's pull requests, in the order of `repos`.
    #[serde(default)]
    pub pull_requests: Vec<PullRequest>,
    /// The issues and pull requests the session is linked to, oldest link first.
    #[serde(default)]
    pub links: Vec<WorkLink>,
    /// The task's steps as its lead last declared them, with their times.
    /// Only a root session has them.
    #[serde(default)]
    #[ts(optional, as = "Option<Vec<TaskStep>>")]
    pub steps: Vec<TaskStep>,
}

#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq)]
#[ts(export)]
pub struct ApiError {
    pub error: String,
}
