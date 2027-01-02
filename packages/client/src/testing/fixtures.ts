// Builders and test doubles for the wire types and the API client, shared by every app's tests.
// Never imported by an app's own code.
import { HttpError, type Api } from "../api/http";
import type { ConnectionState, Cursor, SocketClient, TopicHandler, TopicMsg } from "../api/socket";
import type { Attention } from "../gen/Attention";
import type { BrowserStatus } from "../gen/BrowserStatus";
import type { CleanupContainer } from "../gen/CleanupContainer";
import type { CleanupItem } from "../gen/CleanupItem";
import type { Health } from "../gen/Health";
import type { HomePull } from "../gen/HomePull";
import type { Event } from "../gen/Event";
import type { Me } from "../gen/Me";
import type { EventBody } from "../gen/EventBody";
import type { PullRequest } from "../gen/PullRequest";
import type { Repo } from "../gen/Repo";
import type { Session } from "../gen/Session";
import type { SessionDetail } from "../gen/SessionDetail";
import type { Settings } from "../gen/Settings";
import type { SessionRepo } from "../gen/SessionRepo";
import type { SessionStatus } from "../gen/SessionStatus";
import type { CatalogEntry } from "../gen/CatalogEntry";
import type { RunnerInfo } from "../gen/RunnerInfo";
import type { UpdateStatus } from "../gen/UpdateStatus";
import type { WorkflowInfo } from "../gen/WorkflowInfo";

// What the index fills in `Session.attention` from a session's status when nothing else is open
// (core/store/attention.go, `ownAttention`): a fixture that names a status gets the
// attention a real server would give it. A test that needs another one passes `attention`.
const ATTENTION_OF_STATUS: Readonly<Record<SessionStatus, Attention>> = {
  queued: "working",
  preparing: "working",
  running: "working",
  waiting: "question",
  review: "review",
  done: "done",
  failed: "error",
  cancelled: "stopped",
};

export function makeSession(id: string, createdAt = 1000, patch: Partial<Session> = {}): Session {
  const status = patch.status ?? "queued";
  return {
    id,
    title: `Session ${id}`,
    prompt: "do the thing",
    status,
    attention: ATTENTION_OF_STATUS[status],
    runner: "mock",
    permission_mode: "ask",
    workflow: null,
    issue: null,
    automation_id: null,
    branch: null,
    attached_repos: [],
    linked_issues: [],
    linked_pull_requests: [],
    parent_session_id: null,
    root_session_id: id,
    head_seq: 0,
    created_at: createdAt,
    updated_at: createdAt,
    ...patch,
  };
}

export const makeDetail = (session: Session, repos: SessionRepo[] = []): SessionDetail => ({
  session,
  agents: [],
  repos,
  links: [],
});

/** What `GET /update` answers on a released Calin that is up to date and has not checked yet. */
export function makeUpdateStatus(patch: Partial<UpdateStatus> = {}): UpdateStatus {
  return {
    version: "1.0.0",
    checks: true,
    checked_at: null,
    check_error: null,
    available: null,
    running_tasks: 0,
    phase: null,
    failure: null,
    ...patch,
  };
}

/** The pull request of the session repo `sessionRepoId`: an open one with nothing reported yet. */
export function makePullRequest(
  sessionRepoId: string,
  number: number,
  patch: Partial<PullRequest> = {},
): PullRequest {
  return {
    session_repo_id: sessionRepoId,
    number,
    url: `https://github.com/acme/${sessionRepoId}/pull/${number}`,
    title: "Add a health check",
    state: "open",
    checks: "none",
    review: "none",
    updated_at: 1000,
    ...patch,
  };
}

export function makeRepo(id: string, patch: Partial<Repo> = {}): Repo {
  return {
    id,
    name: id,
    path: `/code/${id}`,
    default_branch: "main",
    declared_default_branch: null,
    dev_branch: null,
    prod_branch: null,
    remote_url: null,
    available: true,
    declared: false,
    home: false,
    url: null,
    setup: null,
    checks: [],
    clean: null,
    cloning: false,
    problem: null,
    ...patch,
  };
}

export function makeSessionRepo(id: string, patch: Partial<SessionRepo> = {}): SessionRepo {
  return {
    id,
    session_id: "s1",
    repo_id: `repo-${id}`,
    name: id,
    mode: "write",
    path: `/sessions/s1/${id}`,
    branch: null,
    base_ref: null,
    primary: false,
    ...patch,
  };
}

