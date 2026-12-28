package server

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"calin/internal/core"
	"calin/internal/core/manager"
	"calin/internal/core/repos"
	"calin/internal/proto"
)

// toolHandlers run the tools of mcp_tools.json. The text of a handler is written for the model that
// called it, and so is its error when it is a toolError or a refusal of the manager.
var toolHandlers = map[string]func(toolCall, context.Context) (string, error){
	"list_repos":            toolCall.listRepos,
	"attach_repo":           toolCall.attachRepo,
	"link_pull_request":     toolCall.linkPullRequest,
	"dispatch":              toolCall.dispatch,
	"cancel_child":          toolCall.cancelChild,
	"send_message":          toolCall.sendMessage,
	"report":                toolCall.report,
	"ask_user":              toolCall.askUser,
	"set_steps":             toolCall.setSteps,
	"read_check_output":     toolCall.readCheckOutput,
	"team_options":          toolCall.teamOptions,
	"decide_compaction":     toolCall.decideCompaction,
	"name_task":             toolCall.nameTask,
	"propose_repo_commands": toolCall.proposeRepoCommands,
}

// required is a text argument without the blanks around it.
func (c toolCall) required(tool, key string) (string, error) {
	text, _ := c.args.text(key)
	if text = strings.TrimSpace(text); text == "" {
		return "", toolError(fmt.Sprintf("%s needs `%s`: a string that is not blank.", tool, key))
	}
	return text, nil
}

// optional is a text argument; anything but a string is as good as absent.
func (c toolCall) optional(key string) *string {
	if text, ok := c.args.text(key); ok {
		return &text
	}
	return nil
}

// list is an optional list of strings, nil when it is absent.
func (c toolCall) list(key string) ([]string, error) {
	if c.args.absent(key) {
		return nil, nil
	}
	wrong := toolError(fmt.Sprintf("`%s` must be a list of strings.", key))
	items, err := itemsOf(c.args[key])
	if err != nil {
		return nil, wrong
	}
	texts := make([]string, len(items))
	for i, item := range items {
		text, ok := textOf(item)
		if !ok {
			return nil, wrong
		}
		texts[i] = text
	}
	return texts, nil
}

func (c toolCall) listRepos(ctx context.Context) (string, error) {
	known, err := c.app.manager.AgentRepos(ctx, c.agent)
	if err != nil {
		return "", err
	}
	if len(known) == 0 {
		return "Calin knows no repository on this machine yet.", nil
	}
	var out strings.Builder
	out.WriteString("Repositories Calin knows:\n")
	for _, repo := range known {
		fmt.Fprintf(&out, "- %s: %s\n", repo.Repo.Name, repoState(&repo))
	}
	return out.String(), nil
}

func repoState(repo *manager.AgentRepo) string {
	switch {
	case repo.Attached != nil:
		primary := ""
		if repo.Attached.Primary {
			primary = ", primary"
		}
		return fmt.Sprintf("attached to this session (%s%s) at %s", repo.Attached.Mode, primary, repo.Attached.Path)
	case repo.Repo.Available:
		return "not attached; call attach_repo to work in it"
	case repo.Repo.Cloning:
		return "being cloned; not ready to attach yet"
	}
	return "not cloned on this machine; the user has to clone it in Calin before it can be attached"
}

func (c toolCall) attachRepo(ctx context.Context) (string, error) {
	name, err := c.required("attach_repo", "name")
	if err != nil {
		return "", toolError("attach_repo needs the repository's name in `name`.")
	}
	var mode *proto.RepoMode
	if !c.args.absent("mode") {
		wanted, _ := c.args.text("mode")
		switch asked := proto.RepoMode(wanted); asked {
		case proto.RepoModeWrite, proto.RepoModeRead:
			mode = &asked
		default:
			return "", toolError(fmt.Sprintf("`mode` must be \"write\" or \"read\", not %s.", c.args["mode"]))
		}
	}
	repo, err := c.app.manager.AgentAttachRepo(ctx, c.agent, name, mode)
	if core.IsKind(err, core.Missing) {
		return "", toolError(fmt.Sprintf("No repository is named %s. Call list_repos to see the names.", name))
	}
	if err != nil {
		return "", err
	}
	if repo.Mode == proto.RepoModeRead {
		return fmt.Sprintf("Attached %s read-only. Read it at: %s\nEdits there are refused: to edit it, call attach_repo again with mode write.", repo.Name, repo.Path), nil
	}
	branch := ""
	if repo.Branch != nil {
		branch = " (" + *repo.Branch + ")"
	}
	return fmt.Sprintf("Attached %s in %s mode. Work in it at: %s\nIt is a git worktree on this session's branch%s. Edit the repository only there, never in the user's own checkout.", repo.Name, repo.Mode, repo.Path, branch), nil
}

