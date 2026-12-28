package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"calin/internal/agents"
	"calin/internal/files"
	"calin/internal/proto"
)

type Decision int

const (
	Allow Decision = iota + 1
	Deny
	Ask
)

type Verdict struct {
	Decision Decision
	Reason   string
}
type Place int

const (
	Artifacts Place = -1
	Outside   Place = -2
)

type Target struct {
	Kind    agents.AccessKind
	Write   bool
	Places  []Place
	Guarded bool
}

func (t Target) inside() bool { return len(t.Places) > 0 && !slices.Contains(t.Places, Outside) }
func (t Target) CoveredBySessionAllow() bool {
	switch t.Kind {
	case agents.Escalation:
		return false
	case agents.Files:
		return !t.Guarded && t.inside()
	case agents.Other, agents.Orchestrator:
		return true
	}
	return false
}
func Decide(mode proto.PermissionMode, t Target, repos []proto.SessionRepo) Verdict {
	if t.Kind == agents.Files {
		for _, p := range t.Places {
			if t.Write && p >= 0 && int(p) < len(repos) && repos[p].Mode == proto.RepoModeRead {
				advice := "attach it again in write mode with Calin's attach_repo tool, or ask the user to"
				if repos[p].Primary {
					advice = "tell the user: it is the session's primary repo, so only a new session can write to it"
				}
				return Verdict{Deny, fmt.Sprintf("%s is attached to this session read-only: its files cannot be changed. If the change is needed, %s.", repos[p].Name, advice)}
			}
		}
		if t.inside() && (!t.Write || !t.Guarded && mode != proto.PermissionModeAsk) {
			return Verdict{Decision: Allow}
		}
	}
	if t.Kind == agents.Orchestrator || mode == proto.PermissionModeAutonomous {
		return Verdict{Decision: Allow}
	}
	return Verdict{Decision: Ask}
}
func AttachmentsVerdict(a agents.ToolAccess, dir string) Verdict {
	if a.Kind != agents.Files || len(a.Paths) == 0 {
		return Verdict{}
	}
	root := real(dir, 40)
	for _, p := range a.Paths {
		if !a.Write && slices.Contains(strings.Split(p, "/"), "..") {
			return Verdict{}
		}
		inside := within(root, real(p, 40))
		if a.Write && inside {
			return Verdict{Deny, "the files the user attached are read-only: copy one into a repo to change it"}
		}
		if !a.Write && !inside {
			return Verdict{}
		}
	}
	if !a.Write {
		return Verdict{Decision: Allow}
	}
	return Verdict{}
}
func PlaceAccess(a agents.ToolAccess, repos []proto.SessionRepo, artifacts string) Target {
	if a.Kind != agents.Files {
		return Target{Kind: a.Kind}
	}
	if len(a.Paths) == 0 {
		return Target{Kind: agents.Other}
	}
	roots := make([]string, len(repos))
	for i, r := range repos {
		roots[i] = real(r.Path, 40)
	}
	roots = append(roots, filepath.Join(real(filepath.Dir(artifacts), 40), filepath.Base(artifacts)))
	t := Target{Kind: a.Kind, Write: a.Write}
	for _, p := range a.Paths {
		resolved := real(p, 40)
		t.Guarded = t.Guarded || gitDir(p) || gitDir(resolved)
		holder, depth := Outside, 0
		for i, root := range roots {
			if len(root) >= depth && within(root, resolved) {
				holder, depth = Place(i), len(root)
			}
		}
		if int(holder) == len(repos) {
			holder = Artifacts
		}
		t.Places = append(t.Places, holder)
	}
	return t
}
func within(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}
func gitDir(p string) bool {
	for part := range strings.SplitSeq(p, "/") {
		if strings.EqualFold(part, ".git") {
			return true
		}
	}
	return false
}
func real(path string, left int) string {
	clean := filepath.Clean(path)
	for ancestor := clean; ; ancestor = filepath.Dir(ancestor) {
		rest, _ := filepath.Rel(ancestor, clean)
		if resolved, err := files.Canonicalize(ancestor); err == nil {
			return filepath.Join(resolved, rest)
		} else if errors.Is(err, syscall.ELOOP) {
			return ""
		}
		if target, err := os.Readlink(ancestor); err == nil {
			if left == 0 {
				return ""
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(real(filepath.Dir(ancestor), left-1), target)
			}
			return real(filepath.Join(target, rest), left-1)
		}
		if ancestor == filepath.Dir(ancestor) {
			return clean
		}
	}
}
