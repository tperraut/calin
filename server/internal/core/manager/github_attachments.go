package manager

import (
	"context"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"calin/internal/core/workspace"
	"calin/internal/git"
)

const githubParallel = 4

type downloads struct {
	mu     sync.Mutex
	active map[git.AttachmentID]*download
	slots  chan struct{}
}

type download struct {
	done chan struct{}
	kind string
	data []byte
}

func (m *Manager) GitHubAttachment(ctx context.Context, raw string) (string, []byte, error) {
	id, ok := git.ParseAttachmentID(raw)
	if !ok {
		return "", nil, invalid("expected a GitHub attachment UUID")
	}
	if m.registry.DryRun() {
		return "image/svg+xml", []byte(sampleAttachment), nil
	}
	d := m.download(id)
	select {
	case <-ctx.Done():
		return "", nil, ctx.Err()
	case <-d.done:
		if d.kind == "" {
			return "", nil, missing("GitHub image unavailable")
		}
		return d.kind, d.data, nil
	}
}

func (m *Manager) download(id git.AttachmentID) *download {
	all := &m.downloads
	all.mu.Lock()
	defer all.mu.Unlock()
	if d := all.active[id]; d != nil {
		return d
	}
	d := &download{done: make(chan struct{})}
	all.active[id] = d
	if !m.background.start(func(ctx context.Context) {
		defer func() {
			all.mu.Lock()
			delete(all.active, id)
			close(d.done)
			all.mu.Unlock()
		}()
		select {
		case <-ctx.Done():
			return
		case all.slots <- struct{}{}:
			defer func() { <-all.slots }()
		}
		if m.budget.paused() {
			return
		}
		if data, ok := m.github.Attachment(ctx, id); ok {
			d.data = data
			d.kind = imageType(data)
		}
	}) {
		delete(all.active, id)
		close(d.done)
	}
	return d
}

func imageType(data []byte) string {
	if kind := workspace.SignatureType(data); kind != "" {
		if strings.HasPrefix(kind, "image/") {
			return kind
		}
		return ""
	}
	if !utf8.Valid(data) {
		return ""
	}
	root := strings.TrimLeftFunc(strings.TrimLeft(string(data), "\ufeff"), unicode.IsSpace)
	if strings.HasPrefix(root, "<?xml ") {
		_, after, ok := strings.Cut(root, "?>")
		if !ok {
			return ""
		}
		root = strings.TrimLeftFunc(after, unicode.IsSpace)
	}
	root = skipComments(root)
	if declaration, ok := strings.CutPrefix(root, "<!DOCTYPE svg"); ok {
		doc, after, ok := strings.Cut(declaration, ">")
		if !ok || doc != "" && !startsWithSpace(doc) || strings.ContainsAny(doc, "[<") {
			return ""
		}
		root = skipComments(strings.TrimLeftFunc(after, unicode.IsSpace))
	}
	if rest, ok := strings.CutPrefix(root, "<svg"); ok && (startsWithSpace(rest) || strings.HasPrefix(rest, ">") || strings.HasPrefix(rest, "/>")) {
		return "image/svg+xml"
	}
	return ""
}

func startsWithSpace(s string) bool {
	first, _ := utf8.DecodeRuneInString(s)
	return unicode.IsSpace(first)
}

func skipComments(text string) string {
	for strings.HasPrefix(text, "<!--") {
		_, after, ok := strings.Cut(text[4:], "-->")
		if !ok {
			return ""
		}
		text = strings.TrimLeftFunc(after, unicode.IsSpace)
	}
	return text
}
