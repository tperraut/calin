import type { AnswerQuestionRequest } from "../gen/AnswerQuestionRequest";
import type { ApiError } from "../gen/ApiError";
import type { ApplyUpdateRequest } from "../gen/ApplyUpdateRequest";
import type { Artifact } from "../gen/Artifact";
import type { AttachRepoRequest } from "../gen/AttachRepoRequest";
import type { Attachment } from "../gen/Attachment";
import type { AuthSessionInfo } from "../gen/AuthSessionInfo";
import type { Automation } from "../gen/Automation";
import type { AutomationRequest } from "../gen/AutomationRequest";
import type { AutomationRun } from "../gen/AutomationRun";
import type { BrowserKey } from "../gen/BrowserKey";
import type { BrowserStatus } from "../gen/BrowserStatus";
import type { CatalogEntry } from "../gen/CatalogEntry";
import type { CatalogFile } from "../gen/CatalogFile";
import type { CleanupPlan } from "../gen/CleanupPlan";
import type { CleanupRequest } from "../gen/CleanupRequest";
import type { CleanupResult } from "../gen/CleanupResult";
import type { ConfirmAction } from "../gen/ConfirmAction";
import type { Confirmation } from "../gen/Confirmation";
import type { ConversationSnapshot } from "../gen/ConversationSnapshot";
import type { CreateDeviceTokenRequest } from "../gen/CreateDeviceTokenRequest";
import type { CreatedDeviceToken } from "../gen/CreatedDeviceToken";
import type { CreateSessionRequest } from "../gen/CreateSessionRequest";
import type { CronPreview } from "../gen/CronPreview";
import type { DeviceTokenInfo } from "../gen/DeviceTokenInfo";
import type { FileContent } from "../gen/FileContent";
import type { FileDiff } from "../gen/FileDiff";
import type { Effort } from "../gen/Effort";
import type { GcloudLoginCodeRequest } from "../gen/GcloudLoginCodeRequest";
import type { GcloudStatus } from "../gen/GcloudStatus";
import type { Graph } from "../gen/Graph";
import type { Health } from "../gen/Health";
import type { Issue } from "../gen/Issue";
import type { IssueDetail } from "../gen/IssueDetail";
import type { IssueState } from "../gen/IssueState";
import type { Me } from "../gen/Me";
import type { PairedBrowserInfo } from "../gen/PairedBrowserInfo";
import type { PairingCode } from "../gen/PairingCode";
import type { PromptFor } from "../gen/PromptFor";
import type { PublicHealth } from "../gen/PublicHealth";
import type { PullRequestDetail } from "../gen/PullRequestDetail";
import type { PullRequestDiff } from "../gen/PullRequestDiff";
import type { PushKey } from "../gen/PushKey";
import type { PushPreferences } from "../gen/PushPreferences";
import type { PushSubscriptionInfo } from "../gen/PushSubscriptionInfo";
import type { PushSubscriptionRequest } from "../gen/PushSubscriptionRequest";
import type { StartGcloudLoginRequest } from "../gen/StartGcloudLoginRequest";
import type { SystemMemory } from "../gen/SystemMemory";
import type { RegisterRepoRequest } from "../gen/RegisterRepoRequest";
import type { RemoveWorktreesRequest } from "../gen/RemoveWorktreesRequest";
import type { RemoveWorktreesResult } from "../gen/RemoveWorktreesResult";
import type { Repo } from "../gen/Repo";
import type { RepoChanges } from "../gen/RepoChanges";
import type { DefaultBranchRequest } from "../gen/DefaultBranchRequest";
import type { RepoSettings } from "../gen/RepoSettings";
import type { RepoSettingsSaved } from "../gen/RepoSettingsSaved";
import type { RepoProposal } from "../gen/RepoProposal";
import type { RepoSet } from "../gen/RepoSet";
import type { ResolvePermissionRequest } from "../gen/ResolvePermissionRequest";
import type { Role } from "../gen/Role";
import type { RolePrompt } from "../gen/RolePrompt";
import type { ResumeRequest } from "../gen/ResumeRequest";
import type { RunAutomationRequest } from "../gen/RunAutomationRequest";
import type { RunnerInfo } from "../gen/RunnerInfo";
import type { RunnerLimits } from "../gen/RunnerLimits";
import type { SendMessageRequest } from "../gen/SendMessageRequest";
import type { IdleOffer } from "../gen/IdleOffer";
import type { SetModelRequest } from "../gen/SetModelRequest";
import type { SetTodoRequest } from "../gen/SetTodoRequest";
import type { Session } from "../gen/Session";
import type { SessionDetail } from "../gen/SessionDetail";
import type { SessionRepo } from "../gen/SessionRepo";
import type { Settings } from "../gen/Settings";
import type { TeamMember } from "../gen/TeamMember";
import type { Timeline } from "../gen/Timeline";
import type { TreeEntry } from "../gen/TreeEntry";
import type { UpdateStatus } from "../gen/UpdateStatus";
import type { Usage } from "../gen/Usage";
import type { UsageBy } from "../gen/UsageBy";
import type { UsageSession } from "../gen/UsageSession";
import type { SavedWorkflow } from "../gen/SavedWorkflow";
import type { SaveWorkflowRequest } from "../gen/SaveWorkflowRequest";
import type { WorkflowCheck } from "../gen/WorkflowCheck";
import type { WorkflowCheckRequest } from "../gen/WorkflowCheckRequest";
import type { CommentRequest } from "../gen/CommentRequest";
import type { IssueStateRequest } from "../gen/IssueStateRequest";
import type { MergeRequest } from "../gen/MergeRequest";
import type { PullRequestSessionRequest } from "../gen/PullRequestSessionRequest";
import type { ReviewerRequest } from "../gen/ReviewerRequest";
import type { SendCiRequest } from "../gen/SendCiRequest";
import type { SentCi } from "../gen/SentCi";
import type { WorkComment } from "../gen/WorkComment";
import type { ImpactReport } from "../gen/ImpactReport";
import type { ImpactRequest } from "../gen/ImpactRequest";
import type { ProjectMoveRequest } from "../gen/ProjectMoveRequest";
import type { ProjectView } from "../gen/ProjectView";
import type { WorkflowInfo } from "../gen/WorkflowInfo";
import type { WorkflowSource } from "../gen/WorkflowSource";
import type { WithdrawnMessage } from "../gen/WithdrawnMessage";
import type { WorkIssues } from "../gen/WorkIssues";
import type { WorkPullRequest } from "../gen/WorkPullRequest";
import type { WorkPullRequests } from "../gen/WorkPullRequests";
import type { WorkRuns } from "../gen/WorkRuns";
import type { WorkKind } from "../gen/WorkKind";
import type { WorkLink } from "../gen/WorkLink";
import type { WorkRef } from "../gen/WorkRef";
import type { WorkflowRun } from "../gen/WorkflowRun";
import type { WorktreeInfo } from "../gen/WorktreeInfo";
import type { WriteFileRequest } from "../gen/WriteFileRequest";
import type { AddedRepos } from "../gen/AddedRepos";
import type { AddReposRequest } from "../gen/AddReposRequest";
import type { FolderListing } from "../gen/FolderListing";
import type { FolderScan } from "../gen/FolderScan";
import type { HomeCommit } from "../gen/HomeCommit";
import type { HomeSetup } from "../gen/HomeSetup";
import type { HomeSetupPlan } from "../gen/HomeSetupPlan";
import type { HomePull } from "../gen/HomePull";
import type { HomeStatus } from "../gen/HomeStatus";
import { forgetBrowserKey, loadBrowserKey, saveBrowserKey } from "../storage";

