package manager

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"calin/internal/core"
	"calin/internal/core/workflows"
	"calin/internal/git"
	"calin/internal/proto"
)

// Editing workflow files from the web app (workspace spec, section 4). A save writes into the home
// repo's working tree, and commits only that file when asked. Nothing is ever pushed.

// workflowCommitLimit is how long the commit of a saved workflow, hooks included, may take.
const workflowCommitLimit = time.Minute

// CheckWorkflow says what the engine finds in a workflow being edited, and gives back its other form.
func (*Manager) CheckWorkflow(request proto.WorkflowCheckRequest) (proto.WorkflowCheck, error) {
	return workflows.Check(request)
}

// workflowsHome is the home repo, whose files workflows are.
func (m *Manager) workflowsHome(id string) (string, error) {
	if err := workflows.CheckedID(id); err != nil {
		return "", err
	}
	home := m.settings.Get().HomeRepo
	if home == nil {
		return "", conflict("no home repo is set: workflows are files in the home repo, set one in Settings first")
	}
	return *home, nil
}

// workflowFile is the file of a workflow, relative to the home repo: the `.yml` one when only that
// exists, the `.yaml` one otherwise.
func workflowFile(home, id string) string {
	yml := workflows.Dir + "/" + id + ".yml"
	if info, err := os.Stat(filepath.Join(home, yml)); err == nil && info.Mode().IsRegular() {
		return yml
	}
	return workflows.Dir + "/" + id + ".yaml"
}

// WorkflowSource is the text of a workflow file of the home repo.
func (m *Manager) WorkflowSource(id string) (proto.WorkflowSource, error) {
	home, err := m.workflowsHome(id)
	if err != nil {
		return proto.WorkflowSource{}, err
	}
	rel := workflowFile(home, id)
	content, err := git.ReadFile(home, rel, workflows.MaxYAMLBytes)
	if _, gone := errors.AsType[*git.NotFoundError](err); gone {
		return proto.WorkflowSource{}, missing("no workflow file %s", rel)
	}
	if err != nil {
		return proto.WorkflowSource{}, core.GitFailure(err)
	}
	if content.Text == nil {
		return proto.WorkflowSource{}, invalid("%s is not a text file of at most %d KB", rel, workflows.MaxYAMLBytes/1024)
	}
	return proto.WorkflowSource{ID: id, Path: rel, YAML: *content.Text}, nil
}

// SaveWorkflow writes a workflow that the engine accepts into the home repo's working tree, and
// commits that file alone when asked. Once it writes, it goes on without its caller.
func (m *Manager) SaveWorkflow(ctx context.Context, id string, request proto.SaveWorkflowRequest) (proto.SavedWorkflow, error) {
	home, err := m.workflowsHome(id)
	if err != nil {
		return proto.SavedWorkflow{}, err
	}
	if err := m.refusePath(context.WithoutCancel(ctx), home); err != nil {
		return proto.SavedWorkflow{}, err
	}
	if err := workflows.WithinLimit(request.YAML); err != nil {
		return proto.SavedWorkflow{}, err
	}
	if err := workflows.RefuseInvalid(id, request.YAML); err != nil {
		return proto.SavedWorkflow{}, err
	}
	saved, err := writeWorkflow(context.WithoutCancel(ctx), home, id, request)
	if err != nil {
		return proto.SavedWorkflow{}, core.GitFailure(err)
	}
	m.workflows.Reload(m.settings.Get().HomeRepo)
	return saved, nil
}

func writeWorkflow(ctx context.Context, home, id string, request proto.SaveWorkflowRequest) (proto.SavedWorkflow, error) {
	saved := proto.SavedWorkflow{ID: id, Path: workflowFile(home, id)}
	_, err := os.Lstat(filepath.Join(home, saved.Path))
	saved.Created = err != nil
	// Replacing a file takes its hash; creating one takes none.
	var replaced *string
	if !saved.Created {
		known, err := git.ReadFile(home, saved.Path, 0)
		if err != nil {
			return saved, err
		}
		replaced = &known.Hash
	}
	if _, err := git.WriteFile(home, saved.Path, request.YAML, replaced); err != nil || !request.Commit {
		return saved, err
	}
	verb := "update"
	if saved.Created {
		verb = "add"
	}
	commit, err := git.CommitFile(ctx, home, saved.Path, "feat(workflows): "+verb+" "+id, workflowCommitLimit)
	if commit != "" {
		saved.Commit = &commit
	}
	return saved, err
}
