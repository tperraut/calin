package git

import (
	"slices"
	"strings"
)

// MergesPullRequest tells whether a shell command asks GitHub to merge a pull request, whatever
// GitHub answered (docs/specs/2026-11-29-github-work.md, section 4).
func MergesPullRequest(command string) bool {
	merges := false
	VisitShellCommands(command, func(program string, args []string) {
		merges = merges || program == "gh" && ghMerges(args)
	})
	return merges
}

func ghMerges(args []string) bool {
	_, words := ghWords(args)
	if len(words) < 2 {
		return false
	}
	switch words[0] {
	case "pr":
		return words[1] == "merge"
	case "api":
		call := readAPICall(words[1:])
		if call.endpoint == "graphql" {
			return slices.ContainsFunc(words, func(word string) bool { return strings.Contains(word, "mergePullRequest") })
		}
		parts := strings.Split(strings.TrimLeft(call.endpoint, "/"), "/")
		return call.method == "PUT" && len(parts) == 6 && parts[0] == "repos" && parts[3] == "pulls" && parts[5] == "merge"
	}
	return false
}
