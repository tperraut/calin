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
	maxTerminals = 8
	// Room for a large paste in one frame.
	terminalFrameSize = 1 << 20
)

// homeRepo owns the terminals of no session (workspace spec, section 9).
const homeRepo = ""

// terminals counts what is open per session, and for the home repo.
type terminals struct {
	mu   sync.Mutex
	open map[string]int
}

func (t *terminals) sessionHasOpen(sessionID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.open[sessionID] > 0
}

// acquire takes one of the owner's places, and gives nil when all are taken.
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
	size, bad := r.terminalSize()
	if bad.code != 0 {
		return bad
	}
	repo, bad := queryValue(r.URL.RawQuery, "session_repo_id")
	if bad.code != 0 {
		return bad
	}
	if repo != nil && *repo == "" {
		repo = nil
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
	size, bad := r.terminalSize()
	if bad.code != 0 {
		return bad
	}
	dir, err := r.app.manager.HomeTerminalDir()
	if err != nil {
		return coreFailure(err)
	}
	size.Cwd = dir
	return r.openTerminal(homeRepo, size)
}

func (r *request) terminalSize() (term.Config, response) {
	config := term.NewConfig("")
	for _, size := range []struct {
		name  string
		value *uint16
	}{{"cols", &config.Cols}, {"rows", &config.Rows}} {
		value, bad := queryValue(r.URL.RawQuery, size.name)
		if bad.code != 0 {
			return config, bad
		}
		if value == nil {
			continue
		}
		n, err := text.Uint16(*value)
		if err != nil {
			return config, failure(400, "Failed to deserialize query string: "+size.name+": "+err.Error())
		}
		*size.value = n
	}
	return config, response{}
}

func queryValue(query, name string) (*string, response) {
	switch values := formQuery(query)[name]; len(values) {
	case 0:
		return nil, response{}
	case 1:
		return &values[0], response{}
	}
	return nil, failure(400, "Failed to deserialize query string: duplicate field `"+name+"`")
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

// serveTerminal is one shell for as long as the socket lives. It returns once the shell and all it
// started are gone.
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

// showOutput reports true once the program has exited and all it said was sent.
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
			// Waits while the program does not read its input. One that has exited takes none: the
			// exit is reported by the other side.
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
