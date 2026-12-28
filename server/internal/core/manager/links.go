package manager

import (
	"log/slog"

	"calin/internal/git"
	"calin/internal/proto"
)

// createdLinks ties a pull request or an issue that a completed shell call created to this session
// (GitHub work spec, section 1). The port of `links.rs` does it; until then the log says what was
// missed.
func (d *driver) createdLinks(_ *proto.Event, item *proto.Item) error {
	tool, ok := item.Content.(*proto.ContentTool)
	if !ok || tool.ToolKind != proto.ToolKindExecute || tool.Output == nil {
		return nil
	}
	for _, created := range git.CreatedByCommand(scriptOf(tool), *tool.Output) {
		slog.Warn("could not link what a call created", "session", d.id, "url", created.URL, "err", notPorted("linking work"))
	}
	return nil
}
