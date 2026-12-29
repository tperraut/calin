package manager

import (
	"fmt"
	"strings"

	"calin/internal/proto"
)

const (
	blockPrefix  = "<!-- calin:begin"
	blockBegin   = blockPrefix + " (Calin rewrites this block each time the session is shipped; write outside it) -->"
	blockRelated = "<!-- calin:related -->"
	blockIssue   = "<!-- calin:issue -->"
	blockEnd     = "<!-- calin:end -->"
)

type relatedPull struct{ name, url string }

func describe(current string, body *string, issue string, related []relatedPull) string {
	before, inside, after := descriptionParts(current)
	text, _, _ := strings.Cut(inside, blockIssue)
	text, _, _ = strings.Cut(text, blockRelated)
	if body != nil {
		text = strings.ReplaceAll(*body, "<!-- calin:", "<!-- calin ")
	}
	var parts []string
	if text = strings.TrimSpace(text); text != "" {
		parts = append(parts, text+"\n")
	}
	if issue != "" {
		parts = append(parts, blockIssue+"\n"+issue+"\n")
	}
	if len(related) > 0 {
		var links strings.Builder
		links.WriteString(blockRelated + "\n### Related pull requests\n\n")
		for _, link := range related {
			fmt.Fprintf(&links, "- %s: %s\n", link.name, link.url)
		}
		parts = append(parts, links.String())
	}
	return before + blockBegin + "\n" + strings.Join(parts, "\n") + blockEnd + after
}

func descriptionParts(current string) (before, inside, after string) {
	before, rest, found := strings.Cut(current, blockPrefix)
	_, rest, opened := strings.Cut(rest, "-->")
	inside, after, closed := strings.Cut(rest, blockEnd)
	if !found || !opened || !closed {
		before, inside, after = "", "", ""
		if !isBlank(current) {
			after = "\n\n" + current
		}
	}
	return before, inside, after
}

func sameDescription(a, b string) bool {
	plain := func(text string) string { return strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")) }
	return plain(a) == plain(b)
}

func issueLine(issue *proto.IssueRef, repoID string) string {
	if issue == nil {
		return ""
	}
	if issue.RepoID == repoID {
		return fmt.Sprintf("Closes #%d", issue.Number)
	}
	return "Issue: " + issue.URL
}

func commitMessage(title, id string) string { return title + "\n\nCalin-Session: " + id + "\n" }
