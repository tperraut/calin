package git

import "strings"

const (
	branchPrefix = "calin/"
	maxSlug      = 40
	idChars      = 6
)

// SessionBranchName is the branch a session works on, in every repo it is attached to:
// `calin/<slug>-<last 6 characters of the id, lowercased>`.
//
// The slug is the title reduced to lowercase ASCII letters and digits, with every run of anything
// else turned into one hyphen, cut to 40 characters. A title with nothing usable gives `session`.
// Only letters and digits of the id are used, so the result is a valid ref name whatever the input.
func SessionBranchName(title, sessionID string) string {
	return withSuffix(branchPrefix+slug(title), idEnd(sessionID))
}

// IsSessionBranch is true when branch is a name [SessionBranchName] gives for this session,
// whatever title it was given then. A session started from a pull request works on that pull
// request's branch, which is never one (workspace spec, section 2, "Cleaning up merged work").
func IsSessionBranch(branch, sessionID string) bool {
	end := idEnd(sessionID)
	rest, ours := strings.CutPrefix(branch, branchPrefix)
	name, same := strings.CutSuffix(rest, "-"+end)
	return ours && same && end != "" && name != "" &&
		strings.Trim(name, "abcdefghijklmnopqrstuvwxyz0123456789-") == ""
}

// SessionFolderName is the folder of the session's worktree inside a repo's `.worktrees/`
// (workspace spec, section 2): `<slug>-<the whole id, lowercased>`, only `a-z`, `0-9` and `-`.
// With the whole id, two sessions never share a folder even when their branch names collide.
func SessionFolderName(title, sessionID string) string {
	return withSuffix(slug(title), idLetters(sessionID))
}

// SessionFolderSuffix is the end of the session's folder names: `-<the whole id, lowercased>`.
func SessionFolderSuffix(sessionID string) string {
	return withSuffix("", idLetters(sessionID))
}

func slug(title string) string {
	var slug []byte
	for _, r := range title {
		if len(slug) == maxSlug {
			break
		}
		if c, ok := lowerAlphanumeric(r); ok {
			slug = append(slug, c)
		} else if len(slug) > 0 && slug[len(slug)-1] != '-' {
			slug = append(slug, '-')
		}
	}
	if trimmed := strings.TrimRight(string(slug), "-"); trimmed != "" {
		return trimmed
	}
	return "session"
}

func lowerAlphanumeric(r rune) (byte, bool) {
	switch {
	case 'a' <= r && r <= 'z', '0' <= r && r <= '9':
		return byte(r), true
	case 'A' <= r && r <= 'Z':
		return byte(r) + 'a' - 'A', true
	}
	return 0, false
}

// idLetters is the id's letters and digits, lowercased.
func idLetters(sessionID string) string {
	var letters []byte
	for _, r := range sessionID {
		if c, ok := lowerAlphanumeric(r); ok {
			letters = append(letters, c)
		}
	}
	return string(letters)
}

func idEnd(sessionID string) string {
	letters := idLetters(sessionID)
	return letters[max(0, len(letters)-idChars):]
}

func withSuffix(base, suffix string) string {
	if suffix == "" {
		return base
	}
	return base + "-" + suffix
}
