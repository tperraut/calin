package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"calin/internal/proto"
	"calin/internal/term"
	"calin/internal/text"

	ws "github.com/coder/websocket"
)

const (
	maxTerminals      = 8
	terminalFrameSize = 1 << 20
)

// homeRepo owns the terminals of no session (workspace spec, section 9).
const homeRepo = ""

type terminals struct {
	mu   sync.Mutex
	open map[string]int
}

func (t *terminals) sessionHasOpen(sessionID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.open[sessionID] > 0
}

func (t *terminals) acquire(owner string) (release func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.open[owner] >= maxTerminals {
		return nil
	}
	if t.open == nil {
		t.open = map[string]int{}
	}
	t.open[owner]++
	return sync.OnceFunc(func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.open[owner]--; t.open[owner] == 0 {
			delete(t.open, owner)
		}
	})
}

func (r *request) terminal() response {
	q := r.query()
	size, repo := q.terminalSize(), q.nonempty("session_repo_id")
	if q.bad.code != 0 {
		return q.bad
	}
	id := r.PathValue("id")
	dir, err := r.app.manager.TerminalDir(r.Context(), id, repo)
	if err != nil {
		return coreFailure(err)
	}
	size.Cwd, size.Env = dir, []string{"CALIN_SESSION_ID=" + id}
	return r.openTerminal(id, size)
}

func (r *request) homeTerminal() response {
	q := r.query()
	size := q.terminalSize()
	if q.bad.code != 0 {
		return q.bad
	}
	dir, err := r.app.manager.HomeTerminalDir()
	if err != nil {
		return coreFailure(err)
	}
	size.Cwd = dir
	return r.openTerminal(homeRepo, size)
}

func (q *query) terminalSize() term.Config {
	config := term.NewConfig("")
	for _, side := range []struct {
		name string
		into *uint16
	}{{"cols", &config.Cols}, {"rows", &config.Rows}} {
		value := q.optional(side.name)
		if value == nil {
			continue
		}
		n, err := text.Uint16(*value)
		if err != nil {
			q.fail(side.name + ": " + err.Error())
		}
		*side.into = n
	}
	return config
}

func (r *request) openTerminal(owner string, config term.Config) response {
	if refusal := r.upgradeRefusal(); refusal.code != 0 {
		return refusal
	}
	if command := r.app.shell; len(command) > 0 {
		config.Program, config.Args = command[0], command[1:]
	}
	return response{stream: func(w http.ResponseWriter) {
		// Before the handshake is answered: the client's next one is counted after this one.
		release := r.app.terminals.acquire(owner)
		if release != nil {
			defer release()
		}
		r.serveSocket(w, terminalFrameSize, func(s *socket) {
			if release == nil {
				name := "this session"
				if owner == homeRepo {
					name = "the home repo"
				}
				s.sendJSON(&proto.TermServerError{Message: fmt.Sprintf("%s already has %d terminals open; close one first", name, maxTerminals)})
				return
			}
			serveTerminal(s, config)
		})
	}}
}

func serveTerminal(s *socket, config term.Config) {
	shell, err := term.Spawn(s.ctx, config)
	if err != nil {
		s.sendJSON(&proto.TermServerError{Message: err.Error()})
		return
	}
	s.reader.Go(func() {
		defer s.end()
		typeInto(shell, s)
	})
	if showOutput(s, shell) {
		if code, err := shell.Wait(s.ctx); err == nil {
			s.sendJSON(&proto.TermServerExit{Code: code})
		}
	}
	shell.Close()
	over, stop := context.WithCancel(context.Background())
	stop()
	if _, err := shell.Wait(over); err != nil {
		slog.Warn("a terminal did not end when killed", "pid", shell.PID())
	}
}

func showOutput(s *socket, shell *term.Terminal) bool {
	for {
		select {
		case <-s.ctx.Done():
			return false
		case output, more := <-shell.Output:
			if !more {
				return s.ctx.Err() == nil
			}
			if !s.send(ws.MessageBinary, output) {
				return false
			}
		}
	}
}

func typeInto(shell *term.Terminal, s *socket) {
	for kind, data := range s.frames() {
		if kind == ws.MessageBinary {
			_ = shell.Write(s.ctx, data)
			continue
		}
		message, err := proto.Unmarshal[proto.TermClientMsg](data)
		if err != nil {
			slog.Debug("ignoring an unreadable terminal frame", "error", err)
			continue
		}
		switch m := message.(type) {
		case *proto.TermClientResize:
			if err := shell.Resize(m.Cols, m.Rows); err != nil {
				slog.Debug("could not resize a terminal", "error", err)
			}
		}
	}
}