/** One item of a clean-up plan: a worktree and a branch whose pull request is merged. */
export function makeCleanupContainer(patch: Partial<CleanupContainer> = {}): CleanupContainer {
  return {
    id: "c".repeat(64),
    engine: "podman",
    name: "shop-db-1",
    image: "docker.io/library/postgres:17",
    running: true,
    auto_remove: false,
    session_id: "s1",
    session_title: "Fix the login",
    ...patch,
  };
}

export function makeCleanupItem(patch: Partial<CleanupItem> = {}): CleanupItem {
  return {
    session_id: "s1",
    session_title: "Fix the login",
    session_repo_id: "r1",
    repo_id: "api",
    repo_name: "api",
    branch: "calin/fix-abc123",
    worktree: true,
    merged: { kind: "pull_request", number: 7 },
    local_tip: "a".repeat(40),
    uncommitted: 0,
    unsaved_commits: 0,
    ignored: 0,
    ...patch,
  };
}

export function makeEvent(seq: number, body: EventBody, agentId: string | null = null): Event {
  return {
    id: `e${seq}`,
    session_id: "s1",
    seq,
    ts: 1000 + seq,
    agent_id: agentId,
    parent_id: null,
    body,
  };
}

/** A socket client the test drives: it records what was asked and delivers what it is told. */
export class FakeSocket implements SocketClient {
  current: ConnectionState = "connecting";
  readonly resyncs: Array<{ topic: string; afterSeq: number }> = [];
  reconnects = 0;
  private readonly topics = new Map<string, Set<{ handler: TopicHandler; cursor?: Cursor }>>();
  /** True once the app let go of the socket for good. */
  closed = false;
  private readonly listeners = new Set<(state: ConnectionState) => void>();
  private readonly refusedListeners = new Set<() => void>();

  subscribe(topic: string, handler: TopicHandler, cursor?: Cursor): () => void {
    const subscriber = { handler, cursor };
    const subscribers = this.topics.get(topic) ?? new Set();
    subscribers.add(subscriber);
    this.topics.set(topic, subscribers);
    return () => {
      subscribers.delete(subscriber);
      if (subscribers.size === 0) this.topics.delete(topic);
    };
  }

  resync(topic: string, afterSeq: number): void {
    this.resyncs.push({ topic, afterSeq });
  }

  state(): ConnectionState {
    return this.current;
  }

  onState(listener: (state: ConnectionState) => void): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  reconnectNow(): void {
    this.reconnects += 1;
  }

  onRefused(listener: () => void): () => void {
    this.refusedListeners.add(listener);
    return () => this.refusedListeners.delete(listener);
  }

  close(): void {
    this.closed = true;
  }

  /** A connection attempt ended before it opened, as a refused upgrade does. */
  refuse(): void {
    this.setState("reconnecting");
    for (const listener of this.refusedListeners) listener();
  }

  setState(state: ConnectionState): void {
    this.current = state;
    for (const listener of this.listeners) listener(state);
  }

  emit(topic: string, msg: TopicMsg): void {
    for (const { handler } of this.topics.get(topic) ?? []) handler(msg);
  }

  subscriberCount(topic: string): number {
    return this.topics.get(topic)?.size ?? 0;
  }

  /** The position the first subscriber of `topic` would resume from. */
  cursor(topic: string): number | undefined {
    for (const { cursor } of this.topics.get(topic) ?? []) return cursor?.();
    return undefined;
  }
}

/** The built-in workflow, as `GET /workflows` lists it. */
/** The mock runner as `GET /runners` lists it in dry run. */
export const mockRunnerInfo: RunnerInfo = {
  id: "mock",
  default: true,
  signed_in: true,
  models: [
    { id: "mock-1", label: "mock-1", description: "", default: true },
    { id: "mock-2", label: "mock-2", description: "", default: false },
  ],
  checked_at: 1,
  problem: null,
};

/** A runner as `GET /runners` lists it, with the models named (the first is the CLI's default). */
export function makeRunner(id: string, models: string[] = [], isDefault = false): RunnerInfo {
  return {
    id,
    default: isDefault,
    signed_in: true,
    models: models.map((model, at) => ({
      id: model,
      label: model,
      description: "",
      default: at === 0,
    })),
    checked_at: 1,
    problem: null,
  };
}

