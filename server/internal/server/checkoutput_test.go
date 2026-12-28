package server

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"calin/internal/core/manager"
	"calin/internal/proto"
)

const loudWorkflow = `
version: 1
name: Check
nodes:
  - { id: start, type: start }
  - id: loud
    type: check
    command: |
      echo ran >> runs
      printf abc
      i=0; while [ $i -lt 6000 ]; do printf '🌊'; i=$((i+1)); done
      printf 'failure' >&2
      exit 7
  - id: next
    type: check
    command: |
      printf '%s' '{{nodes.loud.output}}' > previous
      printf short
  - { id: fix, type: agent, prompt: "{{nodes.next.output}} {{nodes.loud.exit_code}} {{nodes.loud.output}}" }
  - { id: end, type: end }
edges:
  - { from: start, to: loud }
  - { from: loud.fail, to: next }
  - { from: next.pass, to: fix }
  - { from: fix.done, to: end }
`

// loudCheck is an agent that a workflow starts after a check failed with 24010 bytes of output.
func loudCheck(t *testing.T, byDefault bool, task *bool) *agent {
	t.Helper()
	p := play(t, managedOptions{config: func(c *manager.Config) { c.CheckOutput = byDefault }})
	home := p.newClone("home")
	put(t, home, ".calin/workflows/check.yaml", loudWorkflow)
	p.setHome(home)
	_, err := p.manager.CreateSession(t.Context(), proto.CreateSessionRequest{
		Prompt: "test", Runner: new("capture"), Workflow: new("check"), TaskPreferences: &proto.TaskPreferences{CheckOutput: task},
	})
	check(t, err)
	a := p.next()
	previous := fileText(t, a.params.Cwd, "previous")
	equal(t, len(previous) > 16378 && len(previous) <= 16384, true)
	equal(t, strings.HasSuffix(previous, "🌊failure"), true)
	failed, ends := completed[*proto.ContentTool](a.log(a.id))
	equal(t, failed[0].Name, "check")
	equal(t, ends[0], proto.ItemStatusFailed)
	equal(t, *failed[0].Output, previous)
	return a
}

func (a *agent) offersCheckOutput() bool {
	return strings.Contains(fmt.Sprint(toolNames(a.t, a.rpc("1", "tools/list", "null"))), "read_check_output")
}

func (a *agent) lacksCheckOutput(id string) {
	a.t.Helper()
	got := a.rpc("2", "tools/call", fmt.Sprintf(`{"name":"read_check_output","arguments":{"id":%q,"offset":0}}`, id))
	equal(a.t, got.Error.Code, -32602)
	equal(a.t, got.Error.Message, "unknown tool: read_check_output")
}

func TestCheckOutputOff(t *testing.T) {
	a := loudCheck(t, false, nil)
	equal(t, a.params.Prompt, "short 7 "+strings.Repeat("🌊", 4094)+"failure")
	files, err := os.ReadDir(a.manager.Store().Home().SessionDir(a.id))
	check(t, err)
	for _, file := range files {
		equal(t, strings.HasPrefix(file.Name(), "check-"), false)
	}
	equal(t, a.offersCheckOutput(), false)
	a.lacksCheckOutput("check-01ARZ3NDEKTSV4RRFFQ69G5FAV")
}

func TestTaskChoosesCheckOutput(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(strconv.FormatBool(enabled), func(t *testing.T) {
			a := loudCheck(t, !enabled, &enabled)
			equal(t, a.offersCheckOutput(), enabled)
			equal(t, strings.Contains(a.params.Prompt, "read_check_output"), enabled)
		})
	}
}

func TestCheckOutputRead(t *testing.T) {
	a := loudCheck(t, true, nil)
	prompt := a.params.Prompt
	wantStart(t, prompt, "short 7 [Partial check output")
	wantIn(t, prompt, "exit status 7", "cannot prove absence", "read_check_output", "20427 of 24010 bytes omitted")
	equal(t, len(prompt) <= 4104, true)
	equal(t, strings.ContainsRune(prompt, '\uFFFD'), false)
	_, tail, _ := strings.Cut(prompt, "\n")
	equal(t, tail, strings.Repeat("🌊", 894)+"failure")
	id := regexp.MustCompile(`check-\S+`).FindString(prompt)
	equal(t, a.offersCheckOutput(), true)

	var recovered strings.Builder
	for recovered.Len() < 24010 {
		text := a.does("read_check_output", fmt.Sprintf(`{"id":%q,"offset":%d}`, id, recovered.Len()))
		header, part, _ := strings.Cut(text, "\n")
		equal(t, part != "" && len(part) <= 4096, true)
		recovered.WriteString(part)
		wantIn(t, header, fmt.Sprintf("next offset %d ", recovered.Len()))
	}
	equal(t, recovered.String(), "abc"+strings.Repeat("🌊", 6000)+"failure")
	page := a.does("read_check_output", fmt.Sprintf(`{"id":%q,"offset":3,"limit":5}`, id))
	equal(t, strings.HasSuffix(page, "\n🌊"), true)
	wantIn(t, page, "next offset 7 ")
	equal(t, fileText(t, a.params.Cwd, "runs"), "ran\n")

	for args, said := range map[string]string{
		`"offset":0,"id":"../events.ndjson"`: "Check output unavailable in this session",
		`"offset":4`:                         "Offset inside a UTF-8 character",
		`"offset":24011`:                     "Offset past the end of the check output",
		`"offset":-1`:                        "Expected a non-negative byte offset",
		`"offset":1.0`:                       "Expected a non-negative byte offset",
		`"limit":5`:                          "Expected a non-negative byte offset",
		`"offset":3,"limit":1`:               "Increase the limit to fit the first UTF-8 character",
		`"offset":0,"limit":0`:               "Expected a limit between 1 and 4096 bytes",
		`"offset":0,"limit":4097`:            "Expected a limit between 1 and 4096 bytes",
		`"offset":0,"limit":-1`:              "Expected a byte count",
		`"offset":0,"limit":null`:            "Expected a byte count",
	} {
		if !strings.Contains(args, `"id"`) {
			args = fmt.Sprintf(`"id":%q,%s`, id, args)
		}
		equal(t, a.refused("read_check_output", "{"+args+"}"), said)
	}
	// Only the session that ran the check reads it.
	other := a.begin("other")
	equal(t, other.refused("read_check_output", fmt.Sprintf(`{"id":%q,"offset":0}`, id)), "Check output unavailable in this session")

	_, err := a.manager.ModifySettings(t.Context(), func(s *proto.Settings) { s.TaskPreferences = &proto.TaskPreferences{CheckOutput: new(false)} })
	check(t, err)
	a.lacksCheckOutput(id)
}