/** Mount point of every route in `server/internal/proto/api.go`. */
export const API_BASE = "/api/v1";

/** Where a browser goes to sign in, outside `/api/v1` (proto/api.go). */
export const AUTH_LOGIN_PATH = "/auth/login";
const AUTH_LOGOUT_PATH = "/auth/logout";

/**
 * A failed request. `status` is 0 when no response arrived. `fromServer` is
 * true only when the body was an `ApiError`, so `message` is the server's own.
 */
export class HttpError extends Error {
  readonly status: number;
  readonly fromServer: boolean;

  constructor(status: number, message: string, fromServer: boolean) {
    super(message);
    this.name = "HttpError";
    this.status = status;
    this.fromServer = fromServer;
  }

  /** A proxy or network failure rather than an answer from Calin. */
  get unreachable(): boolean {
    return !this.fromServer && (this.status === 0 || this.status >= 500);
  }
}

export const UNREACHABLE_MESSAGE = "Cannot reach the server";

/** What `GET /repos/{id}/issues` is asked for; the server's defaults apply to what is absent. */
export type IssueQuery = { state?: IssueState; q?: string };

/** What the `/work` lists are asked for: one repo or every one, and a state the list knows. */
export type WorkQuery = { repo?: string; state?: string; assignee?: "me"; fresh?: boolean };

/** What `GET /links` is asked for; every field that is set must match. */
export type LinkQuery = {
  session?: string;
  repo?: string;
  kind?: WorkKind;
  number?: number;
  branch?: string;
};

/** The filters of a usage query: values of one are alternatives, `~` stands for none. */
export type UsageFilters = {
  repo?: readonly string[];
  runner?: readonly string[];
  model?: readonly string[];
  role?: readonly string[];
};

/** What `GET /usage` is asked for, in Unix milliseconds; the server's defaults apply to what is absent. `from: 0` is "since the first record". */
export type UsageQuery = { from?: number; to?: number; by?: UsageBy } & UsageFilters;

export type FetchLike = (input: string, init?: RequestInit) => Promise<Response>;