/** An entry as `GET /catalog` lists it. */
export function makeCatalogEntry(
  kind: CatalogEntry["kind"],
  name: string,
  description = "",
  source: CatalogEntry["source"] = "user",
): CatalogEntry {
  const file = kind === "skill" ? `skills/${name}/SKILL.md` : `${kind}s/${name}.md`;
  return { kind, name, description, source, path: `/home/me/.claude/${file}` };
}

/** The settings of a machine that changed nothing. */
export function makeSettings(patch: Partial<Settings> = {}): Settings {
  return {
    home_repo: null,
    scan_roots: [],
    clone_root: null,
    max_parallel: null,
    default_runner: null,
    default_models: {},
    fallback: { enabled: false, order: [] },
    ...patch,
  };
}

export const quickWorkflow: WorkflowInfo = {
  id: "quick",
  name: "Quick",
  description: "One agent turn on the prompt, then review.",
  builtin: true,
  budget_usd: null,
  graph: {
    nodes: [
      { id: "start", kind: "start", label: "", ports: [{ name: "next", failure: false }] },
      { id: "agent", kind: "agent", label: "{{task}}", ports: [{ name: "done", failure: false }] },
      { id: "end", kind: "end", label: "", ports: [] },
    ],
    edges: [
      { from: "start", port: "next", to: "agent" },
      { from: "agent", port: "done", to: "end" },
    ],
  },
  problem: null,
};

export const localMe: Me = { mode: "local", identity: null, device_token: false };

/** `GET /browser` of a paired browser in local mode, on loopback, unless `patch` says otherwise. */
export function makeBrowserStatus(patch: Partial<BrowserStatus> = {}): BrowserStatus {
  return { public: false, paired: true, first: false, private_origin: false, ...patch };
}

/** `GET /health` of a dry-run server in local mode, unless `patch` says otherwise. */
export function makeHealth(patch: Partial<Health> = {}): Health {
  return {
    name: "calin",
    version: "0.0.1",
    dry_run: true,
    runners: ["mock"],
    github_problem: null,
    advisor_problem: null,
    private_network: null,
    ...patch,
  };
}

/** `GET /home/pull` after a good pull at `T`, unless `patch` says otherwise. */
export function makeHomePull(patch: Partial<HomePull> = {}): HomePull {
  const at = Date.parse("2026-12-08T09:00:00Z");
  return {
    enabled: true,
    running: false,
    last_attempt_at: at,
    last_pulled_at: at,
    head: "a1b2c3d",
    outcome: { kind: "up_to_date", message: null },
    next_at: at + 5 * 60_000,
    ...patch,
  };
}

/**
 * An `Api` whose routes all fail unless the test supplies them. It is in local
 * mode unless `me` says otherwise, and like the real one it reports any 401 a
 * route rejects with to `onUnauthorized`.
 */