func (c toolCall) linkPullRequest(ctx context.Context) (string, error) {
	target, ok := reviewTarget(c.args)
	if !ok {
		return "", toolError("link_pull_request needs only `url` or both `repo` and a positive integer `number`.")
	}
	link, err := c.app.manager.AgentLinkPullRequest(ctx, c.agent, target)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Linked %s to this session.", link.URL), nil
}

func reviewTarget(args fields) (manager.ReviewTarget, bool) {
	var target manager.ReviewTarget
	if url, ok := args.text("url"); ok {
		target.URL = url
		return target, len(args) == 1
	}
	repo, ok := args.text("repo")
	number, err := strconv.ParseUint(string(args["number"]), 10, 32)
	target.Repo, target.Number = repo, uint32(number)
	return target, ok && err == nil && number > 0 && len(args) == 2
}

func (c toolCall) dispatch(ctx context.Context) (string, error) {
	title, err := c.required("dispatch", "title")
	if err != nil {
		return "", err
	}
	brief, err := c.required("dispatch", "brief")
	if err != nil {
		return "", err
	}
	given, err := c.list("repos")
	if err != nil {
		return "", err
	}
	spec := manager.ChildSpec{Runner: c.optional("runner"), Model: c.optional("model"), Role: c.optional("role")}
	if !c.args.absent("effort") {
		effort, err := proto.Unmarshal[proto.Effort](c.args["effort"])
		if err != nil {
			return "", toolError(fmt.Sprintf("`effort` must be \"low\", \"medium\", \"high\" or \"xhigh\", not %s.", c.args["effort"]))
		}
		spec.Effort = &effort
	}
	dispatched, err := c.app.manager.AgentDispatch(ctx, c.agent, title, brief, given, spec)
	if err != nil {
		return "", err
	}
	return dispatchedText(dispatched), nil
}

func dispatchedText(dispatched *manager.Dispatched) string {
	child := &dispatched.Session
	on := child.Runner
	if child.Model != nil {
		on += " · " + *child.Model
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Dispatched child session \"%s\" (id %s) on %s.\n", child.Title, child.ID, on)
	var starts, dirty []string
	for _, repo := range dispatched.Repos {
		starts = append(starts, fmt.Sprintf("%s (commit %.10s)", repo.Name, repo.Commit))
		if repo.Dirty {
			dirty = append(dirty, repo.Name)
		}
	}
	if len(starts) == 0 {
		out.WriteString("It was given no repository: it works in an empty folder of its own.\n")
	} else {
		fmt.Fprintf(&out, "It works on a branch of its own that starts at your current commit in: %s.\n", strings.Join(starts, ", "))
	}
	if len(dirty) > 0 {
		fmt.Fprintf(&out, "Note: your worktree of %s has uncommitted changes. The child does not have them, because it started from your last commit. If it needs them, commit them and tell the child with send_message to merge your branch; next time, commit before you dispatch.\n", strings.Join(dirty, ", "))
	}
	out.WriteString("Its report will be delivered to you as a message when it finishes. Do not wait or poll for it: finish what you can do yourself, then end your turn.")
	return out.String()
}

func (c toolCall) cancelChild(ctx context.Context) (string, error) {
	child, err := c.required("cancel_child", "session_id")
	if err != nil {
		return "", err
	}
	return "Cancelled. The child and the sessions it still had at work have stopped. Its report (cancelled) is delivered to you as a message, with its branch names.",
		c.app.manager.AgentCancelChild(ctx, c.agent, child)
}

func (c toolCall) sendMessage(ctx context.Context) (string, error) {
	to, err := c.required("send_message", "to")
	if err != nil {
		return "", err
	}
	text, err := c.required("send_message", "text")
	if err != nil {
		return "", err
	}
	question := c.args["question"].Kind() == 't'
	if !question && !c.args.absent("question") && c.args["question"].Kind() != 'f' {
		return "", toolError("`question` must be true or false.")
	}
	sent, err := c.app.manager.AgentSendMessage(ctx, c.agent, to, text, question)
	switch {
	case err != nil:
		return "", err
	case sent.State == manager.NoteShown:
		return "Noted for the user. It shows in the transcript; the user is not asked to answer. Use ask_user when you need an answer.", nil
	case sent.State == manager.NoteDelivered:
		return "Sent. It is delivered to that agent as its next input.", nil
	}
	return fmt.Sprintf("Recorded, but that session is %s: nobody will act on the note.", sent.Status), nil
}