export interface Api {
  /**
   * Who is calling and in which mode. Rejects with a 401 `HttpError` when
   * sign-in is required and absent.
   */
  me(): Promise<Me>;
  /** Ends this browser's session (`POST /auth/logout`, outside `/api/v1`). */
  logout(): Promise<void>;
  /**
   * Calls `listener` whenever any request is answered 401: the one place a
   * missing or ended sign-in is noticed. Returns the function that stops it.
   */
  onUnauthorized(listener: () => void): () => void;
  /**
   * The server's description. A reduced `PublicHealth` means the caller is not
   * signed in: it is reported to `onUnauthorized` and rejected as a 401.
   */
  health(): Promise<Health>;
  /** The signed-in identity's browser sessions, the current one first. 409 in local mode. */
  listAuthSessions(): Promise<AuthSessionInfo[]>;
  /** 404 when it is already gone. */
  revokeAuthSession(id: string): Promise<void>;
  /** The signed-in identity's device tokens, newest first. 409 in local mode. */
  listDeviceTokens(): Promise<DeviceTokenInfo[]>;
  /** The answer carries the secret, which the server never shows again. */
  createDeviceToken(body: CreateDeviceTokenRequest): Promise<CreatedDeviceToken>;
  revokeDeviceToken(id: string): Promise<void>;
  /** The server's VAPID public key. The push routes are a 409 in local mode. */
  getPushKey(): Promise<PushKey>;
  /** The devices notified for the signed-in identity, newest first. */
  listPushSubscriptions(): Promise<PushSubscriptionInfo[]>;
  /** An endpoint already registered for the caller is replaced and keeps its `id`. */
  createPushSubscription(body: PushSubscriptionRequest): Promise<PushSubscriptionInfo>;
  deletePushSubscription(id: string): Promise<void>;
  getPushPreferences(): Promise<PushPreferences>;
  putPushPreferences(body: PushPreferences): Promise<PushPreferences>;
  /** Accepted at once; the notification follows through the push service. */
  sendTestPush(): Promise<void>;
  getSettings(): Promise<Settings>;
  /** Replaces the stored settings; answers with them as stored. 400 names what is wrong. */
  putSettings(body: Settings): Promise<Settings>;
  /** The sub-folders of `path` on the server's machine, or of the user's home (workspace spec, section 6). */
  listFolders(path: string | undefined, hidden: boolean): Promise<FolderListing>;
  /** What setting up a home repo in `path` would write; writes nothing. */
  previewHome(path: string): Promise<HomeSetupPlan>;
  /** Scaffolds the home repo, never overwriting, never committing, then saves it in the settings. */
  setUpHome(path: string): Promise<HomeSetup>;
  /** The git clones directly under `path`, and which the home repo declares. */
  scanFolder(path: string): Promise<FolderScan>;
  /** Adds clones to the home repo's `repos.yaml` and the folder to the scan roots; never commits. */
  addRepos(body: AddReposRequest): Promise<AddedRepos>;
  homeStatus(): Promise<HomeStatus>;
  /** When the home repo was last pulled, what it is on and how the last pull ended (workspace spec, section 8). */
  homePull(): Promise<HomePull>;
  /** Pulls the home repo now, waiting for a pull that runs; answers with the status after it. A paired browser only. */
  pullHome(): Promise<HomePull>;
  /** Commits `.calin/repos.yaml` alone, as `chore(home): add repos`: a confirmed action. */
  commitHomeRepos(): Promise<HomeCommit>;
  /** Hand-registered repos and those the home repo declares: the home repo first, then by name. */
  listRepos(): Promise<Repo[]>;
  registerRepo(body: RegisterRepoRequest): Promise<Repo>;
  /** Re-reads the home repo's list and rescans; answers with the new repo list. */
  refreshRepos(): Promise<Repo[]>;
  /** Starts cloning a declared repo; it reports `cloning` until it is `available`. */
  cloneRepo(id: string): Promise<void>;
  /** Removes the registry entry only; the clone on disk is untouched. 409 for a declared repo. */
  removeRepo(id: string): Promise<void>;
  /** The home repo's named groups of repos, in its order. */
  listRepoSets(): Promise<RepoSet[]>;
  /** Writes a declared repo's branches, setup, checks and clean to `repos.yaml`, keeping its comments; never commits. A paired browser only. */
  setRepoSettings(id: string, body: RepoSettings): Promise<RepoSettingsSaved>;
  /** The branches a repo's default can be set to: those of `origin` its clone has fetched. */
  listRepoBranches(id: string): Promise<string[]>;
  /** Sets the default branch in Calin's clone, never on GitHub, until the next refresh; answers with the repo list. 409 when `repos.yaml` declares it. A paired browser only. */
  setDefaultBranch(id: string, branch: string): Promise<Repo[]>;
  /** Takes the default branch GitHub has now, over one set by hand; answers with the repo list. 409 when `repos.yaml` declares it. A paired browser only. */
  refreshDefaultBranch(id: string): Promise<Repo[]>;
  /** Commands agents proposed for repos, oldest first. */
  listRepoProposals(): Promise<RepoProposal[]>;
  /** Writes a proposal to `repos.yaml` and forgets it; 404 once decided or replaced. A paired browser only. */
  acceptRepoProposal(id: string): Promise<RepoSettingsSaved>;
  /** Forgets a proposal, writing nothing. A paired browser only. */
  rejectRepoProposal(id: string): Promise<void>;
  /**
   * A repo's GitHub issues, newest first, at most 50. 409 with the reason when
   * the repo has no GitHub remote or `gh` cannot be used.
   */
  listIssues(repoId: string, query?: IssueQuery): Promise<Issue[]>;
  /** One issue with its Markdown body; 404 for an unknown one. */
  getIssue(repoId: string, number: number): Promise<IssueDetail>;
  /** Totals and one breakdown over a range (integrations spec, section 1). 400 for an invalid query. */
  getUsage(query?: UsageQuery): Promise<Usage>;
  /** One task's use by role and agent in the same range and filters; 404 for a session that is not a root. */
  getUsageSession(id: string, query?: UsageQuery): Promise<UsageSession>;
  /**
   * The newest limit windows each runner reported; none after a restart until an agent runs.
   * `fresh` asks every runner's CLI now and waits for the answers (the refresh button).
   */
  getUsageLimits(options?: { fresh?: boolean }): Promise<RunnerLimits[]>;
  /** The memory the server process uses, and the processes it started; the server reuses a read for 5 s. */
  getSystemMemory(): Promise<SystemMemory>;
  /** The version that runs, the one it can be updated to, and where an update stands. */
  getUpdate(): Promise<UpdateStatus>;
  /** Looks for a new version now: `check_error` says why it could not. 409 for a build that never looks. */
  checkForUpdate(): Promise<UpdateStatus>;
  /** Replaces the running Calin by `version`, the one on offer: a confirmed action. Answers as it starts. */
  applyUpdate(version: string): Promise<void>;
  /** Whether `gcloud` is installed and signed in on the server, and the sign-in in progress; the server asks `gcloud` at most once a minute. */
  getGcloud(): Promise<GcloudStatus>;
  /** Starts `gcloud auth login` (`remote`: the browser is not on the server's machine); 409 when `gcloud` is not installed. A sign-in already waiting is kept. */
  startGcloudLogin(body: StartGcloudLoginRequest): Promise<GcloudStatus>;
  /** Hands the verification code to the waiting sign-in; 400 for a code that is not one word, 409 when none waits for a code. */
  sendGcloudLoginCode(body: GcloudLoginCodeRequest): Promise<GcloudStatus>;
  /** Stops a waiting sign-in, or forgets a failed one. */
  cancelGcloudLogin(): Promise<GcloudStatus>;
  /** The runners and the models their CLIs list, the default first; cached a minute by the server. */
  listRunners(): Promise<RunnerInfo[]>;
  /** The roles a new install starts with, for the settings' "Restore"; nothing is saved. */
  listDefaultRoles(): Promise<Role[]>;
  /**
   * The whole system prompt an agent started in a saved role is given, as the lead of a task or
   * as a child, before any repo is attached: what the settings show as "What this role is told".
   */
  readRolePrompt(name: string, as: PromptFor): Promise<RolePrompt>;
  /**
   * The agents, skills and slash commands Claude Code finds in files (name, description, source),
   * agents first, then skills, then commands, each by name. Read only; the chat's `/` list and
   * the role settings both read it.
   */
  listCatalog(): Promise<CatalogEntry[]>;
  /**
   * The text of one catalog entry's file, addressed as the catalog lists it (never by a path):
   * 404 when it lists none, 400 when the file is not text; a file over 512 KiB comes cut.
   */
  readCatalogFile(
    kind: CatalogEntry["kind"],
    name: string,
    source: CatalogEntry["source"],
  ): Promise<CatalogFile>;
  /** By name. */
  listAutomations(): Promise<Automation[]>;
  /** 400 with the reason when it does not validate. */
  createAutomation(body: AutomationRequest): Promise<Automation>;
  /** What a cron expression means, or why it is not valid. */
  previewCron(expr: string): Promise<CronPreview>;
  getAutomation(id: string): Promise<Automation>;
  /** Replaces the automation; 400 with the reason when it does not validate. */
  putAutomation(id: string, body: AutomationRequest): Promise<Automation>;
  /** The sessions it started are kept. */
  deleteAutomation(id: string): Promise<void>;
  /** Fires it now; 409 while its previous session is still active. */
  runAutomation(id: string, body: RunAutomationRequest): Promise<AutomationRun>;
  /** Newest first, at most 50. */
  listAutomationRuns(id: string): Promise<AutomationRun[]>;
  /** The built-in `quick` first, then the home repo's workflows by id; an invalid one carries its problems. */
  listWorkflows(): Promise<WorkflowInfo[]>;
  /** What the engine says about a workflow being edited, with its other form (workspace spec, section 4). */
  checkWorkflow(body: WorkflowCheckRequest): Promise<WorkflowCheck>;
  /** A workflow file of the home repo; 404 when there is none, 409 without a home repo. */
  workflowSource(id: string): Promise<WorkflowSource>;
  /** Writes it into the home repo, and commits that file alone when asked; 400 when it does not validate. */
  saveWorkflow(id: string, body: SaveWorkflowRequest): Promise<SavedWorkflow>;
  /**
   * Stages a file to send with a message (workspace spec, section 1): 413 over
   * the size limit, 400 for a kind of file that is not accepted.
   */
  uploadAttachment(name: string, file: Blob): Promise<Attachment>;
  /** Forgets a staged upload no message named; 404 when it is already gone. */
  forgetAttachment(id: string): Promise<void>;
  /** Deletes a file sent with one of the session's messages. */
  deleteAttachment(id: string, attachmentId: string): Promise<void>;
  /** Every worktree still on disk, newest session first (workspace spec, section 2). */
  listWorktrees(): Promise<WorktreeInfo[]>;
  /** Removes worktrees one by one; what was refused says why. */
  removeWorktrees(body: RemoveWorktreesRequest): Promise<RemoveWorktreesResult>;
  /**
   * What cleaning up would do: one task's whole tree, or without `task` everything no active task
   * uses. Changes nothing.
   */
  cleanupPlan(task?: string): Promise<CleanupPlan>;
  /**
   * Removes the worktrees and deletes the merged branches of the plan's items, exactly as shown,
   * and removes the containers named: the confirmation is bound to the whole request, tips
   * included. One outcome per item and per container.
   */
  cleanUp(body: CleanupRequest): Promise<CleanupResult>;
  /** Puts a deleted worktree back on its branch; 409 when it cannot. */
  restoreWorktree(id: string, sessionRepoId: string): Promise<SessionRepo>;
  /** Runs the repo's setup command again in its worktree: the Retry of a failed setup. */
  rerunSetup(id: string, sessionRepoId: string): Promise<void>;
  listSessions(): Promise<Session[]>;
  createSession(body: CreateSessionRequest): Promise<SessionDetail>;
  getSession(id: string): Promise<SessionDetail>;
  getConversation(id: string, full?: boolean): Promise<ConversationSnapshot>;
  sendMessage(id: string, body: SendMessageRequest): Promise<void | IdleOffer>;
  /**
   * Takes back the user's message `inputId` while it still waits in Calin: the text as typed
   * and its files, staged again. 409 once the agent has it.
   */
  withdrawMessage(id: string, inputId: string): Promise<WithdrawnMessage>;
  interruptSession(id: string): Promise<void>;
  /**
   * Runs the turn held while the lead's plan was out, or goes on after a failure or a stop;
   * with a runner, a new lead on it takes over in the same worktrees.
   */
  resumeSession(id: string, body?: ResumeRequest): Promise<void>;
  /** Renames the task: one line, not blank, at most 200 characters. */
  renameSession(id: string, title: string): Promise<void>;
  setModel(id: string, model: SetModelRequest["model"]): Promise<void>;
  setTodo(id: string, body: SetTodoRequest): Promise<void>;
  /** The lead's effort from its next message; `null` goes back to the runner's default. */
  setEffort(id: string, effort: Effort | null): Promise<void>;
  /** Whether the task continues by itself when a usage limit it waits on has reset. */
  setAutoResume(id: string, enabled: boolean): Promise<void>;
  /**
   * Whether the lead agent of a task may use its advisor, from its next start (a running agent is
   * not restarted). Refused for a child session.
   */
  setAdvisor(id: string, enabled: boolean): Promise<void>;
  /** Archives a settled session, or brings it back (workspace spec, section 5). */
  setArchived(id: string, archived: boolean): Promise<void>;
  /** Pins a task to the top of the list, or unpins it; any signed-in browser may. */
  setPinned(id: string, pinned: boolean): Promise<void>;
  stopSession(id: string): Promise<void>;
  resolvePermission(id: string, requestId: string, body: ResolvePermissionRequest): Promise<void>;
  /** Answers a question an agent asked; 404 for an unknown one, 409 once it is answered. */
  answerQuestion(id: string, questionId: string, body: AnswerQuestionRequest): Promise<void>;
  /**
   * Who spawned whom, who told what to whom and who changed which repo, for the
   * session's whole tree. `at` (Unix milliseconds) asks for it as it was then.
   */
  getGraph(id: string, at?: number): Promise<Graph>;
  /** Every session of the tree with its lead, the root first. */
  getTeam(id: string): Promise<TeamMember[]>;
  /** Every agent's activity over time, for the session's whole tree. */
  getTimeline(id: string): Promise<Timeline>;
  /** The session's workflow run; `null` when it runs none (the server's 404). */
  getWorkflow(id: string): Promise<WorkflowRun | null>;
  /** Attaches a repo to a session that is running, waiting or in review; 409 otherwise. */
  attachRepo(id: string, body: AttachRepoRequest): Promise<SessionRepo>;
  /** Every GitHub repo's issues, or one repo's, newest first; a repo that failed is in `problems`. */
  listWorkIssues(query?: WorkQuery): Promise<WorkIssues>;
  /** Pull requests, Calin's or not; `state` is `open` (default) or `all`. */
  listWorkPullRequests(query?: WorkQuery): Promise<WorkPullRequests>;
  /** The newest CI runs, each with the pull request of its branch. */
  listWorkRuns(query?: WorkQuery): Promise<WorkRuns>;
  /** One pull request in full; 404 for an unknown one. */
  getPullRequest(repoId: string, number: number): Promise<PullRequestDetail>;
  getGitHubAttachment(id: string, signal: AbortSignal): Promise<Blob>;
  /** The changed files of a pull request with their patches; `truncated` when it is cut. */
  getPullRequestDiff(repoId: string, number: number): Promise<PullRequestDiff>;
  /** Comments on an issue or a pull request with the user's `gh` login. */
  commentWork(repoId: string, kind: WorkKind, number: number, body: string): Promise<WorkComment>;
  setIssueState(repoId: string, number: number, state: IssueState): Promise<void>;
  /** 409 unless it is a draft. */
  markReady(repoId: string, number: number): Promise<void>;
  requestReview(repoId: string, number: number, reviewer: string): Promise<void>;
  /**
   * Only from the confirmation dialog: `confirm` is the number the user confirmed, `token` the
   * confirmation the dialog got for this pull request, method and head commit when it opened.
   */
  mergePullRequest(
    repoId: string,
    number: number,
    body: MergeRequest,
    token: string,
  ): Promise<void>;
  rerunFailed(repoId: string, runId: number): Promise<void>;
  /** The failing jobs and their log to a linked session, or to a new one. */
  sendFailingCi(repoId: string, number: number, body: SendCiRequest): Promise<SentCi>;
  /** A session on the pull request's own branch, to review it or to fix it. */
  startFromPullRequest(
    repoId: string,
    number: number,
    body: PullRequestSessionRequest,
  ): Promise<SessionDetail>;
  /** Starts an impact report of a pull request: a session with the repo read only. */
  startImpactReport(repoId: string, number: number, body: ImpactRequest): Promise<SessionDetail>;
  /** The report an impact session wrote; `markdown` is null until it has. 404 for another session. */
  getImpactReport(sessionId: string): Promise<ImpactReport>;
  /** The home repo's GitHub project, when the settings name one (`configured`), or why it cannot be read. */
  getProject(): Promise<ProjectView>;
  /** Moves a project item to another status; 404 for an unknown item or status. */
  moveProjectItem(itemId: string, statusId: string): Promise<void>;
  /** Adds an issue or a pull request of the catalog to the project. */
  addToProject(item: WorkRef): Promise<void>;
  /**
   * A single-use token for one confirmed action (GitHub work spec, section 7). Only this page
   * gets one: a paired browser in local mode, a browser session in public mode; 403 otherwise.
   */
  confirm(action: ConfirmAction): Promise<Confirmation>;
  /** Whether this browser may confirm actions, and whether it would pair as the first. */
  getBrowser(): Promise<BrowserStatus>;
  /** Pairs this browser: the first one without a code, any other with one; 403 otherwise. */
  pairBrowser(code?: string): Promise<void>;
  /** A code another browser types to pair; only a paired browser gets one. */
  newPairingCode(): Promise<PairingCode>;
  /** The paired browsers, this one first (local mode; GitHub work spec, section 7.2). */
  listBrowsers(): Promise<PairedBrowserInfo[]>;
  /**
   * Unpairs a browser; 409 for the only one left. `itself` says it is this browser: its key is
   * then forgotten, as the server forgot it.
   */
  revokeBrowser(id: string, itself?: boolean): Promise<void>;
  /** Links between sessions and issues and pull requests, oldest first; each set field must match. */
  listLinks(query?: LinkQuery): Promise<WorkLink[]>;
  /** Links the session to an issue or a pull request; 409 when it is linked already, 400 for an unknown item. */
  linkWork(id: string, item: WorkRef): Promise<WorkLink>;
  /** Removes a link made by hand or by branch; 409 for the session's issue and the pull requests it opened. */
  unlinkWork(id: string, item: WorkRef): Promise<void>;
  /** What the session and the sessions it dispatched opened, each once, for its row's card; 404 for an unknown session. */
  sessionPullRequests(id: string): Promise<WorkPullRequest[]>;
  /** What the session and the sessions it dispatched produced (pages, graphs, images, Markdown), newest first. */
  listArtifacts(id: string): Promise<Artifact[]>;
  /** An artifact's text, for Markdown; `sessionRepoId` is absent for the session's work folder. */
  readArtifactText(id: string, sessionRepoId: string | undefined, path: string): Promise<string>;
  /** What the session changed, one entry per attached repo. */
  getChanges(id: string, targets?: Readonly<Record<string, string>>): Promise<RepoChanges[]>;
  listBranches(id: string, sessionRepoId: string): Promise<string[]>;
  /** Both sides of one changed file. `path` is relative to the repo root (proto/api.go, Semantics). */
  getDiff(id: string, sessionRepoId: string, path: string, target?: string): Promise<FileDiff>;
  /** One level of a repo's tree; an empty `path` lists the root. */
  listTree(id: string, sessionRepoId: string, path: string): Promise<TreeEntry[]>;
  readFile(id: string, sessionRepoId: string, path: string): Promise<FileContent>;
  /** 409 when `expected_hash` no longer matches the file, or when the repo is attached `read`. */
  writeFile(
    id: string,
    sessionRepoId: string,
    path: string,
    body: WriteFileRequest,
  ): Promise<FileContent>;
}