export function fakeApi(routes: Partial<Api> = {}): Api {
  const missing = (name: string) => () =>
    Promise.reject(new Error(`fakeApi: ${name} was called but not stubbed`));
  const listeners = new Set<() => void>();
  const api: Api = {
    me: () => Promise.resolve(localMe),
    logout: missing("logout"),
    health: missing("health"),
    listAuthSessions: missing("listAuthSessions"),
    revokeAuthSession: missing("revokeAuthSession"),
    listDeviceTokens: missing("listDeviceTokens"),
    createDeviceToken: missing("createDeviceToken"),
    revokeDeviceToken: missing("revokeDeviceToken"),
    getPushKey: missing("getPushKey"),
    listPushSubscriptions: missing("listPushSubscriptions"),
    createPushSubscription: missing("createPushSubscription"),
    deletePushSubscription: missing("deletePushSubscription"),
    getPushPreferences: missing("getPushPreferences"),
    putPushPreferences: missing("putPushPreferences"),
    sendTestPush: missing("sendTestPush"),
    getSettings: missing("getSettings"),
    putSettings: missing("putSettings"),
    listRepos: missing("listRepos"),
    registerRepo: missing("registerRepo"),
    refreshRepos: missing("refreshRepos"),
    listFolders: missing("listFolders"),
    previewHome: missing("previewHome"),
    setUpHome: missing("setUpHome"),
    scanFolder: missing("scanFolder"),
    addRepos: missing("addRepos"),
    homeStatus: missing("homeStatus"),
    homePull: missing("homePull"),
    pullHome: missing("pullHome"),
    commitHomeRepos: missing("commitHomeRepos"),
    setRepoSettings: missing("setRepoSettings"),
    listRepoBranches: missing("listRepoBranches"),
    setDefaultBranch: missing("setDefaultBranch"),
    refreshDefaultBranch: missing("refreshDefaultBranch"),
    listRepoProposals: missing("listRepoProposals"),
    acceptRepoProposal: missing("acceptRepoProposal"),
    rejectRepoProposal: missing("rejectRepoProposal"),
    cloneRepo: missing("cloneRepo"),
    removeRepo: missing("removeRepo"),
    // Sets are a convenience on top of the repo list: none unless a test says so.
    listRepoSets: () => Promise.resolve([]),
    // Only the built-in workflow unless a test says otherwise.
    listWorkflows: () => Promise.resolve([quickWorkflow]),
    listIssues: missing("listIssues"),
    getIssue: missing("getIssue"),
    getUsage: missing("getUsage"),
    getUsageSession: missing("getUsageSession"),
    // No runner has reported limits unless a test says so.
    getUsageLimits: () => Promise.resolve([]),
    // The memory read fails unless a test says so: the status bar then shows nothing of it.
    getSystemMemory: missing("getSystemMemory"),
    // A build that never updates unless a test says so: the app then shows nothing of it.
    getUpdate: () => Promise.resolve(makeUpdateStatus({ version: "dev", checks: false })),
    checkForUpdate: missing("checkForUpdate"),
    applyUpdate: missing("applyUpdate"),
    // No gcloud on this machine unless a test says so: the app then shows nothing of it.
    getGcloud: () =>
      Promise.resolve({ installed: false, account: null, signed_in: false, login: null }),
    startGcloudLogin: missing("startGcloudLogin"),
    sendGcloudLoginCode: missing("sendGcloudLoginCode"),
    cancelGcloudLogin: missing("cancelGcloudLogin"),
    // No runner catalog unless a test says so: the composer then offers what health lists.
    listRunners: () => Promise.resolve([]),
    // No defaults to restore and an empty preview unless a test says so.
    listDefaultRoles: () => Promise.resolve([]),
    readRolePrompt: () => Promise.resolve({ text: "" }),
    // Nothing found in Claude Code's folders unless a test says so.
    listCatalog: () => Promise.resolve([]),
    readCatalogFile: () => Promise.resolve({ text: "", truncated: false }),
    listAutomations: missing("listAutomations"),
    createAutomation: missing("createAutomation"),
    previewCron: missing("previewCron"),
    getAutomation: missing("getAutomation"),
    putAutomation: missing("putAutomation"),
    deleteAutomation: missing("deleteAutomation"),
    runAutomation: missing("runAutomation"),
    listAutomationRuns: missing("listAutomationRuns"),
    uploadAttachment: missing("uploadAttachment"),
    forgetAttachment: missing("forgetAttachment"),
    deleteAttachment: missing("deleteAttachment"),
    listWorktrees: missing("listWorktrees"),
    removeWorktrees: missing("removeWorktrees"),
    cleanupPlan: missing("cleanupPlan"),
    cleanUp: missing("cleanUp"),
    restoreWorktree: missing("restoreWorktree"),
    rerunSetup: missing("rerunSetup"),
    checkWorkflow: missing("checkWorkflow"),
    workflowSource: missing("workflowSource"),
    saveWorkflow: missing("saveWorkflow"),
    listSessions: missing("listSessions"),
    createSession: missing("createSession"),
    getSession: missing("getSession"),
    getConversation: missing("getConversation"),
    sendMessage: missing("sendMessage"),
    withdrawMessage: missing("withdrawMessage"),
    interruptSession: missing("interruptSession"),
    resumeSession: missing("resumeSession"),
    renameSession: missing("renameSession"),
    setModel: missing("setModel"),
    setEffort: missing("setEffort"),
    setAutoResume: missing("setAutoResume"),
    setAdvisor: missing("setAdvisor"),
    setTodo: missing("setTodo"),
    setArchived: missing("setArchived"),
    setPinned: missing("setPinned"),
    stopSession: missing("stopSession"),
    resolvePermission: missing("resolvePermission"),
    answerQuestion: missing("answerQuestion"),
    getGraph: missing("getGraph"),
    getTeam: missing("getTeam"),
    getTimeline: missing("getTimeline"),
    // No workflow run unless a test says otherwise.
    getWorkflow: () => Promise.resolve(null),
    attachRepo: missing("attachRepo"),
    listWorkIssues: missing("listWorkIssues"),
    listWorkPullRequests: missing("listWorkPullRequests"),
    listWorkRuns: missing("listWorkRuns"),
    getPullRequest: missing("getPullRequest"),
    getGitHubAttachment: missing("getGitHubAttachment"),
    getPullRequestDiff: missing("getPullRequestDiff"),
    commentWork: missing("commentWork"),
    setIssueState: missing("setIssueState"),
    markReady: missing("markReady"),
    requestReview: missing("requestReview"),
    mergePullRequest: missing("mergePullRequest"),
    rerunFailed: missing("rerunFailed"),
    sendFailingCi: missing("sendFailingCi"),
    startFromPullRequest: missing("startFromPullRequest"),
    getProject: () =>
      Promise.resolve({
        configured: false,
        project: null,
        board: null,
        problem: null,
        command: null,
      }),
    moveProjectItem: missing("moveProjectItem"),
    startImpactReport: missing("startImpactReport"),
    getImpactReport: missing("getImpactReport"),
    addToProject: missing("addToProject"),
    // A paired browser: every confirmation is given.
    confirm: () => Promise.resolve({ token: "confirmation", expires_at: 0 }),
    getBrowser: () => Promise.resolve(makeBrowserStatus()),
    pairBrowser: missing("pairBrowser"),
    newPairingCode: missing("newPairingCode"),
    listBrowsers: missing("listBrowsers"),
    revokeBrowser: missing("revokeBrowser"),
    listLinks: missing("listLinks"),
    linkWork: missing("linkWork"),
    unlinkWork: missing("unlinkWork"),
    sessionPullRequests: missing("sessionPullRequests"),
    listArtifacts: missing("listArtifacts"),
    readArtifactText: missing("readArtifactText"),
    getChanges: missing("getChanges"),
    listBranches: missing("listBranches"),
    getDiff: missing("getDiff"),
    listTree: missing("listTree"),
    readFile: missing("readFile"),
    writeFile: missing("writeFile"),
    ...routes,
    onUnauthorized(listener) {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
  const watched: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(api)) {
    if (key === "onUnauthorized" || typeof value !== "function") {
      watched[key] = value;
      continue;
    }
    const route = value as (...args: unknown[]) => unknown;
    watched[key] = (...args: unknown[]) =>
      Promise.resolve(route(...args)).catch((error: unknown) => {
        if (error instanceof HttpError && error.status === 401) {
          for (const listener of listeners) listener();
        }
        throw error;
      });
  }
  return watched as unknown as Api;
}

export const signedOut = (): HttpError => new HttpError(401, "Not signed in", false);

export const unreachable = (): HttpError => new HttpError(0, "Cannot reach the server", false);
export const notFound = (): HttpError => new HttpError(404, "session not found", true);

/** Lets promise callbacks that are already resolved run. */
export async function settle(): Promise<void> {
  for (let turn = 0; turn < 5; turn += 1) await Promise.resolve();
}

/** A promise the test settles by hand, to look at the screen while a request is in flight. */
export function deferred<T = void>() {
  let resolve: (value: T) => void = () => {};
  let reject: (reason: unknown) => void = () => {};
  const promise = new Promise<T>((onResolve, onReject) => {
    resolve = onResolve;
    reject = onReject;
  });
  return { promise, resolve, reject };
}

export const conflict = (message: string): HttpError => new HttpError(409, message, true);
export const badRequest = (message: string): HttpError => new HttpError(400, message, true);

/** A repo the home repo declares that has no clone on this machine yet. */
export const makeMissingRepo = (id: string, patch: Partial<Repo> = {}): Repo =>
  makeRepo(id, {
    path: "",
    default_branch: null,
    available: false,
    declared: true,
    url: `git@example.com:you/${id}.git`,
    ...patch,
  });