func (c toolCall) report(ctx context.Context) (string, error) {
	summary, err := c.required("report", "summary")
	if err != nil {
		return "", err
	}
	return "Recorded. It is delivered to the agent that dispatched you, with your branch names, when this turn ends. End your turn now.",
		c.app.manager.AgentReport(ctx, c.agent, summary)
}

func (c toolCall) askUser(ctx context.Context) (string, error) {
	question, err := c.required("ask_user", "question")
	if err != nil {
		return "", err
	}
	options, err := c.list("options")
	if err != nil {
		return "", err
	}
	id, err := c.app.manager.AgentAskUser(ctx, c.agent, question, options)
	return fmt.Sprintf("The question was put to the user (question %s). End your turn now: the answer arrives as your next message.", id), err
}

func (c toolCall) setSteps(ctx context.Context) (string, error) {
	steps, err := proto.UnmarshalList[proto.Step](c.args["steps"])
	if err != nil {
		return "", toolError("set_steps needs `steps`: a list of objects with `title`, `state` (pending, running, done, failed or needs_user), optional `detail` and optional `todos`. Each todo needs `id`, `text`, and either kind agent with `done` or kind manual with `blocking`.")
	}
	return fmt.Sprintf("Recorded %d steps. The user sees them now.", len(steps)), c.app.manager.AgentSetSteps(ctx, c.agent, steps)
}

func (c toolCall) readCheckOutput(ctx context.Context) (string, error) {
	id, err := c.required("read_check_output", "id")
	if err != nil {
		return "", err
	}
	offset, err := strconv.ParseUint(string(c.args["offset"]), 10, 64)
	if err != nil {
		return "", toolError("Expected a non-negative byte offset")
	}
	limit := manager.CheckOutputPage
	if wanted, given := c.args["limit"]; given {
		if limit, err = strconv.Atoi(string(wanted)); err != nil || limit < 0 {
			return "", toolError("Expected a byte count")
		}
	}
	text, err := c.app.manager.ReadCheckOutput(ctx, c.agent, id, offset, limit)
	if err != nil {
		return "", toolError(err.Error())
	}
	return text, nil
}

func (c toolCall) teamOptions(ctx context.Context) (string, error) {
	return c.app.manager.AgentTeamOptions(ctx, c.agent)
}

func (c toolCall) decideCompaction(ctx context.Context) (string, error) {
	target, err := c.required("decide_compaction", "session_id")
	if err != nil {
		return "", err
	}
	word, err := c.required("decide_compaction", "decision")
	if err != nil {
		return "", err
	}
	var decision manager.CompactionDecision
	var reply string
	switch word {
	case "compact":
		decision, reply = manager.CompactNow, "Requested compaction at a safe turn boundary."
	case "defer":
		decision, reply = manager.DeferCompaction, "Deferred. You can decide again later."
	case "decline":
		decision, reply = manager.DeclineCompaction, "Dismissed this suggestion."
	default:
		return "", toolError("Choose compact, defer or decline.")
	}
	return reply, c.app.manager.AgentDecideCompaction(ctx, c.agent, target, decision)
}

func (c toolCall) nameTask(ctx context.Context) (string, error) {
	title, err := c.required("name_task", "title")
	if err != nil {
		return "", err
	}
	named, err := c.app.manager.AgentNameTask(ctx, c.agent, title)
	if named {
		return "The task has this title now. Carry on with the work.", err
	}
	return "The task keeps the title it has: the user or its issue chose it. Carry on with the work.", err
}

func (c toolCall) proposeRepoCommands(ctx context.Context) (string, error) {
	repo, err := c.required("propose_repo_commands", "repo")
	if err != nil {
		return "", err
	}
	reason, err := c.required("propose_repo_commands", "reason")
	if err != nil {
		return "", err
	}
	var edits []repos.Edit
	for _, key := range []proto.RepoCommandKey{proto.RepoCommandKeySetup, proto.RepoCommandKeyChecks, proto.RepoCommandKeyClean} {
		name := string(key)
		if c.args.absent(name) {
			continue
		}
		var values []string
		if key == proto.RepoCommandKeyChecks {
			if values, err = c.list(name); err != nil {
				return "", err
			}
		} else if command, ok := c.args.text(name); ok {
			values = []string{command}
		} else {
			return "", toolError(fmt.Sprintf("`%s` must be a string.", name))
		}
		edits = append(edits, repos.Edit{Key: key, Values: values})
	}
	return fmt.Sprintf("Proposed. Nothing changed yet: the user reviews it in Calin's Settings → Projects and accepts or rejects it. Carry on with the work; do not edit %s's entry in repos.yaml yourself.", repo),
		c.app.manager.AgentProposeRepoCommands(ctx, c.agent, repo, edits, reason)
}
