package manager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"calin/internal/agents"
	"calin/internal/core"
	"calin/internal/proto"
)

var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

func (f *fixture) stage(name string, data []byte) proto.Attachment {
	f.t.Helper()
	staged, err := f.m.StageAttachment(name, data)
	check(f.t, err)
	return staged
}

func (f *fixture) attachments(id string) []proto.Attachment {
	f.t.Helper()
	kept, err := f.m.Attachments(f.ctx, id)
	check(f.t, err)
	return kept
}

func (f *fixture) sendFiles(id, text string, files ...string) error {
	_, err := f.m.SendMessage(f.ctx, id, text, files, nil)
	return err
}

func TestFilesSentWithThePromptReachTheAgentAsPathsItMayOnlyRead(t *testing.T) {
	f := newFixture(t)
	shot := f.stage("../shot.png", pngBytes)
	equal(t, shot.Name, "shot.png")
	wanted := requestIn(proto.PermissionModeAsk, "look at this", "puppet")
	wanted.Attachments = []string{shot.ID}
	id := f.create(wanted).Session.ID
	agent := f.agent()

	// The prompt names the file where it now is: in the session, not in staging.
	path := filepath.Join(f.dir, "sessions", id, "attachments", shot.ID, "shot.png")
	equal(t, strings.HasPrefix(agent.params.Prompt, "look at this\n\n[Calin]"), true)
	wantIn(t, agent.params.Prompt, path+" (image/png")
	kept, err := os.ReadFile(path)
	check(t, err)
	equal(t, kept, pngBytes)
	equal(t, exists(filepath.Join(f.dir, "uploads", shot.ID)), false)
	// The transcript keeps the prompt as written.
	sent := bodiesOf[*proto.EventUserMessage](f.events(id, 0, isLabel("user_message:look at this")))
	equal(t, len(sent), 1)
	equal(t, sent[0].Attachments, []proto.Attachment{shot})

	// Even in `ask`, reading it needs nobody; writing it is refused.
	agent.emit(t, fileAccessAsk("r1", false, path))
	agent.wantInput(t, allowedOpening("r1"))
	agent.emit(t, fileAccessAsk("w1", true, path))
	wantIn(t, agent.wantToldNo(t, "w1"), "read-only")

	// A staged file is sent once.
	again := requestIn(proto.PermissionModeAsk, "again", "puppet")
	again.Attachments = []string{shot.ID}
	_, err = f.m.CreateSession(f.ctx, again)
	refused(t, err, core.Invalid, "")
}

func TestAMessageMayBeOnlyFilesAndEachCanBeDeletedAfterwards(t *testing.T) {
	f := newFixture(t)
	id, agent := f.puppet("start")
	f.settleTurn(agent)

	refused(t, f.sendFiles(id, "  "), core.Invalid, "")
	refused(t, f.sendFiles(id, "x", "01J00000000000000000000000"), core.Invalid, "")
	log := f.stage("build.log", []byte("error: boom\n"))
	equal(t, log.ContentType, "text/plain; charset=utf-8")
	before := f.headOf(id)
	check(t, f.sendFiles(id, "", log.ID))
	text, ok := agent.input(t).(agents.UserMessage)
	equal(t, ok, true)
	equal(t, strings.HasPrefix(string(text), "[Calin] The user attached"), true)
	wantIn(t, string(text), "build.log (text/plain")

	served, data, err := f.m.Attachment(f.ctx, id, log.ID)
	check(t, err)
	equal(t, served, log)
	equal(t, string(data), "error: boom\n")
	equal(t, f.attachments(id), []proto.Attachment{log})

	check(t, f.m.DeleteAttachment(f.ctx, id, log.ID))
	f.events(id, before, isLabel("attachments_deleted:"+log.ID))
	_, _, err = f.m.Attachment(f.ctx, id, log.ID)
	refused(t, err, core.Missing, "")
	equal(t, len(f.attachments(id)), 0)
	refused(t, f.m.DeleteAttachment(f.ctx, id, log.ID), core.Missing, "")
	_, _, err = f.m.Attachment(f.ctx, "nope", log.ID)
	refused(t, err, core.NotFound, "")
}

func TestAMessageTakenBackGivesItsTextAsTypedAndItsFilesStagedAgain(t *testing.T) {
	f := newFixture(t)
	// The agent read its prompt and writes: nothing it is written is read before its next tool call.
	id := f.session("first", livePuppet)
	agent := f.agent()
	agent.emit(t, agents.InputTaken{}, startItem("i1"))
	f.events(id, 0, isLabel("item_started"))
	shot := f.stage("shot.png", pngBytes)
	check(t, f.sendFiles(id, "look at this", shot.ID))
	message := ""
	for _, event := range f.log(id) {
		if label(event) == "user_message:look at this" {
			message = event.ID
		}
	}

	back, err := f.m.WithdrawMessage(f.ctx, id, message)
	check(t, err)
	// Not what the agent would have been handed, which names the file's path.
	equal(t, back.Text, "look at this")
	equal(t, back.Attachments, []proto.Attachment{shot})
	equal(t, len(f.attachments(id)), 0)
	// Staged again: the next message carries it.
	check(t, f.sendFiles(id, "look at this, edited", shot.ID))
	agent.event(t, &proto.EventItemStarted{Item: toolItem("t1", proto.ToolKindExecute, proto.ItemStatusRunning)})
	text, ok := agent.input(t).(agents.UserMessage)
	equal(t, ok, true)
	equal(t, strings.HasPrefix(string(text), "look at this, edited"), true)
	wantIn(t, string(text), "shot.png")
	equal(t, f.attachments(id), []proto.Attachment{shot})
}
