// Command storebench times the Go store on the operations, and with the output, of
// crates/calin-core/examples/store_bench.rs.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"calin/internal/core"
	"calin/internal/core/store"
	"calin/internal/proto"
)

const help = `Use an existing throwaway DIR only. Never use a server home.
Times are nanoseconds: wall-clock, or process CPU (user and system, getrusage)
where the name says cpu. Store only, no subscribers during append.

storebench rebuild --home DIR
  Remove calin.db and SQLite sidecars before timing store.Open through index
  catch-up. Sample process peak RSS (Linux VmHWM in KiB) immediately at return.
  Exclude validation, store close and final WAL checkpoint. Peak is null
  outside Linux.
storebench append --home DIR --count N
  One open store. Create one new mock session and append N times, then create
  ten new sessions and append N times per session concurrently, one outstanding
  call per session. Time Store.Append through its reply, including queueing,
  log write and index commit. Prepare each user message ("store bench", no
  attachments, agent or parent) before timing. Pool samples per phase. Median
  averages the two middle ranks for even counts. P99 uses rank ceil(0.99*n).
  Wall and CPU cover a whole phase, from its last session to its last reply.
  Leaves 11 sessions in DIR. Restore the input before repeating.
storebench read --home DIR
  After opening the store, time one Store.Sessions call. Select the largest
  events.ndjson by bytes (greatest session ID on ties) outside the timer.
  Time one Store.Subscribe(id, 0) through the fully decoded backlog.`

type usageError struct{}

func (usageError) Error() string { return help }

func main() {
	result, err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) (any, error) {
	if len(args) == 0 {
		return nil, usageError{}
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprintln(flags.Output(), help) }
	dir := flags.String("home", "", "the throwaway data directory")
	count := flags.Int("count", 0, "appends per session")
	if err := flags.Parse(args[1:]); err != nil {
		return nil, err
	}
	home, err := throwaway(*dir)
	if err != nil {
		return nil, err
	}
	switch args[0] {
	case "rebuild":
		return rebuild(home)
	case "append":
		if *count < 1 {
			return nil, errors.New("append needs a --count of at least 1")
		}
		return withStore(home, func(s *store.Store) (any, error) { return appendPhases(s, *count) })
	case "read":
		return withStore(home, func(s *store.Store) (any, error) { return read(s) })
	default:
		return nil, usageError{}
	}
}

func withStore(home core.Home, do func(*store.Store) (any, error)) (any, error) {
	s, err := store.Open(home)
	if err != nil {
		return nil, err
	}
	result, err := do(s)
	return result, errors.Join(err, s.Close())
}

func throwaway(path string) (core.Home, error) {
	none := core.Home{}
	if path == "" {
		return none, usageError{}
	}
	root, err := filepath.EvalSymlinks(path)
	if err != nil {
		return none, err
	}
	if root, err = filepath.Abs(root); err != nil {
		return none, err
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return none, err
	}
	configured, err := core.ResolveHome(nil)
	if err != nil {
		return none, err
	}
	for _, protected := range []string{filepath.Join(user, ".calin"), configured.Root()} {
		if resolved, err := filepath.EvalSymlinks(protected); err == nil && resolved == root {
			return none, errors.New("refusing a server home")
		}
	}
	home := core.NewHome(root)
	for _, path := range []string{home.SessionsDir(), home.LockPath(), home.DBPath()} {
		if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return none, errors.New("refusing symlinked store files")
		}
	}
	return home, nil
}

func removeIndex(home core.Home) error {
	lock, err := os.OpenFile(home.LockPath(), os.O_CREATE|os.O_WRONLY, 0o666)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal", ""} {
		if err := os.Remove(home.DBPath() + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func peakKiB() (*uint64, error) {
	status, err := os.ReadFile("/proc/self/status")
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(string(status)) {
		if value, ok := strings.CutPrefix(line, "VmHWM:"); ok {
			peak, err := strconv.ParseUint(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(value), "kB")), 10, 64)
			return &peak, err
		}
	}
	return nil, errors.New("missing VmHWM")
}

// stopwatch measures wall-clock time and the CPU time of the process.
type stopwatch struct {
	wall time.Time
	cpu  int64
}

func startWatch() stopwatch { return stopwatch{time.Now(), cpuTime()} }

func (w stopwatch) stop() (wall, cpu int64) {
	return time.Since(w.wall).Nanoseconds(), cpuTime() - w.cpu
}

func cpuTime() int64 {
	var usage syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &usage); err != nil {
		panic(err)
	}
	return usage.Utime.Nano() + usage.Stime.Nano()
}

type rebuildResult struct {
	Events     uint64  `json:"events"`
	PeakKiB    *uint64 `json:"peak_kib"`
	Rebuild    int64   `json:"rebuild_ns"`
	RebuildCPU int64   `json:"rebuild_cpu_ns"`
	Sessions   int     `json:"sessions"`
}