type Method = "GET" | "POST" | "PUT" | "DELETE";

function isApiError(value: unknown): value is ApiError {
  return (
    typeof value === "object" &&
    value !== null &&
    "error" in value &&
    typeof value.error === "string"
  );
}

async function failure(response: Response): Promise<HttpError> {
  try {
    const body: unknown = await response.json();
    if (isApiError(body)) return new HttpError(response.status, body.error, true);
  } catch {
    // Not JSON: the answer came from something in front of Calin.
  }
  const message = response.status >= 500 ? UNREACHABLE_MESSAGE : `HTTP ${response.status}`;
  return new HttpError(response.status, message, false);
}

/** `PublicHealth` is what an unauthenticated caller gets from `/health` (proto/api.go). */
function isPublicHealth(value: Health | PublicHealth): value is PublicHealth {
  return "auth" in value && !("version" in value);
}

export const SIGNED_OUT_MESSAGE = "Not signed in";

const sessionPath = (id: string) => `/sessions/${encodeURIComponent(id)}`;
const attachmentPath = (id: string, attachmentId: string) =>
  `${sessionPath(id)}/attachments/${encodeURIComponent(attachmentId)}`;

/** Where a browser loads a sent attachment: an image's `src`, a download's `href`. */
export const attachmentUrl = (id: string, attachmentId: string): string =>
  API_BASE + attachmentPath(id, attachmentId);
