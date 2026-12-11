// Builders for GitHub work (issues, pull requests, checks, runs), shared by the test files.
// Never imported by the app.
import type { CiCheck } from "../gen/CiCheck";
import type { CiRun } from "../gen/CiRun";
import type { LinkedSession } from "../gen/LinkedSession";
import type { PullRequestDetail } from "../gen/PullRequestDetail";
import type { PullRequestFileDiff } from "../gen/PullRequestFileDiff";
import type { WorkIssue } from "../gen/WorkIssue";
import type { WorkPullRequest } from "../gen/WorkPullRequest";

export const HEAD_SHA = "ca11000000000000000000000000000000000007";

export const makeLinkedSession = (
  id: string,
  patch: Partial<LinkedSession> = {},
): LinkedSession => ({
  session_id: id,
  title: `Task ${id}`,
  status: "running",
  origin: "opened",
  ...patch,
});

export const makeWorkPull = (
  repoId: string,
  number: number,
  patch: Partial<WorkPullRequest> = {},
): WorkPullRequest => ({
  repo_id: repoId,
  number,
  title: `Pull ${number}`,
  state: "open",
  author: "octocat",
  updated_at: 1000,
  url: `https://github.com/acme/${repoId}/pull/${number}`,
  branch: `fix/${number}`,
  base: "main",
  checks: "passing",
  review: "none",
  sessions: [],
  repository: `acme/${repoId}`,
  ...patch,
});

export const makeWorkIssue = (
  repoId: string,
  number: number,
  patch: Partial<WorkIssue["issue"]> = {},
  sessions: LinkedSession[] = [],
): WorkIssue => ({
  repo_id: repoId,
  issue: {
    number,
    title: `Issue ${number}`,
    state: "open",
    labels: ["bug"],
    author: "octocat",
    updated_at: 1000,
    url: `https://github.com/acme/${repoId}/issues/${number}`,
    ...patch,
  },
  sessions,
});

export const makeCiCheck = (name: string, state: CiCheck["state"] = "success"): CiCheck => ({
  name,
  workflow: "CI",
  state,
  url: null,
});

export const makeCiRun = (repoId: string, id: number, patch: Partial<CiRun> = {}): CiRun => ({
  repo_id: repoId,
  id,
  workflow: "CI",
  title: "A run",
  branch: "fix/7",
  sha: "abcdef0",
  event: "pull_request",
  state: "failure",
  url: `https://github.com/acme/${repoId}/actions/runs/${id}`,
  updated_at: 1000,
  pull_request: null,
  sessions: [],
  ...patch,
});

export const makeFileDiff = (
  path: string,
  patch: Partial<PullRequestFileDiff> = {},
): PullRequestFileDiff => ({
  path,
  status: "modified",
  added: 1,
  removed: 1,
  binary: false,
  patch: "@@ -1,2 +1,2 @@\n keep\n-old\n+new\n",
  ...patch,
});

export const makePullDetail = (
  pull: WorkPullRequest,
  patch: Partial<PullRequestDetail> = {},
): PullRequestDetail => ({
  pull_request: pull,
  body: "What it does.",
  comments: [],
  reviews: [],
  review_requests: [],
  checks: [],
  files: [],
  additions: 0,
  deletions: 0,
  head_sha: HEAD_SHA,
  allowed_merge_methods: ["merge", "squash", "rebase"],
  ...patch,
});
