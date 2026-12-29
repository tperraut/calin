// Package core holds what every part of the server's core shares: the data directory, the
// errors, ids and titles. Its subpackages import it; it imports none of them.
package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// EnvHome overrides the data directory.
const EnvHome = "CALIN_HOME"

// EnvArtifactsDir is set in the environment of every agent: the session's artifacts folder.
const EnvArtifactsDir = "CALIN_ARTIFACTS_DIR"

const (
	artifactsFolder = "artifacts"
	defaultDir      = ".calin"
)

var ErrNoUserHome = errors.New("cannot find the user's home directory; set " + EnvHome + " or pass --home")

// Home is the root of Calin's machine-local state (design spec, "State on disk"). Every path
// Calin writes to is derived here.
type Home struct{ root string }

func NewHome(root string) Home { return Home{root} }

func (h Home) Root() string { return h.root }

func (h Home) join(name string) string { return filepath.Join(h.root, name) }

// DBPath is the SQLite index.
func (h Home) DBPath() string { return h.join("calin.db") }

// LockPath is held locked by the process that owns the data directory.
func (h Home) LockPath() string { return h.join("calin.lock") }

// ReposPath holds the repos registered on this machine.
func (h Home) ReposPath() string { return h.join("repos.json") }

// RepoProposalsPath holds the commands agents proposed for repos (workspace spec, section 6).
func (h Home) RepoProposalsPath() string { return h.join("repo_proposals.json") }

// AutomationsPath holds the automations with their runs (integrations spec, section 3).
func (h Home) AutomationsPath() string { return h.join("automations.json") }

func (h Home) SettingsPath() string { return h.join("settings.json") }

// HomePullPath says when the home repo was last pulled well (workspace spec, section 8).
func (h Home) HomePullPath() string { return h.join("home-pull.json") }

// DefaultCloneRoot is where declared repos are cloned to when the settings name no place.
func (h Home) DefaultCloneRoot() string { return h.join("repos") }

func (h Home) SessionsDir() string { return h.join("sessions") }

func (h Home) SessionDir(sessionID string) string {
	return filepath.Join(h.SessionsDir(), sessionID)
}

// LogPath is the session's append-only event log.
func (h Home) LogPath(sessionID string) string {
	return filepath.Join(h.SessionDir(sessionID), "events.ndjson")
}

// MetaPath is what the session was created with.
func (h Home) MetaPath(sessionID string) string {
	return filepath.Join(h.SessionDir(sessionID), "session.json")
}

// ImportedPath marks a session copied from another data directory: it is only read here.
func (h Home) ImportedPath(sessionID string) string {
	return filepath.Join(h.SessionDir(sessionID), "imported.json")
}

// AttachmentsDir holds the files sent with the session's messages (workspace spec, section 1).
func (h Home) AttachmentsDir(sessionID string) string {
	return filepath.Join(h.SessionDir(sessionID), "attachments")
}

// UploadsDir holds the uploads not sent with a message yet.
func (h Home) UploadsDir() string { return h.join("uploads") }

// WorkDir holds the worktrees of the session's `write` repos, one per repo name.
func (h Home) WorkDir(sessionID string) string {
	return filepath.Join(h.SessionDir(sessionID), "work")
}

// ArtifactsDir is where the session's agents create the files meant for the user to read
// (workspace spec, section 7).
func (h Home) ArtifactsDir(sessionID string) string {
	return filepath.Join(h.WorkDir(sessionID), artifactsFolder)
}

// ResolveHome returns the data directory: explicit (the --home flag) if given, else CALIN_HOME,
// else ~/.calin. This is the only place that reads the environment for it.
func ResolveHome(explicit *string) (Home, error) {
	return homeFrom(explicit, os.Getenv(EnvHome), userHome())
}

func homeFrom(explicit *string, env, user string) (Home, error) {
	root, err := pickRoot(explicit, env, user)
	if err != nil {
		return Home{}, err
	}
	if root == "" {
		return Home{}, fmt.Errorf("cannot resolve the data directory: %w", errEmptyPath)
	}
	resolve := filepath.Abs
	if goesUp(root) {
		resolve = landing
	}
	absolute, err := resolve(root)
	if err != nil {
		return Home{}, fmt.Errorf("cannot resolve the data directory: %w", err)
	}
	return NewHome(absolute), nil
}

var errEmptyPath = errors.New("cannot make an empty path absolute")

func pickRoot(explicit *string, env, user string) (string, error) {
	switch {
	case explicit != nil:
		return *explicit, nil
	case env != "":
		return env, nil
	case user != "":
		return filepath.Join(user, defaultDir), nil
	default:
		return "", ErrNoUserHome
	}
}

func userHome() string {
	if home := os.Getenv("HOME"); home != "" {
		return home
	}
	if account, err := user.Current(); err == nil {
		return account.HomeDir
	}
	return ""
}

// landing is where the kernel would end up for path, which need not exist: ".." is read after
// the links before it, unlike filepath.Clean.
func landing(path string) (string, error) {
	if path == "" {
		return "", errEmptyPath
	}
	if !filepath.IsAbs(path) {
		here, err := syscall.Getwd()
		if err != nil {
			return "", err
		}
		path = here + "/" + path
	}
	resolved, rest, links := "/", strings.Split(path, "/"), 0
	for len(rest) > 0 {
		name := rest[0]
		rest = rest[1:]
		next := filepath.Join(resolved, name)
		if name == "" || name == "." || name == ".." {
			resolved = next
			continue
		}
		target, err := os.Readlink(next)
		switch {
		case err == nil:
			if links++; links > 40 {
				return "", syscall.ELOOP
			}
			if filepath.IsAbs(target) {
				resolved = "/"
			}
			rest = append(strings.Split(target, "/"), rest...)
		case errors.Is(err, syscall.EINVAL), errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
			resolved = next
		default:
			return "", err
		}
	}
	return resolved, nil
}

func goesUp(path string) bool { return slices.Contains(strings.Split(path, "/"), "..") }