func rebuild(home core.Home) (any, error) {
	if err := removeIndex(home); err != nil {
		return nil, err
	}
	watch := startWatch()
	s, err := store.Open(home)
	if err != nil {
		return nil, err
	}
	elapsed, cpu := watch.stop()
	peak, err := peakKiB()
	if err != nil {
		return nil, errors.Join(err, s.Close())
	}
	sessions, err := s.Sessions(context.Background())
	if err := errors.Join(err, s.Close()); err != nil {
		return nil, err
	}
	events, err := verify(home, sessions)
	return rebuildResult{events, peak, elapsed, cpu, len(sessions)}, err
}

func verify(home core.Home, sessions []proto.Session) (uint64, error) {
	dirs, err := os.ReadDir(home.SessionsDir())
	if err != nil {
		return 0, err
	}
	if len(dirs) != len(sessions) {
		return 0, errors.New("session count differs from snapshot")
	}
	var total uint64
	for i := range sessions {
		lines, err := countLines(home.LogPath(sessions[i].ID))
		if err != nil {
			return 0, err
		}
		if lines != sessions[i].HeadSeq {
			return 0, errors.New("incomplete index")
		}
		total += lines
	}
	return total, nil
}

func countLines(path string) (uint64, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	var lines uint64
	var last byte = '\n'
	chunk := make([]byte, 64<<10)
	for {
		n, err := file.Read(chunk)
		if n > 0 {
			lines += uint64(bytes.Count(chunk[:n], []byte{'\n'}))
			last = chunk[n-1]
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	if last != '\n' {
		lines++
	}
	return lines, nil
}

type readResult struct {
	Events    int   `json:"events"`
	List      int64 `json:"list_ns"`
	ListCPU   int64 `json:"list_cpu_ns"`
	LogBytes  int64 `json:"log_bytes"`
	Replay    int64 `json:"replay_ns"`
	ReplayCPU int64 `json:"replay_cpu_ns"`
	Sessions  int   `json:"sessions"`
}

func read(s *store.Store) (any, error) {
	ctx := context.Background()
	watch := startWatch()
	sessions, err := s.Sessions(ctx)
	list, listCPU := watch.stop()
	if err != nil {
		return nil, err
	}
	var largest *proto.Session
	size := int64(-1)
	for i := range sessions {
		info, err := os.Stat(s.Home().LogPath(sessions[i].ID))
		if err != nil {
			return nil, err
		}
		if info.Size() > size || info.Size() == size && sessions[i].ID > largest.ID {
			largest, size = &sessions[i], info.Size()
		}
	}
	if largest == nil {
		return nil, errors.New("no sessions")
	}
	watch = startWatch()
	replay, err := s.Subscribe(ctx, largest.ID, 0)
	elapsed, cpu := watch.stop()
	if err != nil {
		return nil, err
	}
	defer replay.Live.Close()
	if uint64(len(replay.Backlog)) != largest.HeadSeq {
		return nil, errors.New("incomplete replay")
	}
	return readResult{len(replay.Backlog), list, listCPU, size, elapsed, cpu, len(sessions)}, nil
}

func appendPhases(s *store.Store, count int) (any, error) {
	one, err := appendTo(s, 1, count)
	if err != nil {
		return nil, err
	}
	ten, err := appendTo(s, 10, count)
	return map[string]latency{"one": one, "ten": ten}, err
}

func appendTo(s *store.Store, writers, count int) (latency, error) {
	ctx := context.Background()
	ids := make([]string, writers)
	for i := range ids {
		session, err := s.CreateSession(ctx, &store.NewSession{
			Title: "store bench", Prompt: "store bench", Runner: "mock", PermissionMode: proto.PermissionModeAsk,
		})
		if err != nil {
			return latency{}, err
		}
		ids[i] = session.ID
	}
	times := make([]time.Duration, writers*count)
	failures := make([]error, writers)
	var writing sync.WaitGroup
	watch := startWatch()
	for i, id := range ids {
		writing.Go(func() { failures[i] = appendMany(ctx, s, id, times[i*count:(i+1)*count]) })
	}
	writing.Wait()
	phase := latency{}
	phase.Wall, phase.CPU = watch.stop()
	phase.rank(times)
	return phase, errors.Join(failures...)
}

func appendMany(ctx context.Context, s *store.Store, id string, times []time.Duration) error {
	for i := range times {
		draft := store.EventDraft{Body: &proto.EventUserMessage{Text: "store bench"}}
		start := time.Now()
		saved, err := s.Append(ctx, id, draft)
		times[i] = time.Since(start)
		if err != nil {
			return err
		}
		if saved.Seq != uint64(i)+1 {
			return errors.New("unexpected sequence number")
		}
	}
	return nil
}

type latency struct {
	Median  float64 `json:"median_ns"`
	P99     int64   `json:"p99_ns"`
	Samples int     `json:"samples"`
	Wall    int64   `json:"wall_ns"`
	CPU     int64   `json:"cpu_ns"`
}

func (l *latency) rank(times []time.Duration) {
	slices.Sort(times)
	n := len(times)
	l.Median = float64(times[(n-1)/2]+times[n/2]) / 2
	l.P99 = times[n-n/100-1].Nanoseconds()
	l.Samples = n
}