/**
 * Where a browser loads an artifact: an image's `src`, a page's sandboxed frame. Served with a
 * sandbox of its own; `sessionRepoId` is absent for the session's work folder.
 */
export const artifactUrl = (id: string, sessionRepoId: string | undefined, path: string): string =>
  `${API_BASE}${sessionPath(id)}/artifacts/file${queryString({ repo: sessionRepoId, path })}`;
const repoPath = (id: string) => `/repos/${encodeURIComponent(id)}`;
const automationPath = (id: string) => `/automations/${encodeURIComponent(id)}`;
const tokenPath = (id: string) => `/tokens/${encodeURIComponent(id)}`;

// A path is one query value: `/` and every awkward character in it travel percent-encoded.
function inRepoPath(
  id: string,
  sessionRepoId: string,
  route: string,
  path?: string,
  target?: string,
): string {
  return (
    `${sessionPath(id)}/repos/${encodeURIComponent(sessionRepoId)}/${route}` +
    queryString({ path: path || undefined, target })
  );
}

/** `?a=1&b=2` from the entries that are set, each value percent-encoded; empty when none is. */
function queryString(params: Record<string, string | number | boolean | undefined>): string {
  const parts = Object.entries(params).flatMap(([key, value]) =>
    value === undefined ? [] : [`${key}=${encodeURIComponent(String(value))}`],
  );
  return parts.length === 0 ? "" : `?${parts.join("&")}`;
}

/** One issue or pull request of a repo, under which its actions live. */
function itemPath(repoId: string, kind: WorkKind, number: number): string {
  const segment = kind === "issue" ? "issues" : "pull-requests";
  return `${repoPath(repoId)}/${segment}/${encodeURIComponent(String(number))}`;
}

function issuesPath(repoId: string, wanted: IssueQuery = {}): string {
  const q = wanted.q === "" ? undefined : wanted.q;
  return `${repoPath(repoId)}/issues${queryString({ state: wanted.state, q })}`;
}

const rounded = (value: number | undefined) =>
  value === undefined ? undefined : Math.round(value);

function usagePath(wanted: UsageQuery = {}, session?: string): string {
  const list = (values: readonly string[] | undefined) =>
    values === undefined || values.length === 0 ? undefined : values.join(",");
  const query = queryString({
    from: rounded(wanted.from),
    to: rounded(wanted.to),
    // A task's detail has no grouping of its own.
    by: session === undefined ? wanted.by : undefined,
    repo: list(wanted.repo),
    runner: list(wanted.runner),
    model: list(wanted.model),
    role: list(wanted.role),
  });
  return `/usage${session === undefined ? "" : `/sessions/${encodeURIComponent(session)}`}${query}`;
}

function graphPath(id: string, at: number | undefined): string {
  return `${sessionPath(id)}/graph${at === undefined ? "" : `?at=${Math.round(at)}`}`;
}

/** proto/api.go: 404 is "this session runs no workflow", an answer rather than a failure. */
function isNoWorkflow(error: unknown): boolean {
  return error instanceof HttpError && error.status === 404 && error.fromServer;
}

/** The header a confirmed action carries its token in (`proto.ConfirmHeader`). */
const CONFIRM_HEADER = "x-calin-confirm";
/** The header this browser's pairing key travels in (`proto.BrowserKeyHeader`). */
const BROWSER_KEY_HEADER = "x-calin-browser-key";

type ExtraHeaders = Record<string, string>;

function requestInit(method: Method, body: unknown, extra: ExtraHeaders = {}): RequestInit {
  const headers: ExtraHeaders = { Accept: "application/json", ...extra };
  // The page's half of the pairing secret; the cookie carries the other (spec, section 7).
  const key = loadBrowserKey();
  if (key !== undefined) headers[BROWSER_KEY_HEADER] = key;
  // The session cookie travels on its own (same origin): it is HttpOnly and the app never holds it.
  const init: RequestInit = { method, headers };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(body);
  }
  return init;
}

/** Sends requests and turns every failure into an `HttpError`; 401s also reach the listeners. */
class Transport {
  private readonly unauthorizedListeners = new Set<() => void>();
  private readonly fetchFn: FetchLike;
  private readonly base: string;

  constructor(fetchFn: FetchLike, base: string) {
    this.fetchFn = fetchFn;
    this.base = base;
  }

  onUnauthorized(listener: () => void): () => void {
    this.unauthorizedListeners.add(listener);
    return () => this.unauthorizedListeners.delete(listener);
  }

  notifyUnauthorized(): void {
    for (const listener of this.unauthorizedListeners) listener();
  }

