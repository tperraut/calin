package git

import (
	"context"
	"strings"

	"calin/internal/files"
	"calin/internal/text"
)

type CloneInfo struct {
	// Root of the work tree, canonical.
	Root string

	// Head is the commit `HEAD` is at. Absent in a repository without commits.
	Head *string

	// Branch is the checked-out one. Absent when `HEAD` is detached.
	Branch *string

	// DefaultBranch is the one `origin/HEAD` points to, else the checked-out branch.
	DefaultBranch *string

	// RemoteURL is the URL of the `origin` remote, as configured.
	RemoteURL *string
}

func present(name string) *string {
	if name == "" {
		return nil
	}
	return &name
}

// InspectClone checks that path is the root of a git work tree and describes it.
//
// A subdirectory of a work tree, a bare repository, the inside of a `.git` directory and a path
// that is not a directory are all a [NotARepositoryError]. A linked worktree is a root too.
func InspectClone(ctx context.Context, path string) (CloneInfo, error) {
	root, err := workTreeRoot(ctx, path)
	if err != nil {
		return CloneInfo{}, err
	}
	head, err := resolveCommit(ctx, root, "HEAD")
	if err != nil {
		return CloneInfo{}, err
	}
	branch, err := checkedOutBranch(ctx, root)
	if err != nil {
		return CloneInfo{}, err
	}
	defaultBranch, err := remoteHeadBranch(ctx, root, "origin")
	if err != nil {
		return CloneInfo{}, err
	}
	if defaultBranch == "" {
		defaultBranch = branch
	}
	info := CloneInfo{Root: root, Head: present(head), Branch: present(branch), DefaultBranch: present(defaultBranch)}
	url, known, err := remoteURL(ctx, root, "origin")
	if known {
		info.RemoteURL = &url
	}
	return info, err
}

func workTreeRoot(ctx context.Context, path string) (string, error) {
	root, err := files.Canonicalize(path)
	if err != nil {
		return "", &NotARepositoryError{path, text.OSError(err)}
	}
	if !isDir(root) {
		return "", &NotARepositoryError{path, "not a directory"}
	}
	out, err := readGit(ctx, root, "rev-parse", "--is-bare-repository", "--is-inside-work-tree", "--show-prefix").
		discoverParents().text()
	if err != nil {
		return "", err
	}
	bare, rest, _ := strings.Cut(out, "\n")
	inWorkTree, prefix, _ := strings.Cut(rest, "\n")
	switch {
	case bare == "true":
		return "", &NotARepositoryError{path, "it is a bare repository"}
	case inWorkTree != "true":
		return "", &NotARepositoryError{path, "it is inside a git directory"}
	case prefix != "":
		return "", &NotARepositoryError{path, "it is a subdirectory of a work tree, not its root"}
	}
	return root, nil
}

func checkedOutBranch(ctx context.Context, dir string) (string, error) {
	return symbolicRef(ctx, dir, "HEAD", "refs/heads/")
}

func remoteHeadBranch(ctx context.Context, dir, remote string) (string, error) {
	prefix := "refs/remotes/" + remote + "/"
	return symbolicRef(ctx, dir, prefix+"HEAD", prefix)
}

func symbolicRef(ctx context.Context, dir, ref, prefix string) (string, error) {
	name, _, err := readGit(ctx, dir, "symbolic-ref", "--quiet", ref).probe()
	branch, under := strings.CutPrefix(name, prefix)
	if !under {
		return "", err
	}
	return branch, err
}

func remoteURL(ctx context.Context, dir, remote string) (string, bool, error) {
	return readGit(ctx, dir, "config", "--get", "remote."+remote+".url").probe()
}

// HeadCommit is the commit `HEAD` of dir is at: the base for a repo edited in place.
//
// dir must be the root of a work tree. A repository without commits is a [ConflictError], since
// nothing can be measured against it yet.
func HeadCommit(ctx context.Context, dir string) (string, error) {
	dir, err := workDir(dir)
	if err != nil {
		return "", err
	}
	return headOf(ctx, dir)
}

func headOf(ctx context.Context, dir string) (string, error) {
	head, err := resolveCommit(ctx, dir, "HEAD")
	if err == nil && head == "" {
		err = conflict("%s has no commits yet", dir)
	}
	return head, err
}

// Version checks that git can be started, before anything is written that would need it.
func Version(ctx context.Context) (string, error) {
	out, err := readGit(ctx, "/", "--version").run()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(text.Lossy(out)), nil
}

// InitRepository makes the existing folder dir a git repository on `main`, with no commit. It is
// never asked of a folder that is one already.
func InitRepository(ctx context.Context, dir string) error {
	op, err := begin(ctx)
	if err != nil {
		return err
	}
	dir, err = workDir(dir)
	if err != nil {
		return err
	}
	_, err = writeGit(op, dir, "init", "--quiet", "-b", "main", ".").run()
	return err
}

// CommonDir is the git directory that dir, the root of a work tree, shares with every other
// worktree of its clone. Canonical.
func CommonDir(ctx context.Context, dir string) (string, error) {
	dir, err := workDir(dir)
	if err != nil {
		return "", err
	}
	name, err := readGit(ctx, dir, "rev-parse", "--git-common-dir").text()
	if err != nil {
		return "", err
	}
	common, err := files.Canonicalize(joinFrom(dir, name))
	if err != nil {
		return "", fsError(name, err)
	}
	return common, nil
}
