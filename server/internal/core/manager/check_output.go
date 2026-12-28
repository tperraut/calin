package manager

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/git"
	"calin/internal/text"
)

const (
	// CheckOutputPage is the most of a check's output one read gives, in bytes.
	CheckOutputPage = 4096
	checkTail       = CheckOutputPage - 512
	maxCapture      = 8 << 20
)

// checkOutputError is what an agent reads when it asks for an output it cannot have.
type checkOutputError string

func (e checkOutputError) Error() string { return string(e) }

const (
	errNoCheckOutput checkOutputError = "Check output unavailable in this session"
	errPageLimit     checkOutputError = "Expected a limit between 1 and 4096 bytes"
	errPastTheEnd    checkOutputError = "Offset past the end of the check output"
	errInsideARune   checkOutputError = "Offset inside a UTF-8 character"
	errRuneTooLong   checkOutputError = "Increase the limit to fit the first UTF-8 character"
)

// runCheck runs a check command. With a session folder, an output longer than a page is kept there
// in a file named id; the preview is then what the agent is shown in its place.
func runCheck(ctx context.Context, dir, command string, limit time.Duration, session, id string) (git.CheckRun, *string, error) {
	if session == "" {
		run, err := git.RunCheck(ctx, dir, command, limit, nil)
		return run, nil, err
	}
	kept := &capture{bytes: make([]byte, 0, maxCapture)}
	run, err := git.RunCheck(ctx, dir, command, limit, kept.add)
	whole := kept.take()
	if err != nil {
		return run, nil, err
	}
	return run, checkPreview(&run, whole, session, id), nil
}

// capture keeps the whole output of a check, up to maxCapture. The command may leave a process that
// still writes after the check is over: nothing is kept once the capture was taken.
type capture struct {
	mu    sync.Mutex
	bytes []byte
}

func (c *capture) add(chunk []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.bytes == nil:
	case len(c.bytes)+len(chunk) > maxCapture:
		c.bytes = nil
	default:
		c.bytes = append(c.bytes, chunk...)
	}
}

// take gives what was kept; nil when it was too much.
func (c *capture) take() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	kept := c.bytes
	c.bytes = nil
	return kept
}

// publish writes a whole file under a name that nothing has yet.
func publish(session, id string, data []byte) error {
	file, err := os.CreateTemp(session, ".tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if closed := file.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	return os.Link(file.Name(), filepath.Join(session, id))
}

func exitHow(run *git.CheckRun) string {
	if code, exited := run.Status.Code(); exited {
		return fmt.Sprintf("exit status %d", code)
	}
	return "killed by a signal"
}

func checkWarning(run *git.CheckRun) string {
	how := ""
	switch run.End {
	case git.Exited:
		how = exitHow(run)
	case git.TimedOut:
		how = "timed out"
	case git.Cancelled:
		how = "cancelled"
	}
	return "Partial check output, " + how + ". A preview cannot prove absence."
}

// checkPreview is the end of an output that does not fit in a page, under a line that says what is
// missing and where to read it; nil for one that fits. whole is nil when it was not kept.
func checkPreview(run *git.CheckRun, whole []byte, session, id string) *string {
	if run.Complete && run.Bytes <= CheckOutputPage {
		return nil
	}
	warning := checkWarning(run)
	recovery := "Full output unavailable."
	if run.Bytes > maxCapture {
		recovery = "Output exceeded the 8 MiB limit. Full output unavailable. No file saved."
	}
	if !run.Complete {
		return new(fmt.Sprintf("[%s %s The stream ended early, total size unknown.]\n%s", warning, recovery, run.Output))
	}
	shown := run.Output
	if whole != nil && len(whole) == run.Bytes && publish(session, id, whole) == nil {
		shown = tailOf(run.Output, checkTail)
		recovery = "Use read_check_output id " + id + " offset 0 instead of rerunning."
	}
	amount := fmt.Sprintf("%d of %d bytes omitted", run.Bytes-len(shown), run.Bytes)
	if strings.ContainsRune(shown, utf8.RuneError) {
		amount = fmt.Sprintf("%d bytes, omitted count unknown", run.Bytes)
	}
	return new(fmt.Sprintf("[%s %s. %s]\n%s", warning, amount, recovery, shown))
}

// tailOf is the end of a text, at most limit bytes of it, cut at a character.
func tailOf(all string, limit int) string {
	start := max(0, len(all)-limit)
	for start < len(all) && !utf8.RuneStart(all[start]) {
		start++
	}
	return all[start:]
}

func (m *Manager) capturesChecks(setup *store.SessionSetup) bool {
	if chosen := m.settings.TaskPreferences(setup.TaskPreferences).CheckOutput; chosen != nil {
		return *chosen
	}
	return m.config.CheckOutput
}

// CheckOutputEnabled is true when the session keeps the output of its checks for its agent to read.
func (m *Manager) CheckOutputEnabled(ctx context.Context, agent core.AgentRef) bool {
	setup, err := m.store.Setup(ctx, agent.SessionID)
	return err == nil && m.capturesChecks(setup)
}

// ReadCheckOutput gives a part of a check's output, at most limit bytes from offset on.
func (m *Manager) ReadCheckOutput(ctx context.Context, agent core.AgentRef, id string, offset uint64, limit int) (string, error) {
	key, named := strings.CutPrefix(id, "check-")
	if !m.CheckOutputEnabled(ctx, agent) || !named || !core.IsULID(key) {
		return "", errNoCheckOutput
	}
	// The files are named in upper case.
	path := filepath.Join(m.store.Home().SessionDir(agent.SessionID), "check-"+strings.ToUpper(key))
	return readCheckRange(path, offset, limit)
}

func readCheckRange(path string, offset uint64, limit int) (string, error) {
	if limit < 1 || limit > CheckOutputPage {
		return "", errPageLimit
	}
	file, err := git.OpenNoFollow(path)
	if err != nil {
		return "", errNoCheckOutput
	}
	defer file.Close()
	meta, err := file.Stat()
	if err != nil || !meta.Mode().IsRegular() {
		return "", errNoCheckOutput
	}
	total := uint64(meta.Size())
	if offset >= total {
		return "", errPastTheEnd
	}
	// The bytes around the range tell whether it cuts a character.
	start := offset - min(offset, utf8.UTFMax-1)
	around := make([]byte, min(total-start, uint64(limit)+2*(utf8.UTFMax-1)))
	if n, err := file.ReadAt(around, int64(start)); n < len(around) && err != nil {
		return "", errNoCheckOutput
	}
	part, err := textRange(around, int(offset-start), limit)
	if err != nil {
		return "", err
	}
	next := offset + uint64(len(part))
	return fmt.Sprintf("[Partial check output, next offset %d of %d bytes. A range cannot prove absence.]\n%s", next, total, text.Lossy(part)), nil
}

func textRange(all []byte, from, limit int) ([]byte, error) {
	if runeBoundary(all, from) != from {
		return nil, errInsideARune
	}
	end := runeBoundary(all, min(from+limit, len(all)))
	if end == from {
		return nil, errRuneTooLong
	}
	return all[from:end], nil
}

// runeBoundary is at, or where the character that at would cut begins.
func runeBoundary(all []byte, at int) int {
	for start := max(0, at-(utf8.UTFMax-1)); start < at; start++ {
		if _, size := utf8.DecodeRune(all[start:]); start+size > at {
			return start
		}
	}
	return at
}
