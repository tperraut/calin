package server

import (
	"context"

	"calin/internal/proto"
)

const sessionPath = apiRoot + "/sessions/{id}"
const repoPath = sessionPath + "/repos/{session_repo_id}"
const pullPath = apiRoot + "/repos/{id}/pull-requests/{number}"

var manageRoutes = []route{
	{"GET", apiRoot + "/settings", signedIn, (*request).getSettings},
	{"PUT", apiRoot + "/settings", paired, (*request).updateSettings},
	{"GET", apiRoot + "/update", signedIn, (*request).getUpdate},
	{"POST", apiRoot + "/update/check", paired, (*request).checkForUpdate},
	{"POST", apiRoot + "/update", confirmed, (*request).applyUpdate},
	{"GET", apiRoot + "/repos", signedIn, (*request).listRepos},
	{"POST", apiRoot + "/repos", signedIn, (*request).registerRepo},
	{"POST", apiRoot + "/repos/refresh", signedIn, (*request).refreshRepos},
	{"POST", apiRoot + "/repos/{id}/clone", signedIn, (*request).cloneRepo},
	{"DELETE", apiRoot + "/repos/{id}", signedIn, (*request).removeRepo},
	{"GET", apiRoot + "/repos/{id}/branches", signedIn, (*request).repoBranches},
	{"PUT", apiRoot + "/repos/{id}/default-branch", paired, (*request).setDefaultBranch},
	{"POST", apiRoot + "/repos/{id}/default-branch/refresh", paired, (*request).refreshDefaultBranch},
	{"GET", apiRoot + "/repo-sets", signedIn, (*request).listRepoSets},
	{"PUT", apiRoot + "/repos/{id}/settings", paired, (*request).setRepoSettings},
	{"GET", apiRoot + "/repo-proposals", signedIn, (*request).repoProposals},
	{"POST", apiRoot + "/repo-proposals/{id}/accept", paired, (*request).acceptRepoProposal},
	{"DELETE", apiRoot + "/repo-proposals/{id}", paired, (*request).rejectRepoProposal},
	{"GET", apiRoot + "/folders", paired, (*request).listFolders},
	{"POST", apiRoot + "/home/preview", paired, (*request).previewHome},
	{"POST", apiRoot + "/home/init", paired, (*request).setUpHome},
	{"POST", apiRoot + "/home/scan", paired, (*request).scanFolder},
	{"POST", apiRoot + "/home/repos", paired, (*request).addRepos},
	{"GET", apiRoot + "/home/status", signedIn, (*request).homeStatus},
	{"POST", apiRoot + "/home/commit", confirmed, (*request).commitHome},
	{"GET", apiRoot + "/home/pull", signedIn, (*request).homePullStatus},
	{"POST", apiRoot + "/home/pull", paired, (*request).pullHome},
	{"GET", apiRoot + "/repos/{id}/issues", signedIn, (*request).listIssues},
	{"GET", apiRoot + "/repos/{id}/issues/{number}", signedIn, (*request).getIssue},
	{"GET", apiRoot + "/links", signedIn, (*request).listLinks},
	{"GET", apiRoot + "/work/issues", signedIn, (*request).workIssues},
	{"GET", apiRoot + "/work/pull-requests", signedIn, (*request).workPullRequests},
	{"GET", apiRoot + "/work/runs", signedIn, (*request).workRuns},
	{"GET", apiRoot + "/project", signedIn, (*request).project},
	{"POST", apiRoot + "/project/items", confirmed, (*request).addToProject},
	{"POST", apiRoot + "/project/items/{item_id}/status", confirmed, (*request).moveProjectItem},
	{"GET", pullPath, signedIn, (*request).pullRequest},
	{"GET", pullPath + "/diff", signedIn, (*request).pullRequestDiff},
	{"POST", apiRoot + "/repos/{id}/issues/{number}/comments", confirmed, (*request).commentIssue},
	{"POST", apiRoot + "/repos/{id}/issues/{number}/state", confirmed, (*request).issueState},
	{"POST", pullPath + "/comments", confirmed, (*request).commentPullRequest},
	{"POST", pullPath + "/ready", confirmed, (*request).markReady},
	{"POST", pullPath + "/reviewers", confirmed, (*request).requestReview},
	{"POST", pullPath + "/merge", confirmed, (*request).merge},
	{"POST", pullPath + "/send-ci", paired, (*request).sendCI},
	{"POST", pullPath + "/sessions", paired, (*request).pullRequestSession},
	{"POST", apiRoot + "/repos/{id}/runs/{run_id}/rerun", confirmed, (*request).rerun},
	{"POST", pullPath + "/impact", paired, (*request).startImpact},
	{"GET", apiRoot + "/usage", signedIn, (*request).usage},
	{"GET", apiRoot + "/usage/limits", signedIn, (*request).limits},
	{"GET", apiRoot + "/usage/sessions/{id}", signedIn, (*request).sessionUsage},
	{"GET", apiRoot + "/runners", signedIn, (*request).runners},
	{"GET", apiRoot + "/roles/defaults", signedIn, (*request).defaultRoles},
	{"GET", apiRoot + "/roles/{name}/prompt", signedIn, (*request).rolePrompt},
	{"GET", apiRoot + "/catalog", signedIn, (*request).catalog},
	{"GET", apiRoot + "/catalog/file", signedIn, (*request).catalogFile},
	{"GET", apiRoot + "/automations", signedIn, (*request).listAutomations},
	{"POST", apiRoot + "/automations", paired, (*request).createAutomation},
	{"GET", apiRoot + "/automations/cron", signedIn, (*request).cronPreview},
	{"GET", apiRoot + "/automations/{id}", signedIn, (*request).getAutomation},
	{"PUT", apiRoot + "/automations/{id}", paired, (*request).updateAutomation},
	{"DELETE", apiRoot + "/automations/{id}", signedIn, (*request).deleteAutomation},
	{"POST", apiRoot + "/automations/{id}/run", paired, (*request).runAutomation},
	{"GET", apiRoot + "/automations/{id}/runs", signedIn, (*request).automationRuns},
	{"GET", apiRoot + "/workflows", signedIn, (*request).workflows},
	{"POST", apiRoot + "/workflows/check", signedIn, (*request).checkWorkflow},
	{"GET", apiRoot + "/workflows/{id}/source", signedIn, (*request).workflowSource},
	{"PUT", apiRoot + "/workflows/{id}", confirmed, (*request).saveWorkflow},
	{"GET", apiRoot + "/worktrees", signedIn, (*request).worktrees},
	{"POST", apiRoot + "/worktrees/remove", confirmed, (*request).removeWorktrees},
	{"GET", apiRoot + "/worktrees/cleanup", signedIn, (*request).cleanupPlan},
	{"POST", apiRoot + "/worktrees/cleanup", confirmed, (*request).cleanUp},
	{"POST", apiRoot + "/attachments", signedIn, upload((*request).uploadAttachment)},
	{"DELETE", apiRoot + "/attachments/{id}", confirmed, (*request).unstageAttachment},
	{"GET", apiRoot + "/github/attachments/{id}", paired, (*request).githubAttachment},
	{"GET", apiRoot + "/sessions", signedIn, (*request).listSessions},
	{"POST", apiRoot + "/sessions", paired, (*request).createSession},
	{"GET", sessionPath, signedIn, (*request).getSession},
	{"GET", sessionPath + "/conversation", paired, (*request).conversation},
	{"POST", sessionPath + "/messages", paired, (*request).sendMessage},
	{"POST", sessionPath + "/inputs/{input_id}/withdraw", paired, (*request).withdrawMessage},
	{"POST", sessionPath + "/interrupt", signedIn, (*request).interruptSession},
	{"POST", sessionPath + "/stop", signedIn, (*request).stopSession},
	{"POST", sessionPath + "/resume", paired, (*request).resumeSession},
	{"POST", sessionPath + "/archive", paired, (*request).archiveSession},
	{"POST", sessionPath + "/unarchive", paired, (*request).unarchiveSession},
	{"PUT", sessionPath + "/model", paired, (*request).setModel},
	{"PUT", sessionPath + "/todo", paired, (*request).setTodo},
	{"PUT", sessionPath + "/effort", paired, (*request).setEffort},
	{"PUT", sessionPath + "/auto-resume", paired, (*request).setAutoResume},
	{"PUT", sessionPath + "/advisor", paired, (*request).setAdvisor},
	{"PUT", sessionPath + "/title", paired, (*request).renameSession},
	{"POST", sessionPath + "/pin", signedIn, (*request).pinSession},
	{"POST", sessionPath + "/unpin", signedIn, (*request).unpinSession},
	{"POST", sessionPath + "/permissions/{request_id}", paired, (*request).resolvePermission},
	{"POST", sessionPath + "/questions/{question_id}", paired, (*request).answerQuestion},
	{"GET", sessionPath + "/pull-requests", signedIn, (*request).sessionPullRequests},
	{"POST", sessionPath + "/links", signedIn, (*request).link},
	{"DELETE", sessionPath + "/links", signedIn, (*request).unlink},
	{"GET", sessionPath + "/report", signedIn, (*request).impactReport},
	{"GET", sessionPath + "/graph", signedIn, (*request).sessionGraph},
	{"GET", sessionPath + "/team", signedIn, (*request).sessionTeam},
	{"GET", sessionPath + "/timeline", signedIn, (*request).sessionTimeline},
	{"GET", sessionPath + "/workflow", signedIn, (*request).sessionWorkflow},
	{"POST", repoPath + "/setup", signedIn, (*request).rerunSetup},
	{"POST", repoPath + "/worktree", signedIn, (*request).restoreWorktree},
	{"POST", sessionPath + "/repos", signedIn, (*request).attachRepo},
	{"GET", sessionPath + "/changes", signedIn, (*request).sessionChanges},
	{"GET", sessionPath + "/artifacts", signedIn, (*request).sessionArtifacts},
	{"GET", sessionPath + "/artifacts/file", signedIn, (*request).artifactFile},
	{"GET", sessionPath + "/attachments/{attachment_id}", signedIn, (*request).getAttachment},
	{"DELETE", sessionPath + "/attachments/{attachment_id}", confirmed, (*request).deleteAttachment},
	{"GET", repoPath + "/branches", signedIn, (*request).comparisonBranches},
	{"GET", repoPath + "/diff", signedIn, (*request).fileDiff},
	{"GET", repoPath + "/tree", signedIn, (*request).tree},
	{"GET", repoPath + "/file", signedIn, (*request).readFile},
	{"PUT", repoPath + "/file", signedIn, (*request).writeFile},
}

func (r *request) change() context.Context { return context.WithoutCancel(r.Context()) }
func (r *request) id() string              { return r.PathValue("id") }

func result(code int, value proto.Message, err error) response {
	if err != nil {
		return coreFailure(err)
	}
	if value == nil {
		return response{code: code}
	}
	return jsonResponse(code, value)
}

func ok(value proto.Message, err error) response { return result(200, value, err) }
func accepted(err error) response                { return result(202, nil, err) }
func noContent(err error) response               { return result(204, nil, err) }

func listResult[T any, P interface {
	*T
	proto.Message
}](items []T, err error) response {
	if err != nil {
		return coreFailure(err)
	}
	return jsonList(pointers[T, P](items))
}

func pointers[T any, P interface{ *T }](items []T) []P {
	list := make([]P, len(items))
	for i := range items {
		list[i] = &items[i]
	}
	return list
}
