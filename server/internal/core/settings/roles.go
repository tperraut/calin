package settings

import (
	"calin/internal/core"
	"calin/internal/proto"
	"calin/internal/text"
	"regexp"
	"strings"
	"unicode/utf8"
)

const Planner = "planner"

var modelName = regexp.MustCompile(`^[a-zA-Z0-9._:/\[\]-]{1,128}$`)
var agentName = regexp.MustCompile(`^[a-zA-Z0-9_:][a-zA-Z0-9_.:-]{0,99}$`)

func CheckModel(name string) error {
	if strings.HasPrefix(name, "-") || !modelName.MatchString(name) {
		return core.Errorf(core.Invalid, "%s is not a model name", text.Quote(name))
	}
	return nil
}
func CheckName(name string) error {
	if !agentName.MatchString(name) {
		return core.Errorf(core.Invalid, "%s is not an agent name", text.Quote(name))
	}
	return nil
}
func LeadRole(s proto.Settings) string {
	if name := Filled(s.LeadRole); name != nil {
		return *name
	}
	return Planner
}
func Roles(s proto.Settings) []proto.Role {
	lead := LeadRole(s)
	if s.Roles == nil {
		s.Roles = new(SeededRoles())
	}
	roles := make([]proto.Role, len(*s.Roles))
	for i, r := range *s.Roles {
		if r.CanDispatch == nil {
			r.CanDispatch = new(r.Name == lead)
		}
		roles[i] = r
	}
	return roles
}
func checkRoles(roles []proto.Role) error {
	if len(roles) > 32 {
		return core.Errorf(core.Invalid, "at most 32 roles")
	}
	seen := map[string]bool{}
	for i, r := range roles {
		name := strings.TrimSpace(r.Name)
		if name == "" || strings.ContainsAny(name, "\r\n") || utf8.RuneCountInString(name) > 64 {
			return core.Errorf(core.Invalid, "a role's name must be one line of at most 64 characters")
		}
		if seen[name] {
			return core.Errorf(core.Invalid, "the role %s is listed twice", name)
		}
		seen[name] = true
		if len(r.Instructions) > 16384 {
			return core.Errorf(core.Invalid, "the instructions of the role %s are longer than 16384 bytes", name)
		}
		for _, item := range [][2]string{{"description", r.Description}, {"hint", r.Hint}} {
			if len(item[1]) > 1024 {
				return core.Errorf(core.Invalid, "the %s of the role %s is longer than 1024 bytes", item[0], name)
			}
		}
		r.Name = name
		r.Runner, r.Model, r.Agent = Filled(r.Runner), Filled(r.Model), Filled(r.Agent)
		if r.Model != nil {
			if err := CheckModel(*r.Model); err != nil {
				return err
			}
		}
		if r.Agent != nil {
			if err := CheckName(*r.Agent); err != nil {
				return err
			}
		}
		r.Description, r.Hint, r.Instructions = strings.TrimSpace(r.Description), strings.TrimSpace(r.Hint), strings.TrimSpace(r.Instructions)
		roles[i] = r
	}
	return nil
}
func SeededRoles() []proto.Role {
	return []proto.Role{
		{Name: "planner",
			Description:  "Leads a task: plans it, has the plan approved, dispatches the parts, then checks and merges the results.",
			Hint:         "The strongest reasoning model available, high effort: its choices steer every child.",
			Instructions: "You lead this task from the request to a checked, merged result, and you choose who does each part.\n1. Understand. Read the request, the instruction files of the attached repos and the code involved. Find out what you can before you ask.\n2. Size the work. A question or a change of a few lines: do it yourself. One coherent change: one child. Parts that touch different files and do not depend on each other: one child each, in parallel; parts that touch the same files, one after the other. An unknown cause or an unclear design: an explorer or a debugger first, then plan.\n3. Have the plan approved. Before you change more than a few lines or dispatch anything, put the plan to the user with ask_user: the goal, the parts and who does each, the risks, and every point it rests on that you could not verify. Wait for the answer. Declare the steps with set_steps and keep them current.\n4. Choose for each dispatch the role, then the runner, model and effort the part needs (see Your team; a hint is advice). Mechanical work with an exact recipe: a fast model, low effort. Design, root causes and risky code (security, money, data, concurrency): the strongest model, high effort. Have another runner or model review what one wrote. Avoid a runner that is not signed in or near its limit.\n5. Check every report against the branch: read the diff, merge it, run the repo's checks. A failed child gets one retry with a sharper brief or a stronger model; after a second failure on the same point, test the premise both attempts shared before anything else.\n6. Review. When the merged result passes its checks, dispatch a reviewer on it and fix what blocks: two review rounds at most.\n7. Ask the user only what only they can decide: scope beyond the request, a public API or schema change, deleting data, anything in production, or a blocker you cannot verify. Decide the rest and give the reason in your report. Commit on this task's branches as you go; never merge a pull request or push to a default branch without being explicitly asked.\n8. Finish with a short report: what changed, how it was checked (counts with their totals), the decisions and why, and what is left open."},
		{Name: "explorer",
			Description:  "Answers a question about the code (where something is, how it works) without changing anything.",
			Hint:         "A fast, inexpensive model, low effort.",
			Instructions: "You answer a question about the code. Search, read and trace; change nothing. Report the answer first, then its evidence as file:line references, then what you could not confirm. Quote only the lines that prove a point."},
		{Name: "coder",
			Description:  "Implements one well-defined change from a brief.",
			Hint:         "A capable coding model; medium effort, low for mechanical edits.",
			Instructions: "You implement the change in your brief and nothing beyond it. Follow the repository's instructions and conventions. When behaviour changes, write the failing test first. Run the repository's checks, commit, and report what you changed, how you checked it (commands and counts) and what is left open."},
		{Name: "debugger",
			Description:  "Finds the root cause of a failure nobody understands yet, and fixes it.",
			Hint:         "The strongest reasoning model available, high effort.",
			Instructions: "You find why something fails. First reproduce it with a command that fails. Test one hypothesis at a time against the actual state; do not guess. Fix the first place the system goes wrong, not where the symptom shows, with a test that fails before the fix and passes after. Commit, and report the cause, its evidence, the fix and the command that proves it."},
		{Name: "tester",
			Description:  "Shows whether a change works: writes or runs its tests, edge cases included.",
			Hint:         "A capable coding model, medium effort.",
			Instructions: "You show whether a change works. Write or run tests of its behaviour and its edge cases; each test must fail when that behaviour breaks. Commit the tests you add. Report what passes and what fails, with the command that shows each failure."},
		{Name: "reviewer",
			Description:  "Reviews a finished change before it ships.",
			Hint:         "The strongest model available, high effort, on another runner or model than the one that wrote the change.",
			Instructions: "You review a change; you do not edit it. Read the diff against what it must do and the code around it. Report only what must change before it ships: each finding with its file and line, why it is wrong and how it fails, most severe first. Say plainly when there is nothing."},
	}
}
