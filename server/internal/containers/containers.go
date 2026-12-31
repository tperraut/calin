// Package containers lists the containers that agents labelled with their session, and removes one,
// through the container engines of this machine (workspace spec, section 2, "Containers of a task").
package containers

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"calin/internal/process"
	"calin/internal/text"
)

// Label is the label whose value is the id of the session that started the container.
const Label = "calin.session"

const (
	listLimit    = 3 * time.Second
	removeLimit  = time.Minute
	maxFailWords = 300
)

type Container struct {
	ID         string
	Engine     string
	Name       string
	Image      string
	Session    string
	Running    bool
	AutoRemove bool
}

// Engines asks the engines it was made with. Without any it lists nothing and removes nothing.
type Engines struct {
	programs               []string
	listLimit, removeLimit time.Duration
}

// New makes Engines of these programs, each with the command line of Docker: names looked up on
// PATH, or paths.
func New(programs ...string) *Engines {
	return &Engines{programs: programs, listLimit: listLimit, removeLimit: removeLimit}
}

// List gives every labelled container, stopped ones included. An engine that is not installed, fails
// or takes more than a few seconds adds none. A container two engines list, `docker` being an alias
// of podman, is the first one's.
func (e *Engines) List(ctx context.Context) []Container {
	ctx, cancel := context.WithTimeout(ctx, e.listLimit)
	defer cancel()
	listed := make([][]Container, len(e.programs))
	var asked sync.WaitGroup
	for at, program := range e.programs {
		asked.Go(func() {
			found, err := list(ctx, program)
			if err != nil && !errors.Is(err, exec.ErrNotFound) && !errors.Is(err, fs.ErrNotExist) {
				slog.Warn("a container engine did not list its containers", "engine", program, "err", err)
			}
			listed[at] = found
		})
	}
	asked.Wait()
	seen := map[string]bool{}
	return slices.DeleteFunc(slices.Concat(listed...), func(c Container) bool {
		again := seen[c.ID]
		seen[c.ID] = true
		return again
	})
}

// Get reads one container again. Its error, as that of Remove, is written for the user.
func (e *Engines) Get(ctx context.Context, engine, id string) (Container, error) {
	ctx, cancel := context.WithTimeout(ctx, e.listLimit)
	defer cancel()
	program, err := e.program(engine, id)
	if err != nil {
		return Container{}, err
	}
	found, err := inspect(ctx, program, id)
	if err != nil {
		return Container{}, err
	}
	if len(found) != 1 || found[0].ID != id {
		return Container{}, fmt.Errorf("%s does not know this container", engine)
	}
	return found[0], nil
}

// Remove stops the container when it runs and removes it. Volumes stay, but the engine itself
// may delete the anonymous ones of a container started with `--rm`.
func (e *Engines) Remove(ctx context.Context, engine, id string) error {
	ctx, cancel := context.WithTimeout(ctx, e.removeLimit)
	defer cancel()
	program, err := e.program(engine, id)
	if err != nil {
		return err
	}
	_, err = run(ctx, program, "container", "rm", "--force", id)
	return err
}

var fullID = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (e *Engines) program(engine, id string) (string, error) {
	if !fullID.MatchString(id) {
		return "", errors.New("not the full id of a container")
	}
	at := slices.IndexFunc(e.programs, func(program string) bool { return filepath.Base(program) == engine })
	if at < 0 {
		return "", fmt.Errorf("no container engine named %s is in use here", text.Quote(engine))
	}
	return e.programs[at], nil
}

func list(ctx context.Context, program string) ([]Container, error) {
	said, err := run(ctx, program, "container", "ls", "--all", "--quiet", "--no-trunc", "--filter", "label="+Label)
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(string(said))
	if len(ids) == 0 {
		return nil, nil
	}
	return inspect(ctx, program, ids...)
}

type inspected struct {
	ID    string `json:"Id"`
	Name  string
	State struct{ Running bool }
	// Config holds the image as the container was asked for; the one beside it is only an id.
	Config struct {
		Image  string
		Labels map[string]string
	}
	HostConfig struct{ AutoRemove bool }
}

// inspect gives those of the containers that still exist. The engines print them all, then fail
// for one that is gone.
func inspect(ctx context.Context, program string, ids ...string) ([]Container, error) {
	said, failed := run(ctx, program, append([]string{"container", "inspect"}, ids...)...)
	var read []inspected
	if err := json.Unmarshal(said, &read); err != nil || len(read) == 0 {
		return nil, cmp.Or(failed, err)
	}
	var found []Container
	for _, one := range read {
		found = append(found, Container{
			ID: one.ID, Engine: filepath.Base(program), Name: strings.TrimPrefix(one.Name, "/"), Image: one.Config.Image,
			Session: one.Config.Labels[Label], Running: one.State.Running, AutoRemove: one.HostConfig.AutoRemove,
		})
	}
	return found, nil
}

func run(ctx context.Context, program string, args ...string) ([]byte, error) {
	engine := filepath.Base(program)
	cmd := exec.Command(program, args...)
	cmd.Env = process.UserEnviron()
	// What an engine leaves running holds the containers themselves.
	ran, err := process.Run(ctx, cmd, process.Options{LeaveRunning: true})
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return nil, fmt.Errorf("%s did not answer in time", engine)
	case err != nil:
		return nil, fmt.Errorf("%s could not be run: %w", engine, err)
	case !ran.Status.Success():
		return ran.Stdout, fmt.Errorf("%s: %s", engine, failure(ran))
	}
	return ran.Stdout, nil
}

func failure(ran process.Result) string {
	said := strings.TrimSpace(text.Lossy(ran.Stderr))
	if said == "" {
		return ran.Status.String()
	}
	return text.Cut(said, maxFailWords)
}
