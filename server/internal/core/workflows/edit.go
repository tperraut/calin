package workflows

import (
	"regexp"
	"strings"

	"calin/internal/core"
	"calin/internal/proto"
	"calin/internal/text"
	"calin/internal/workflow"
)

const MaxYAMLBytes = 1 << 20

var fileID = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,63}$")

func IsID(id string) bool { return id != Quick && fileID.MatchString(id) }

func CheckedID(id string) error {
	if !IsID(id) {
		return core.Errorf(core.Invalid, "%s cannot name a workflow file: use lowercase letters, digits, `-` and `_`, not `quick`", text.Quote(id))
	}
	return nil
}

func RefuseInvalid(id, yaml string) error {
	problems := ProblemsOf(id, yaml)
	if len(problems) == 0 {
		return nil
	}
	lines := make([]string, len(problems))
	for i, problem := range problems {
		lines[i] = problem.Message
	}
	return core.Errorf(core.Invalid, "the workflow does not validate:\n%s", strings.Join(lines, "\n"))
}

func ProblemsOf(id, yaml string) []proto.WorkflowProblem {
	_, problems := workflow.Parse(id, yaml)
	out := make([]proto.WorkflowProblem, len(problems))
	for i, p := range problems {
		w := proto.WorkflowProblem{Message: p.Message, NodeID: p.Subject.ID}
		if p.Subject.Index != nil {
			w.EdgeIndex = new(uint32(*p.Subject.Index))
		}
		if p.Line != nil {
			w.Line = new(uint32(*p.Line))
		}
		out[i] = w
	}
	return out
}
func WithinLimit(yaml string) error {
	if len(yaml) > MaxYAMLBytes {
		return core.Errorf(core.Invalid, "a workflow is at most 1024 KB")
	}
	return nil
}
func Check(req proto.WorkflowCheckRequest) (proto.WorkflowCheck, error) {
	var result proto.WorkflowCheck
	switch {
	case req.Draft.Kind() != 0 && req.Draft.Kind() != 'n':
		yaml, err := workflow.RenderDraft(req.Draft)
		if err != nil {
			return result, core.Errorf(core.Invalid, "%s", err)
		}
		result.Draft, result.YAML = req.Draft, yaml
	case req.YAML != nil:
		if err := WithinLimit(*req.YAML); err != nil {
			return result, err
		}
		result.YAML = *req.YAML
		draft, err := workflow.ReadDraft(result.YAML, 10000)
		if err != nil {
			result.HasComments = workflow.HasComments(result.YAML)
			result.Problems = []proto.WorkflowProblem{{Message: "the YAML cannot be read: " + err.Error()}}
			return result, nil
		}
		if draft.Kind() == '{' {
			result.Draft = draft
		}
	default:
		return result, core.Errorf(core.Invalid, "send the YAML or the draft")
	}
	result.HasComments = workflow.HasComments(result.YAML)
	result.Problems = ProblemsOf("draft", result.YAML)
	return result, nil
}
