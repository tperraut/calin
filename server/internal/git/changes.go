package git

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"calin/internal/proto"
	"calin/internal/text"
)

// binarySniff is in how many leading bytes git looks for a NUL to call a file binary. Untracked
// files are judged the same way so both kinds agree.
const binarySniff = 8000

// Changes lists every path that differs between the commit base and the files on disk in dir,
// sorted by path.
//
// One list covers commits made on top of base, staged changes, unstaged changes and untracked
// files that are not ignored. A path appears once, with line counts for its whole difference
// against base. Renames of tracked files are detected; a file moved without telling git shows as a
// deletion plus an untracked file.
//
// An untracked file has the status untracked and Added set to its line count. Binary files have
// zero counts. An untracked directory that is itself a git repository is left out: it is not a
// file.
//
// dir must be the root of a work tree; base is any revision. A [NotFoundError] when base names no
// commit.
func Changes(ctx context.Context, dir, base string) ([]proto.ChangedFile, error) {
	dir, err := workDir(dir)
	if err != nil {
		return nil, err
	}
	if base, err = requireCommit(ctx, dir, base); err != nil {
		return nil, err
	}
	tracked, err := trackedChanges(ctx, dir, base)
	if err != nil {
		return nil, err
	}
	untracked, err := readGit(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z").run()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fsError(dir, err)
	}
	defer root.Close()
	var files []proto.ChangedFile
	for name := range fields(untracked) {
		path := text.Lossy(name)
		// A trailing slash marks a nested repository.
		if strings.HasSuffix(path, "/") {
			continue
		}
		if known, listed := tracked[path]; listed {
			if known.file.Status == proto.ChangeStatusDeleted {
				if err := tracked.compareDropped(ctx, dir, known); err != nil {
					return nil, err
				}
			}
			continue
		}
		if lines, binary, ok := untrackedStats(root, path); ok {
			files = append(files, proto.ChangedFile{
				Path: path, Status: proto.ChangeStatusUntracked, Added: lines, Binary: binary,
			})
		}
	}
	return sortedFiles(append(files, tracked.files()...)), nil
}

// CommittedChanges is what the commits of branch changed since base, read in clone: the changes of
// a session whose worktree was deleted (workspace spec, section 2). Only what was committed is
// there to see. A [NotFoundError] when base or branch names no commit.
func CommittedChanges(ctx context.Context, clone, base, branch string) ([]proto.ChangedFile, error) {
	clone, base, tip, err := committedSides(ctx, clone, base, branch)
	if err != nil {
		return nil, err
	}
	out, err := readGit(ctx, clone, "diff-tree", "-r", "--raw", "--numstat", "-z", "--no-abbrev", "--find-renames",
		"--no-ext-diff", "--no-textconv", base, tip, "--").run()
	if err != nil {
		return nil, err
	}
	changed, err := parseDiff(out)
	if err != nil {
		return nil, err
	}
	return sortedFiles(changed.files()), nil
}

func committedSides(ctx context.Context, clone, base, branch string) (dir, from, tip string, err error) {
	if dir, err = workDir(clone); err != nil {
		return "", "", "", err
	}
	if from, err = requireCommit(ctx, dir, base); err != nil {
		return "", "", "", err
	}
	tip, err = requireCommit(ctx, dir, "refs/heads/"+branch)
	return dir, from, tip, err
}

func sortedFiles(files []proto.ChangedFile) []proto.ChangedFile {
	slices.SortFunc(files, func(a, b proto.ChangedFile) int { return cmp.Compare(a.Path, b.Path) })
	return files
}

func trackedChanges(ctx context.Context, dir, base string) (changedPaths, error) {
	// Base against the work tree, in one pass: `--raw` gives the status of each path and
	// `--numstat` its line counts. The plumbing command, not `git diff`: that one rewrites the
	// index to refresh it, whatever `GIT_OPTIONAL_LOCKS` says, and an agent's `git add` at the
	// same moment would fail on `index.lock`.
	out, err := readGit(ctx, dir, "diff-index", "--raw", "--numstat", "-z", "--no-abbrev", "--find-renames",
		"--no-ext-diff", "--no-textconv", base, "--").run()
	if err != nil {
		return nil, err
	}
	changed, err := parseDiff(out)
	if err != nil {
		return nil, err
	}
	return changed, changed.dropUnchanged(ctx, dir)
}

