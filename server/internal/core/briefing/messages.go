package briefing

import (
	"calin/internal/proto"
	"fmt"
	"strings"
)

type ReportedBranch struct {
	Repo, Branch string
	Ahead        *uint32
	Dirty        bool
}

func DispatchText(parent, brief string) string {
	return fmt.Sprintf("[Calin] Brief from the session that dispatched you (\"%s\"). It was written by that session's agent, not by the user.\n\n%s", parent, brief)
}
func ReportText(title, status, body string, branches []ReportedBranch) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Calin] Report from child session \"%s\" (%s)\n\n%s\n", title, status, body)
	if len(branches) == 0 {
		return b.String()
	}
	b.WriteString("\nBranches of the child session:\n")
	for _, r := range branches {
		ahead := "commits not counted"
		if r.Ahead != nil {
			switch *r.Ahead {
			case 0:
				ahead = "no commits ahead of its base, so there is nothing to merge"
			case 1:
				ahead = "1 commit ahead of its base"
			default:
				ahead = fmt.Sprintf("%d commits ahead of its base", *r.Ahead)
			}
		}
		fmt.Fprintf(&b, "- %s: branch `%s`, %s.", r.Repo, r.Branch, ahead)
		if r.Ahead == nil || *r.Ahead != 0 {
			fmt.Fprintf(&b, " Bring it in with `git merge %s` from your worktree of %s.", r.Branch, r.Repo)
		}
		if r.Dirty {
			b.WriteString(" Its worktree also holds uncommitted changes, which a merge does not bring.")
		}
		b.WriteByte('\n')
	}
	return b.String()
}
func ChildFailedReport(reason string, said *string) string {
	return endedReport("This child session failed: "+strings.TrimRight(strings.TrimSpace(reason), ".")+".", said)
}
func ChildStoppedReport(said *string) string {
	return endedReport("This child session was stopped before it finished.", said)
}
func endedReport(what string, said *string) string {
	if said != nil && strings.TrimSpace(*said) != "" {
		return what + "\n\nBefore that, it said:\n\n" + strings.TrimSpace(*said)
	}
	return what + " It did not report."
}
func NoteFromChild(title, id, body string) string {
	return fmt.Sprintf("[Calin] Note from child session \"%s\" (id %s)\n\n%s", title, id, body)
}
func NoteFromParent(title, body string) string {
	return fmt.Sprintf("[Calin] Note from the session that dispatched you (\"%s\")\n\n%s", title, body)
}
func NoteFromTeam(title, id, body string) string {
	return fmt.Sprintf("[Calin] Note from \"%s\" (session %s) of your team\n\n%s", title, id, body)
}
func QuestionFrom(title, id, body string) string {
	return fmt.Sprintf("[Calin] Question from \"%s\" (session %s) of your team. Answer it with send_message to `%s`.\n\n%s", title, id, id, body)
}
func AnswerText(answer string) string { return "[Calin] The user answered: " + answer }

type WorkflowChild struct {
	Label    string
	Failed   bool
	Branches [][2]string
}

func WorkflowChildrenNote(node string, children []WorkflowChild) *string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Calin] The workflow step `%s` ran in child sessions, each on branches of its own:\n", node)
	found := false
	for _, c := range children {
		var places []string
		for _, p := range c.Branches {
			found = true
			places = append(places, p[0]+" on branch `"+p[1]+"`")
		}
		if len(places) == 0 {
			places = append(places, "no branch")
		}
		label := c.Label
		if c.Failed {
			label += " (failed)"
		}
		fmt.Fprintf(&b, "- %s: %s\n", label, strings.Join(places, ", "))
	}
	if !found {
		return nil
	}
	b.WriteString("Bring a branch in with `git merge <branch>` from your worktree of that repository.")
	return new(b.String())
}
func AttachNote(r AttachedRepo) string {
	return fmt.Sprintf("[Calin] The user attached the repository `%s` to this session in %s mode. It is at %s%s", r.Name, r.Mode, r.Path, Branches(r.Known))
}
func WithNotes(notes []string, text string) string {
	if len(notes) == 0 {
		return text
	}
	return strings.Join(notes, "\n") + "\n\n" + text
}
func IssueContext(d proto.IssueDetail) string {
	fence := func(s string) string {
		return strings.ReplaceAll(strings.TrimSpace(s), "</github-issue>", "</github-issue >")
	}
	body := fence(d.Body)
	if body == "" {
		body = "(The issue has no description.)"
	}
	return fmt.Sprintf("[Calin] This session works on GitHub issue #%d: %s\n\n<github-issue>\n# %s\n\n%s\n</github-issue>", d.Issue.Number, d.Issue.URL, fence(d.Issue.Title), body)
}
func IssuesContext(issues []proto.IssueDetail) string {
	var sections []string
	if len(issues) > 1 {
		sections = append(sections, fmt.Sprintf("[Calin] This session works on %d GitHub issues, given below in order.", len(issues)))
	}
	for _, i := range issues {
		sections = append(sections, IssueContext(i))
	}
	return strings.Join(sections, "\n\n")
}
func WithContext(prompt string, context *string) string {
	if context == nil || *context == "" {
		return prompt
	}
	return prompt + "\n\n" + *context
}

type File struct {
	Path       string
	Attachment proto.Attachment
}

func WithAttachments(text string, files []File) string {
	if len(files) == 0 {
		return text
	}
	var b strings.Builder
	if strings.TrimSpace(text) != "" {
		b.WriteString(text + "\n\n")
	}
	b.WriteString("[Calin] The user attached these files. Open them with your file-reading tool; they are read-only and outside the repos:")
	for _, f := range files {
		fmt.Fprintf(&b, "\n- %s (%s, %s)", f.Path, f.Attachment.ContentType, sizeWords(f.Attachment.Size))
	}
	return b.String()
}
func sizeWords(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", (n+1023)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