  /**
   * `url` is absolute on this origin; `base` applies only through `json` and `empty`.
   * `init` replaces the JSON request `method` and `body` would make: a file's bytes.
   */
  async sendTo(
    url: string,
    method: Method,
    body?: unknown,
    init: RequestInit = requestInit(method, body),
  ): Promise<Response> {
    const response = await this.fetchOrUnreachable(url, init);
    if (response.status === 401) throw await this.signedOut(response);
    if (!response.ok) throw await failure(response);
    return response;
  }

  async json<T>(
    method: Method,
    path: string,
    body?: unknown,
    init: RequestInit = requestInit(method, body),
  ): Promise<T> {
    const response = await this.sendTo(this.base + path, method, body, init);
    try {
      // The generated types are the contract; the server is trusted to honor it.
      return (await response.json()) as T;
    } catch {
      throw new HttpError(response.status, "Unexpected response from the server", false);
    }
  }

  /** POSTs `body` as it is, as JSON is not: a file's bytes. */
  upload<T>(path: string, body: Blob): Promise<T> {
    const headers = { Accept: "application/json", "Content-Type": "application/octet-stream" };
    return this.json<T>("POST", path, undefined, { method: "POST", headers, body });
  }

  async empty(method: Method, path: string, body?: unknown, extra?: ExtraHeaders): Promise<void> {
    await this.sendTo(this.base + path, method, body, requestInit(method, body, extra));
  }

  private async fetchOrUnreachable(url: string, init: RequestInit): Promise<Response> {
    try {
      return await this.fetchFn(url, init);
    } catch {
      throw new HttpError(0, UNREACHABLE_MESSAGE, false);
    }
  }

  private async signedOut(response: Response): Promise<HttpError> {
    const refusal = await failure(response);
    this.notifyUnauthorized();
    return refusal.fromServer ? refusal : new HttpError(401, SIGNED_OUT_MESSAGE, false);
  }
}

const browserFetch: FetchLike = (input, init) => fetch(input, init);

/** A confirmed action (GitHub work spec, section 7): a fresh token for `action`, then the request. */
async function sendConfirmed<T>(
  http: Transport,
  confirm: (action: ConfirmAction) => Promise<Confirmation>,
  action: ConfirmAction,
  method: Method,
  url: string,
  body?: unknown,
): Promise<T> {
  const { token } = await confirm(action);
  const init = requestInit(method, body, { [CONFIRM_HEADER]: token });
  const response = await http.sendTo(url, method, body, init);
  // Every confirmed route answers JSON or nothing.
  const text = await response.text();
  return (text === "" ? undefined : JSON.parse(text)) as T;
}

/** Pairs this browser and keeps the key the answer holds: 201 when it paired, 204 when it was. */
async function pairWith(http: Transport, base: string, code: string | undefined): Promise<void> {
  const body = code === undefined ? {} : { code };
  const response = await http.sendTo(base + "/browser/pair", "POST", body);
  if (response.status === 201) saveBrowserKey(((await response.json()) as BrowserKey).key);
}

