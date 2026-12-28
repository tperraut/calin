package manager

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"calin/internal/core"
	"calin/internal/core/workflows"
	"calin/internal/proto"
)

const editedFlow = `version: 1
name: Try
nodes:
  - { id: start, type: start }
  - { id: work, type: agent, prompt: "{{task}}" }
  - { id: ok, type: end }
edges:
  - { from: start, to: work }
  - { from: work.done, to: ok }
`

func (f *fixture) saveFlow(id, yaml string, commit bool) (proto.SavedWorkflow, error) {
	return f.m.SaveWorkflow(f.ctx, id, proto.SaveWorkflowRequest{YAML: yaml, Commit: commit})
}

func (f *flow) git(args ...string) string {
	f.t.Helper()
	return runGit(f.t, f.home, args...)
}

func TestAWorkflowIsCheckedInEitherForm(t *testing.T) {
	f := newFixture(t)
	yaml := editedFlow
	checked, err := f.m.CheckWorkflow(proto.WorkflowCheckRequest{YAML: &yaml})
	check(t, err)
	equal(t, len(checked.Problems), 0)
	rendered, err := f.m.CheckWorkflow(proto.WorkflowCheckRequest{Draft: checked.Draft})
	check(t, err)
	equal(t, len(rendered.Problems), 0)
	_, err = f.m.CheckWorkflow(proto.WorkflowCheckRequest{})
	refused(t, err, core.Invalid, "send the YAML or the draft")
}

func TestWithoutAHomeRepoNoWorkflowIsReadOrSaved(t *testing.T) {
	f := newFixture(t)
	const words = "no home repo is set: workflows are files in the home repo, set one in Settings first"
	_, err := f.saveFlow("try", editedFlow, false)
	refused(t, err, core.Conflict, words)
	_, err = f.m.WorkflowSource("try")
	refused(t, err, core.Conflict, words)
}

func TestAWorkflowIsSavedIntoTheHomeRepoAndCommittedAlone(t *testing.T) {
	f := newFlow(t, nil)
	writeFile(t, f.home, "other.txt", "staged\n")
	f.git("add", "other.txt")

	_, err := f.saveFlow("quick", editedFlow, false)
	refused(t, err, core.Invalid, "\"quick\" cannot name a workflow file: use lowercase letters, digits, `-` and `_`, not `quick`")
	_, err = f.saveFlow("../try", editedFlow, false)
	refused(t, err, core.Invalid, "")
	_, err = f.saveFlow("try", "version: 1\n", false)
	refused(t, err, core.Invalid, "")
	wantPrefix(t, err.Error(), "the workflow does not validate:\n")
	_, err = f.saveFlow("try", strings.Repeat("#", workflows.MaxYAMLBytes+1), false)
	refused(t, err, core.Invalid, "a workflow is at most 1024 KB")
	_, err = f.m.WorkflowSource("try")
	refused(t, err, core.Missing, "no workflow file .calin/workflows/try.yaml")
	equal(t, exists(filepath.Join(f.home, ".calin")), false)

	saved, err := f.saveFlow("try", editedFlow, true)
	check(t, err)
	head := f.git("rev-parse", "HEAD")
	equal(t, saved, proto.SavedWorkflow{ID: "try", Path: ".calin/workflows/try.yaml", Created: true, Commit: &head})
	equal(t, f.git("show", "--name-only", "--format=%s", "HEAD"), "feat(workflows): add try\n\n.calin/workflows/try.yaml")
	equal(t, f.git("diff", "--cached", "--name-only"), "other.txt")

	source, err := f.m.WorkflowSource("try")
	check(t, err)
	equal(t, source, proto.WorkflowSource{ID: "try", Path: ".calin/workflows/try.yaml", YAML: editedFlow})
	equal(t, slices.ContainsFunc(f.m.Workflows(), func(one proto.WorkflowInfo) bool { return one.ID == "try" && one.Name == "Try" }), true)

	// Saved again without a commit: written, not committed.
	changed := strings.Replace(editedFlow, "name: Try", "name: Tried", 1)
	again, err := f.saveFlow("try", changed, false)
	check(t, err)
	equal(t, again, proto.SavedWorkflow{ID: "try", Path: ".calin/workflows/try.yaml"})
	equal(t, f.git("status", "--porcelain", "--", ".calin"), "M .calin/workflows/try.yaml")

	// And committed: an update, then nothing left to commit.
	again, err = f.saveFlow("try", changed, true)
	check(t, err)
	equal(t, f.git("log", "-1", "--format=%s"), "feat(workflows): update try")
	equal(t, again.Commit, new(f.git("rev-parse", "HEAD")))
	again, err = f.saveFlow("try", changed, true)
	check(t, err)
	equal(t, again.Commit, (*string)(nil))
}

func TestAWorkflowKeepsTheYmlFileItHas(t *testing.T) {
	f := newFlow(t, nil)
	writeFile(t, f.home, ".calin/workflows/try.yml", editedFlow)
	source, err := f.m.WorkflowSource("try")
	check(t, err)
	equal(t, source.Path, ".calin/workflows/try.yml")
	saved, err := f.saveFlow("try", strings.Replace(editedFlow, "Try", "Tried", 1), false)
	check(t, err)
	equal(t, saved, proto.SavedWorkflow{ID: "try", Path: ".calin/workflows/try.yml"})
	equal(t, exists(filepath.Join(f.home, ".calin/workflows/try.yaml")), false)
}

func TestALinkWhereAWorkflowFileGoesIsNeitherReadNorWrittenThrough(t *testing.T) {
	f := newFlow(t, map[string]string{"try": editedFlow})
	outside := filepath.Join(f.clones, "outside.txt")
	writeFile(t, f.clones, "outside.txt", "secret\n")
	check(t, os.Symlink(outside, filepath.Join(f.home, ".calin/workflows/linked.yaml")))
	_, err := f.m.WorkflowSource("linked")
	refused(t, err, core.Invalid, "")
	_, err = f.saveFlow("linked", editedFlow, false)
	refused(t, err, core.Invalid, "")
	written, err := os.ReadFile(outside)
	check(t, err)
	equal(t, string(written), "secret\n")

	writeFile(t, f.home, ".calin/workflows/binary.yaml", "\x00\x01")
	_, err = f.m.WorkflowSource("binary")
	refused(t, err, core.Invalid, ".calin/workflows/binary.yaml is not a text file of at most 1024 KB")
}

func TestASaveGoesOnWhenItsCallerLeavesAndARefusedCommitKeepsTheFile(t *testing.T) {
	f := newFlow(t, nil)
	gone, leave := context.WithCancel(f.ctx)
	leave()
	saved, err := f.m.SaveWorkflow(gone, "try", proto.SaveWorkflowRequest{YAML: editedFlow, Commit: true})
	check(t, err)
	equal(t, saved.Commit, new(f.git("rev-parse", "HEAD")))

	hooks := t.TempDir()
	f.git("config", "core.hooksPath", hooks)
	check(t, os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\nexit 1\n"), 0o755))
	changed := strings.Replace(editedFlow, "name: Try", "name: Tried", 1)
	_, err = f.saveFlow("try", changed, true)
	refused(t, err, core.Git, "")
	source, err := f.m.WorkflowSource("try")
	check(t, err)
	equal(t, source.YAML, changed)
	equal(t, *saved.Commit, f.git("rev-parse", "HEAD"))
}
