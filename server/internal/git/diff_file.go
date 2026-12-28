package git

import (
	"context"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"calin/internal/proto"
	"calin/internal/text"
)

// DiffFile gives both sides of one changed file: its content at base and on disk.
//
// path is the file's current path, and oldPath the one it had at base when it was renamed; pass
// both from the [proto.ChangedFile] that [Changes] returned. Both go through the path-safety
// rules.
//
//   - A side that does not exist is absent: Old for a new file, New for a deleted one. A
//     [NotFoundError] when neither exists.
//   - A side with a NUL byte or invalid UTF-8 sets Binary.
//   - A side larger than limit bytes sets TooLarge.
//   - When either flag is set, both sides are absent.
//
// A link is never followed: its side is the target path, as git stores it. A submodule counts as
// binary.
func DiffFile(ctx context.Context, dir, base, path string, oldPath *string, limit uint64) (proto.FileDiff, error) {
	dir, err := workDir(dir)
	if err != nil {
		return proto.FileDiff{}, err
	}
	if base, err = requireCommit(ctx, dir, base); err != nil {
		return proto.FileDiff{}, err
	}
	at, err := resolveNoFollow(dir, path)
	if err != nil {
		return proto.FileDiff{}, err
	}
	diff, oldRel, err := newDiff(at.rel, oldPath)
	if err != nil {
		return proto.FileDiff{}, err
	}
	old, err := committedSide(ctx, dir, base, oldRel, limit)
	if err != nil {
		return proto.FileDiff{}, err
	}
	now, err := diskSide(at, path, limit)
	if err != nil {
		return proto.FileDiff{}, err
	}
	if old.kind == sideAbsent && now.kind == sideAbsent {
		return proto.FileDiff{}, &NotFoundError{path + " exists neither at the base nor on disk"}
	}
	return diff.with(old, now), nil
}

// DiffCommittedFile is [DiffFile] between base and the tip of branch, read in clone.
func DiffCommittedFile(ctx context.Context, clone, base, branch, path string, oldPath *string, limit uint64) (proto.FileDiff, error) {
	clone, base, tip, err := committedSides(ctx, clone, base, branch)
	if err != nil {
		return proto.FileDiff{}, err
	}
	rel, err := cleanRel(path)
	if err != nil {
		return proto.FileDiff{}, err
	}
	diff, oldRel, err := newDiff(rel, oldPath)
	if err != nil {
		return proto.FileDiff{}, err
	}
	old, err := committedSide(ctx, clone, base, oldRel, limit)
	if err != nil {
		return proto.FileDiff{}, err
	}
	now, err := committedSide(ctx, clone, tip, rel, limit)
	if err != nil {
		return proto.FileDiff{}, err
	}
	if old.kind == sideAbsent && now.kind == sideAbsent {
		return proto.FileDiff{}, &NotFoundError{path + " exists neither at the base nor on the branch"}
	}
	return diff.with(old, now), nil
}

type fileDiff proto.FileDiff

// newDiff is the diff of rel without its sides, and the path rel had at the base.
func newDiff(rel string, oldPath *string) (fileDiff, string, error) {
	if oldPath == nil {
		return fileDiff{Path: rel}, rel, nil
	}
	oldRel, err := cleanRel(*oldPath)
	return fileDiff{Path: rel, OldPath: &oldRel}, oldRel, err
}

// with sets both sides: no text on either as soon as one is binary or too large.
func (d fileDiff) with(old, now side) proto.FileDiff {
	d.TooLarge = old.kind == sideTooLarge || now.kind == sideTooLarge
	d.Binary = old.kind == sideBinary || now.kind == sideBinary
	if !d.TooLarge && !d.Binary {
		if old.kind == sideText {
			d.Old = &old.text
		}
		if now.kind == sideText {
			d.New = &now.text
		}
	}
	return proto.FileDiff(d)
}

// side is one side of a diff.
type side struct {
	kind sideKind
	text string
}

type sideKind int

const (
	sideAbsent sideKind = iota
	sideText
	sideBinary
	sideTooLarge
)

func sideOf(content []byte) side {
	if text, ok := decode(content); ok {
		return side{sideText, text}
	}
	return side{kind: sideBinary}
}

// committedSide is the content of rel in the tree of commit.
func committedSide(ctx context.Context, dir, commit, rel string, limit uint64) (side, error) {
	if rel == "" {
		return side{}, nil
	}
	out, err := readGit(dir, "ls-tree", "-z", "--format=%(objecttype) %(objectname) %(objectsize)", commit, "--", rel).
		literalPathspecs().run(ctx)
	if err != nil {
		return side{}, err
	}
	entry := strings.Split(strings.TrimRight(text.Lossy(out), "\x00"), " ")
	switch {
	case entry[0] == "blob" && len(entry) >= 3:
		// An unreadable size can only mean a blob too big to count.
		if size, err := strconv.ParseUint(strings.TrimSpace(entry[2]), 10, 64); err != nil || size > limit {
			return side{kind: sideTooLarge}, nil
		}
		content, err := readGit(dir, "cat-file", "blob", entry[1]).run(ctx)
		return sideOf(content), err
	// A submodule: a commit of another repository, not content.
	case entry[0] == "commit":
		return side{kind: sideBinary}, nil
	}
	// Not in the commit, or a directory there.
	return side{}, nil
}

// diskSide is the content at a path whose last component has not been resolved.
func diskSide(at resolved, path string, limit uint64) (side, error) {
	info, err := lstat(at.abs)
	switch {
	case err != nil:
		return side{}, err
	case info == nil || info.IsDir():
		return side{}, nil
	case isLink(info):
		// What git stores for a link, and it never reads through it.
		target, err := at.readlink()
		if err != nil {
			return side{}, useError(path, at, err)
		}
		if !utf8.ValidString(target) {
			return side{kind: sideBinary}, nil
		}
		return side{sideText, target}, nil
	case !info.Mode().IsRegular():
		// A socket or a pipe: nothing to show, and opening one could block.
		return side{kind: sideBinary}, nil
	case uint64(info.Size()) > limit:
		return side{kind: sideTooLarge}, nil
	}
	file, err := at.open()
	if os.IsNotExist(err) {
		return side{}, nil
	}
	if err != nil {
		return side{}, useError(path, at, err)
	}
	defer file.Close()
	content, fits, err := readCapped(file, limit)
	if err != nil {
		return side{}, fsError(at.abs, err)
	}
	if !fits {
		// It grew past the limit between the two looks.
		return side{kind: sideTooLarge}, nil
	}
	return sideOf(content), nil
}
