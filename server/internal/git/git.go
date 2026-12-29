// Package git is everything in Calin that runs git or gh, or touches a checkout.
//
// # Model
//
//   - A clone is a repository the user registered: the root of an ordinary (non-bare) work tree.
//     [InspectClone] validates and describes it, [CloneRepo] makes one from a URL.
//   - A worktree is a `git worktree` of a clone, on the session's branch ([SessionBranchName]).
//     [CreateWorktree] and [RemoveWorktree] manage it; the branch outlives the worktree, which is
//     how a session resumes.
//   - A work directory is where a session's files are: a worktree, or the clone itself for a repo
//     attached `read` or `live`. Functions that take a dir want the root of one, and never search
//     its parents for a repository.
//   - The base is the commit a session's changes are measured against. [Changes] and
//     [DiffFile] compare it with the files on disk, so commits, staged, unstaged and untracked
//     work all count.
//   - Delivery is what follows the review: [CommitAll], [PushBranch], and [GitHub] for the pull
//     request.
//
// # Contexts
//
// What only reads follows its caller: a context that is done kills the command that runs, with
// whatever it started, and the call fails with an [IOError] that wraps the context's error. So do
// [RunSetup] and [RunCheck], whose commands a user may stop; they then end as [Cancelled].
//
// What changes something runs to its end, or to its own time limit, whoever waits for it. It only
// refuses to start when the context is done already. In a repository: [CloneRepo],
// [InitRepository], [PrepareWorktreesDir], [CreateWorktree], [RemoveWorktree], [CommitAll],
// [CommitFile], [PushBranch], [FetchBranch], [DeleteSessionBranch], [RefreshDefaultBranch],
// [SetDefaultBranch], [PullHome], [FreeBuildFolders] and [RunClean]. On GitHub: [GitHub.CreatePullRequest], [GitHub.EditBody],
// [GitHub.Comment], [GitHub.MarkReady], [GitHub.RequestReview], [GitHub.SetIssueState],
// [GitHub.RerunFailed], [GitHub.Merge], [GitHub.MoveItem] and [GitHub.AddItem]. [WriteFile] takes
// no context.
//
// # Paths
//
// A path that comes from outside is relative to the root, uses `/`, and goes through
// [ResolvePath] before anything touches the disk. Paths in results have the same form.
//
// # What this package never does
//
// Force-push, push to a default branch, amend or merge a commit, or reset or clean a checkout,
// beyond the ignored build folders [FreeBuildFolders] deletes. It deletes a branch in one place
// only, [DeleteSessionBranch]. Read-only git commands take no optional locks, so they do not get
// in the way of an agent's own git in the same work tree.
//
// # Absent values
//
// A branch or commit a function does not find is "", which is never the name of one. Fields and
// parameters that may be absent are pointers.
package git