export function createApi(fetchFn: FetchLike = browserFetch, base: string = API_BASE): Api {
  const http = new Transport(fetchFn, base);
  const json = <T>(method: Method, path: string, body?: unknown) =>
    http.json<T>(method, path, body);
  const empty = (method: Method, path: string, body?: unknown) => http.empty(method, path, body);
  /** A per-task option that is on or off: the same body for every one. */
  const setOption = (option: string) => (id: string, enabled: boolean) =>
    empty("PUT", `${sessionPath(id)}/${option}`, { enabled });
  const confirm = (action: ConfirmAction) => json<Confirmation>("POST", "/confirmations", action);
  const confirmed = <T>(action: ConfirmAction, method: Method, path: string, body?: unknown) =>
    sendConfirmed<T>(http, confirm, action, method, base + path, body);

  return {
    me: () => json<Me>("GET", "/me"),
    async logout() {
      await http.sendTo(AUTH_LOGOUT_PATH, "POST");
    },
    onUnauthorized: (listener) => http.onUnauthorized(listener),
    async health() {
      const loaded = await json<Health | PublicHealth>("GET", "/health");
      if (!isPublicHealth(loaded)) return loaded;
      http.notifyUnauthorized();
      throw new HttpError(401, SIGNED_OUT_MESSAGE, false);
    },
    listAuthSessions: () => json<AuthSessionInfo[]>("GET", "/auth/sessions"),
    revokeAuthSession: (id) => empty("DELETE", `/auth/sessions/${encodeURIComponent(id)}`),
    listDeviceTokens: () => json<DeviceTokenInfo[]>("GET", "/tokens"),
    createDeviceToken: (body) => json<CreatedDeviceToken>("POST", "/tokens", body),
    revokeDeviceToken: (id) => empty("DELETE", tokenPath(id)),
    getPushKey: () => json<PushKey>("GET", "/push/key"),
    listPushSubscriptions: () => json<PushSubscriptionInfo[]>("GET", "/push/subscriptions"),
    createPushSubscription: (body) =>
      json<PushSubscriptionInfo>("POST", "/push/subscriptions", body),
    deletePushSubscription: (id) =>
      empty("DELETE", `/push/subscriptions/${encodeURIComponent(id)}`),
    getPushPreferences: () => json<PushPreferences>("GET", "/push/preferences"),
    putPushPreferences: (body) => json<PushPreferences>("PUT", "/push/preferences", body),
    sendTestPush: () => empty("POST", "/push/test"),
    getSettings: () => json<Settings>("GET", "/settings"),
    putSettings: (body) => json<Settings>("PUT", "/settings", body),
    listRepos: () => json<Repo[]>("GET", "/repos"),
    registerRepo: (body) => json<Repo>("POST", "/repos", body),
    refreshRepos: () => json<Repo[]>("POST", "/repos/refresh"),
    listFolders: (path, hidden) =>
      json<FolderListing>("GET", `/folders${queryString({ path, hidden: hidden || undefined })}`),
    previewHome: (path) => json<HomeSetupPlan>("POST", "/home/preview", { path }),
    setUpHome: (path) => json<HomeSetup>("POST", "/home/init", { path }),
    scanFolder: (path) => json<FolderScan>("POST", "/home/scan", { path }),
    addRepos: (body) => json<AddedRepos>("POST", "/home/repos", body),
    homeStatus: () => json<HomeStatus>("GET", "/home/status"),
    homePull: () => json<HomePull>("GET", "/home/pull"),
    pullHome: () => json<HomePull>("POST", "/home/pull"),
    commitHomeRepos: () =>
      confirmed<HomeCommit>({ action: "commit_home_repos" }, "POST", "/home/commit"),
    cloneRepo: (id) => empty("POST", `${repoPath(id)}/clone`),
    removeRepo: (id) => empty("DELETE", repoPath(id)),
    listRepoSets: () => json<RepoSet[]>("GET", "/repo-sets"),
    setRepoSettings: (id, body) => json<RepoSettingsSaved>("PUT", `${repoPath(id)}/settings`, body),
    listRepoBranches: (id) => json<string[]>("GET", `${repoPath(id)}/branches`),
    setDefaultBranch: (id, branch) =>
      json<Repo[]>("PUT", `${repoPath(id)}/default-branch`, {
        branch,
      } satisfies DefaultBranchRequest),
    refreshDefaultBranch: (id) => json<Repo[]>("POST", `${repoPath(id)}/default-branch/refresh`),
    listRepoProposals: () => json<RepoProposal[]>("GET", "/repo-proposals"),
    acceptRepoProposal: (id) =>
      json<RepoSettingsSaved>("POST", `/repo-proposals/${encodeURIComponent(id)}/accept`),
    rejectRepoProposal: (id) => empty("DELETE", `/repo-proposals/${encodeURIComponent(id)}`),
    listIssues: (repoId, wanted) => json<Issue[]>("GET", issuesPath(repoId, wanted)),
    getIssue: (repoId, number) =>
      json<IssueDetail>("GET", `${repoPath(repoId)}/issues/${encodeURIComponent(String(number))}`),
    getUsage: (wanted) => json<Usage>("GET", usagePath(wanted)),
    getUsageSession: (id, wanted) => json<UsageSession>("GET", usagePath(wanted, id)),
    getUsageLimits: (options) =>
      json<RunnerLimits[]>(
        "GET",
        `/usage/limits${queryString({ fresh: options?.fresh === true ? true : undefined })}`,
      ),
    getSystemMemory: () => json<SystemMemory>("GET", "/system/memory"),
    getUpdate: () => json<UpdateStatus>("GET", "/update"),
    checkForUpdate: () => json<UpdateStatus>("POST", "/update/check"),
    applyUpdate: (version) =>
      confirmed({ action: "update", version }, "POST", "/update", {
        version,
      } satisfies ApplyUpdateRequest),
    getGcloud: () => json<GcloudStatus>("GET", "/gcloud"),
    startGcloudLogin: (body) => json<GcloudStatus>("POST", "/gcloud/login", body),
    sendGcloudLoginCode: (body) => json<GcloudStatus>("POST", "/gcloud/login/code", body),
    cancelGcloudLogin: () => json<GcloudStatus>("DELETE", "/gcloud/login"),
    listRunners: () => json<RunnerInfo[]>("GET", "/runners"),
    listDefaultRoles: () => json<Role[]>("GET", "/roles/defaults"),
    readRolePrompt: (name, as) =>
      json<RolePrompt>("GET", `/roles/${encodeURIComponent(name)}/prompt${queryString({ as })}`),
    listCatalog: () => json<CatalogEntry[]>("GET", "/catalog"),
    readCatalogFile: (kind, name, source) =>
      json<CatalogFile>("GET", `/catalog/file${queryString({ kind, name, source })}`),
    listAutomations: () => json<Automation[]>("GET", "/automations"),
    createAutomation: (body) => json<Automation>("POST", "/automations", body),
    previewCron: (expr) => json<CronPreview>("GET", `/automations/cron${queryString({ expr })}`),
    getAutomation: (id) => json<Automation>("GET", automationPath(id)),
    putAutomation: (id, body) => json<Automation>("PUT", automationPath(id), body),
    deleteAutomation: (id) => empty("DELETE", automationPath(id)),
    runAutomation: (id, body) => json<AutomationRun>("POST", `${automationPath(id)}/run`, body),
    listAutomationRuns: (id) => json<AutomationRun[]>("GET", `${automationPath(id)}/runs`),
    listWorkflows: () => json<WorkflowInfo[]>("GET", "/workflows"),
    checkWorkflow: (body) => json<WorkflowCheck>("POST", "/workflows/check", body),
    workflowSource: (id) =>
      json<WorkflowSource>("GET", `/workflows/${encodeURIComponent(id)}/source`),
    saveWorkflow: (id, body) =>
      confirmed<SavedWorkflow>(
        { action: "save_workflow", workflow_id: id, commit: body.commit ?? false },
        "PUT",
        `/workflows/${encodeURIComponent(id)}`,
        body,
      ),
    uploadAttachment: (name, file) =>
      http.upload<Attachment>(`/attachments${queryString({ name })}`, file),
    forgetAttachment: (id) =>
      confirmed(
        { action: "forget_attachment", attachment_id: id },
        "DELETE",
        `/attachments/${encodeURIComponent(id)}`,
      ),
    deleteAttachment: (id, attachmentId) =>
      confirmed(
        { action: "delete_attachment", session_id: id, attachment_id: attachmentId },
        "DELETE",
        attachmentPath(id, attachmentId),
      ),
    listWorktrees: () => json<WorktreeInfo[]>("GET", "/worktrees"),
    removeWorktrees: (body) =>
      confirmed<RemoveWorktreesResult>(
        {
          action: "remove_worktrees",
          worktrees: body.worktrees,
          discard_unsaved: body.discard_unsaved ?? false,
          delete_attachments: body.delete_attachments ?? false,
        },
        "POST",
        "/worktrees/remove",
        body,
      ),
    cleanupPlan: (task) =>
      json<CleanupPlan>(
        "GET",
        task === undefined
          ? "/worktrees/cleanup"
          : `/worktrees/cleanup?task=${encodeURIComponent(task)}`,
      ),
    cleanUp: (body) =>
      confirmed<CleanupResult>(
        { action: "clean_up", ...body, discard_unsaved: body.discard_unsaved ?? false },
        "POST",
        "/worktrees/cleanup",
        body,
      ),
    restoreWorktree: (id, repo) =>
      json<SessionRepo>("POST", `${sessionPath(id)}/repos/${encodeURIComponent(repo)}/worktree`),
    rerunSetup: (id, repo) =>
      empty("POST", `${sessionPath(id)}/repos/${encodeURIComponent(repo)}/setup`),
    listSessions: () => json<Session[]>("GET", "/sessions"),
    createSession: (body) => json<SessionDetail>("POST", "/sessions", body),
    getSession: (id) => json<SessionDetail>("GET", sessionPath(id)),
    getConversation: (id, full) =>
      json<ConversationSnapshot>(
        "GET",
        `${sessionPath(id)}/conversation${full ? "?full=true" : ""}`,
      ),
    async sendMessage(id, body) {
      const response = await http.sendTo(base + sessionPath(id) + "/messages", "POST", {
        ...body,
        idle: body.idle ?? "check",
      });
      if (response.status === 202) return;
      const offer: unknown = await response.json();
      if (
        typeof offer === "object" &&
        offer !== null &&
        "after_seq" in offer &&
        typeof offer.after_seq === "number" &&
        Number.isSafeInteger(offer.after_seq)
      ) {
        return { after_seq: offer.after_seq };
      }
      throw new HttpError(response.status, "Unexpected response from the server", false);
    },
    withdrawMessage: (id, inputId) =>
      json<WithdrawnMessage>(
        "POST",
        `${sessionPath(id)}/inputs/${encodeURIComponent(inputId)}/withdraw`,
      ),
    interruptSession: (id) => empty("POST", `${sessionPath(id)}/interrupt`),
    resumeSession: (id, body) => empty("POST", `${sessionPath(id)}/resume`, body),
    renameSession: (id, title) => empty("PUT", `${sessionPath(id)}/title`, { title }),
    setModel: (id, model) => empty("PUT", `${sessionPath(id)}/model`, { model }),
    setTodo: (id, body) => empty("PUT", `${sessionPath(id)}/todo`, body),
    setEffort: (id, effort) => empty("PUT", `${sessionPath(id)}/effort`, { effort }),
    setAutoResume: setOption("auto-resume"),
    setAdvisor: setOption("advisor"),
    setArchived: (id, archived) =>
      empty("POST", `${sessionPath(id)}/${archived ? "archive" : "unarchive"}`),
    setPinned: (id, pinned) => empty("POST", `${sessionPath(id)}/${pinned ? "pin" : "unpin"}`),
    stopSession: (id) => empty("POST", `${sessionPath(id)}/stop`),
    resolvePermission: (id, requestId, body) =>
      empty("POST", `${sessionPath(id)}/permissions/${encodeURIComponent(requestId)}`, body),
    answerQuestion: (id, questionId, body) =>
      empty("POST", `${sessionPath(id)}/questions/${encodeURIComponent(questionId)}`, body),
    getGraph: (id, at) => json<Graph>("GET", graphPath(id, at)),
    getTeam: (id) => json<TeamMember[]>("GET", `${sessionPath(id)}/team`),
    getTimeline: (id) => json<Timeline>("GET", `${sessionPath(id)}/timeline`),
    async getWorkflow(id) {
      try {
        return await json<WorkflowRun>("GET", `${sessionPath(id)}/workflow`);
      } catch (error) {
        if (isNoWorkflow(error)) return null;
        throw error;
      }
    },
    attachRepo: (id, body) => json<SessionRepo>("POST", `${sessionPath(id)}/repos`, body),
    listWorkIssues: (wanted = {}) => json<WorkIssues>("GET", `/work/issues${queryString(wanted)}`),
    listWorkPullRequests: (wanted = {}) =>
      json<WorkPullRequests>("GET", `/work/pull-requests${queryString(wanted)}`),
    listWorkRuns: (wanted = {}) => json<WorkRuns>("GET", `/work/runs${queryString(wanted)}`),
    getPullRequest: (repoId, number) =>
      json<PullRequestDetail>(
        "GET",
        `${repoPath(repoId)}/pull-requests/${encodeURIComponent(String(number))}`,
      ),
    async getGitHubAttachment(id, signal) {
      const url = `${base}/github/attachments/${encodeURIComponent(id)}`;
      const init = requestInit("GET", undefined, { Accept: "image/*" });
      return (await http.sendTo(url, "GET", undefined, { ...init, signal })).blob();
    },
    getPullRequestDiff: (repoId, number) =>
      json<PullRequestDiff>(
        "GET",
        `${repoPath(repoId)}/pull-requests/${encodeURIComponent(String(number))}/diff`,
      ),
    commentWork: (repoId, kind, number, body) =>
      confirmed<WorkComment>(
        { action: "comment", repo_id: repoId, kind, number },
        "POST",
        `${itemPath(repoId, kind, number)}/comments`,
        { body } satisfies CommentRequest,
      ),
    setIssueState: (repoId, number, state) =>
      confirmed(
        { action: "issue_state", repo_id: repoId, number, state },
        "POST",
        `${itemPath(repoId, "issue", number)}/state`,
        { state } satisfies IssueStateRequest,
      ),
    markReady: (repoId, number) =>
      confirmed(
        { action: "mark_ready", repo_id: repoId, number },
        "POST",
        `${itemPath(repoId, "pull_request", number)}/ready`,
      ),
    requestReview: (repoId, number, reviewer) =>
      confirmed(
        { action: "request_review", repo_id: repoId, number, reviewer },
        "POST",
        `${itemPath(repoId, "pull_request", number)}/reviewers`,
        { reviewer } satisfies ReviewerRequest,
      ),
    mergePullRequest: (repoId, number, body, token) =>
      http.empty("POST", `${itemPath(repoId, "pull_request", number)}/merge`, body, {
        [CONFIRM_HEADER]: token,
      }),
    rerunFailed: (repoId, runId) =>
      confirmed(
        { action: "rerun", repo_id: repoId, run_id: runId },
        "POST",
        `${repoPath(repoId)}/runs/${encodeURIComponent(String(runId))}/rerun`,
      ),
    sendFailingCi: (repoId, number, body) =>
      json<SentCi>("POST", `${itemPath(repoId, "pull_request", number)}/send-ci`, body),
    startFromPullRequest: (repoId, number, body) =>
      json<SessionDetail>("POST", `${itemPath(repoId, "pull_request", number)}/sessions`, body),
    startImpactReport: (repoId, number, body) =>
      json<SessionDetail>("POST", `${itemPath(repoId, "pull_request", number)}/impact`, body),
    getImpactReport: (sessionId) => json<ImpactReport>("GET", `${sessionPath(sessionId)}/report`),
    getProject: () => json<ProjectView>("GET", "/project"),
    moveProjectItem: (itemId, statusId) =>
      confirmed(
        { action: "project_move", item_id: itemId, status_id: statusId },
        "POST",
        `/project/items/${encodeURIComponent(itemId)}/status`,
        { status_id: statusId } satisfies ProjectMoveRequest,
      ),
    addToProject: (item) =>
      confirmed({ action: "project_add", ...item }, "POST", "/project/items", item),
    confirm,
    getBrowser: () => json<BrowserStatus>("GET", "/browser"),
    pairBrowser: (code) => pairWith(http, base, code),
    newPairingCode: () => json<PairingCode>("POST", "/browser/codes"),
    listBrowsers: () => json<PairedBrowserInfo[]>("GET", "/browsers"),
    async revokeBrowser(id, itself = false) {
      await empty("DELETE", `/browsers/${encodeURIComponent(id)}`);
      if (itself) forgetBrowserKey();
    },
    listLinks: (wanted = {}) => json<WorkLink[]>("GET", `/links${queryString(wanted)}`),
    linkWork: (id, item) => json<WorkLink>("POST", `${sessionPath(id)}/links`, item),
    unlinkWork: (id, item) =>
      empty(
        "DELETE",
        `${sessionPath(id)}/links${queryString({ repo_id: item.repo_id, kind: item.kind, number: item.number })}`,
      ),
    sessionPullRequests: (id) => json<WorkPullRequest[]>("GET", `${sessionPath(id)}/pull-requests`),
    listArtifacts: (id) => json<Artifact[]>("GET", `${sessionPath(id)}/artifacts`),
    readArtifactText: async (id, repo, path) =>
      (await http.sendTo(artifactUrl(id, repo, path), "GET")).text(),
    getChanges: (id, targets) =>
      json<RepoChanges[]>(
        "GET",
        `${sessionPath(id)}/changes${queryString({ targets: JSON.stringify(targets) })}`,
      ),
    listBranches: (id, repo) => json<string[]>("GET", inRepoPath(id, repo, "branches")),
    getDiff: (id, repo, path, target) =>
      json<FileDiff>("GET", inRepoPath(id, repo, "diff", path, target)),
    listTree: (id, repo, path) => json<TreeEntry[]>("GET", inRepoPath(id, repo, "tree", path)),
    readFile: (id, repo, path) => json<FileContent>("GET", inRepoPath(id, repo, "file", path)),
    writeFile: (id, repo, path, body) =>
      json<FileContent>("PUT", inRepoPath(id, repo, "file", path), body),
  };
}