func (c changedPaths) dropUnchanged(ctx context.Context, dir string) error {
	var suspects []*changedPath
	for path, change := range c {
		switch {
		case !change.unverified:
		// Git reports no counts for a modified text file in which no line changed.
		case !change.counted:
			delete(c, path)
		// A binary file gets `-` for counts either way; only its hash can tell.
		case change.file.Binary:
			suspects = append(suspects, change)
		}
	}
	same, err := sameAsBlob(ctx, dir, suspects)
	for _, path := range same {
		delete(c, path)
	}
	return err
}

const hashBatch = 64

func sameAsBlob(ctx context.Context, dir string, suspects []*changedPath) ([]string, error) {
	var same []string
	for batch := range slices.Chunk(suspects, hashBatch) {
		git := readGit(ctx, dir, "hash-object", "--")
		for _, one := range batch {
			git.arg(one.file.Path)
		}
		done, err := git.exec()
		if err != nil {
			return nil, err
		}
		// One vanished file fails the batch. Nothing is known then, so its paths stay listed as
		// modified.
		if !done.status.Success() {
			continue
		}
		for i, id := range lines(text.Lossy(done.stdout)) {
			if i < len(batch) && id == batch[i].oldBlob {
				same = append(same, batch[i].file.Path)
			}
		}
	}
	return same, nil
}

func (c changedPaths) compareDropped(ctx context.Context, dir string, dropped *changedPath) error {
	path := dropped.file.Path
	out, err := readGit(ctx, dir).literalPathspecs().arg(
		// Keeps this porcelain command from refreshing, and so locking, the index.
		"-c", "diff.autoRefreshIndex=false",
		"diff", "--numstat", "-z", "--no-ext-diff", "--no-textconv", dropped.oldBlob, "--", path,
	).run()
	if err != nil {
		return err
	}
	counts := strings.SplitN(text.Lossy(out), "\t", 3)
	// No record at all: a text file without a changed line.
	if len(counts) < 2 {
		delete(c, path)
		return nil
	}
	now := &changedPath{
		file:    proto.ChangedFile{Path: path, Status: proto.ChangeStatusModified},
		oldBlob: dropped.oldBlob,
	}
	now.count(counts[0], counts[1])
	if now.file.Binary {
		same, err := sameAsBlob(ctx, dir, []*changedPath{now})
		if err != nil {
			return err
		}
		if len(same) > 0 {
			delete(c, path)
			return nil
		}
	}
	c[path] = now
	return nil
}

func (c changedPaths) files() []proto.ChangedFile {
	files := make([]proto.ChangedFile, 0, len(c))
	for change := range maps.Values(c) {
		files = append(files, change.file)
	}
	return files
}

func untrackedStats(root *os.Root, path string) (lines uint32, binary, ok bool) {
	info, err := root.Lstat(path)
	if err != nil {
		return 0, false, false
	}
	if isLink(info) {
		// Git would store the target path: one line, and nothing to follow.
		return 1, false, true
	}
	file, err := openRegular(root, path)
	if err != nil {
		return 0, false, false
	}
	defer file.Close()
	lines, binary, err = countLines(file)
	return lines, binary, err == nil
}

func countLines(reader io.Reader) (lines uint32, binary bool, err error) {
	chunk := make([]byte, 64*1024)
	last := byte('\n')
	for seen := 0; ; {
		n, err := reader.Read(chunk)
		if bytes.IndexByte(chunk[:min(n, max(0, binarySniff-seen))], 0) >= 0 {
			return 0, true, nil
		}
		if n > 0 {
			seen += n
			lines += uint32(bytes.Count(chunk[:n], []byte{'\n'}))
			last = chunk[n-1]
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, false, err
		}
	}
	if last != '\n' {
		lines++
	}
	return lines, false, nil
}
