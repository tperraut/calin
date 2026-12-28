package manager

import "calin/internal/proto"

func isCall(item *proto.Item) bool {
	_, ok := item.Content.(*proto.ContentTool)
	return ok
}

// turnEnded and callEnded look for the pull requests an agent opened without saying so plainly
// (GitHub work spec, section 1), since that moment in Unix milliseconds. The port of `opened.rs`
// does it; Start says that it is missing.
func (m *Manager) turnEnded(int64) {}

func (m *Manager) callEnded(*proto.Item, int64) {}
