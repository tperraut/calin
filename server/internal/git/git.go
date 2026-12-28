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
// A context that is done kills the command that runs, with whatever it started, and the call
// fails with an [IOError] that wraps the context's error. A command that changes a repository
// stops where it stands, so give those a context that outlives a request.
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
