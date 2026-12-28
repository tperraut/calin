package briefing

import (
	"calin/internal/proto"
	"fmt"
	"strings"
)

type Team struct {
	Roles       []proto.Role
	Runners     []proto.RunnerInfo
	Limits      []proto.RunnerLimits
	Runner      string
	Model       *string
	Effort      *proto.Effort
	MaxChildren int
	NowMS       int64
}

func TeamRoster(t Team) string {
	model, effort := "its default model", "its default"
	if t.Model != nil {
		model = *t.Model
	}
	if t.Effort != nil {
		effort = string(*t.Effort)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n## Your team\n\nFor each child you dispatch you choose the role, then the runner, model and effort its work needs: a role's hint is advice, and a runner, model or effort the user set on a role applies unless you name another. You run on %s · %s · %s effort. At most %d children run at a time. `team_options` gives the current limits and what the team has spent so far.\n", t.Runner, model, effort, t.MaxChildren)
	if len(t.Roles) == 0 {
		b.WriteString("\nNo roles are set: give each child its runner, model and effort.\n")
	} else {
		b.WriteString("\nRoles:\n")
		for _, r := range t.Roles {
			b.WriteString(roleLine(r))
		}
	}
	b.WriteString("\nRunners:\n")
	for _, r := range t.Runners {
		b.WriteString(runnerLine(r, t.Limits, t.NowMS))
	}
	return b.String()
}
func roleLine(r proto.Role) string {
	line := "- `" + r.Name + "`"
	if r.Description == "" {
		line += "."
	} else {
		line += ": " + r.Description
	}
	if r.Hint != "" {
		line += " Suits: " + r.Hint
	}
	var pinned []string
	if r.Runner != nil {
		pinned = append(pinned, "runner `"+*r.Runner+"`")
	}
	if r.Model != nil {
		pinned = append(pinned, "model `"+*r.Model+"`")
	}
	if r.Effort != nil {
		pinned = append(pinned, "effort "+string(*r.Effort))
	}
	if len(pinned) > 0 {
		line += " Set by the user: " + strings.Join(pinned, ", ") + "."
	}
	return line + "\n"
}
func runnerLine(r proto.RunnerInfo, limits []proto.RunnerLimits, now int64) string {
	prefix := "- `" + r.ID + "`"
	if r.Problem != nil {
		return prefix + " (its CLI did not answer: " + *r.Problem + "): do not dispatch to it.\n"
	}
	if r.SignedIn != nil && !*r.SignedIn {
		return prefix + " (not signed in): do not dispatch to it.\n"
	}
	var models []string
	for _, m := range r.Models {
		text := "`" + m.ID + "`"
		if m.Default {
			text += " (default)"
		}
		models = append(models, text)
	}
	suffix := "."
	if len(models) > 0 {
		suffix = ": models " + strings.Join(models, ", ") + "."
	}
	if r.SignedIn == nil {
		return prefix + " (sign-in unknown)" + suffix + "\n"
	}
	line := prefix + " (signed in)" + suffix
	for _, l := range limits {
		if l.Runner != r.ID {
			continue
		}
		var parts []string
		for _, w := range l.Windows {
			parts = append(parts, window(w, now))
		}
		if len(parts) > 0 {
			line += " Limits: " + strings.Join(parts, "; ") + "."
		}
		break
	}
	return line + "\n"
}
func window(w proto.LimitWindow, now int64) string {
	if w.Refused {
		return w.Name + " refusing until it resets"
	}
	s := fmt.Sprintf("%s %.0f%% used", w.Name, w.Used*100)
	if w.ResetsAt != nil {
		s += ", resets in " + durationWords(*w.ResetsAt-now)
	}
	return s
}
func durationWords(ms int64) string {
	m := (max(ms, 0) + 59999) / 60000
	if m < 60 {
		return fmt.Sprintf("%d min", m)
	}
	if m < 48*60 {
		return fmt.Sprintf("%d h %d min", m/60, m%60)
	}
	return fmt.Sprintf("%d days", m/1440)
}
func MemberLine(m proto.TeamMember) string {
	who := m.Runner
	if m.Model != nil {
		who += " · " + *m.Model
	}
	if m.Effort != nil {
		who += " · " + string(*m.Effort)
	}
	if m.Role != nil {
		who = *m.Role + " on " + who
	}
	return fmt.Sprintf("- \"%s\" (id %s; %s): %s, %d tokens, $%.2f.\n", m.Name, m.SessionID, who, m.State, m.Tokens, m.CostUSD)
}
