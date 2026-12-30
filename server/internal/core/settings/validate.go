package settings

import (
	"calin/internal/core"
	"calin/internal/files"
	"calin/internal/git"
	"calin/internal/proto"
	"calin/internal/text"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

func validate(ctx context.Context, v *proto.Settings) error {
	if err := paths(ctx, v); err != nil {
		return err
	}
	if err := within("max_parallel", v.MaxParallel, 1, 64); err != nil {
		return err
	}
	if err := within("github_refresh_minutes", v.GithubRefreshMinutes, 0, 120); err != nil {
		return err
	}
	if err := within("update_check_minutes", v.UpdateCheckMinutes, 0, maxUpdateCheckMinutes); err != nil {
		return err
	}
	v.GithubProject = Filled(v.GithubProject)
	if p := v.GithubProject; p != nil {
		if _, ok := git.ParseProjectRef(*p); !ok {
			return core.Errorf(core.Invalid, "github_project must be owner/number or a project URL, not %s", text.Quote(*p))
		}
	}
	if err := within("max_children", v.MaxChildren, 1, 16); err != nil {
		return err
	}
	if err := within("max_depth", v.MaxDepth, 1, 8); err != nil {
		return err
	}
	if err := within("compaction_threshold_percent", v.CompactionThresholdPercent, 1, 100); err != nil {
		return err
	}
	if v.Roles != nil {
		if err := checkRoles(*v.Roles); err != nil {
			return err
		}
	}
	v.LeadRole = Filled(v.LeadRole)
	if v.LeadRole != nil && !slices.ContainsFunc(Roles(*v), func(r proto.Role) bool { return r.Name == *v.LeadRole }) {
		return core.Errorf(core.Invalid, "lead_role names %s, which is not one of the roles", *v.LeadRole)
	}
	v.DefaultRunner = Filled(v.DefaultRunner)
	for k, m := range v.DefaultModels {
		if s := Filled(&m); s != nil {
			v.DefaultModels[k] = *s
		} else {
			delete(v.DefaultModels, k)
		}
	}
	if err := fallback(v.Fallback.Order); err != nil {
		return err
	}
	if r := v.WorktreeRetention; r != nil && max(r.IdleDays, r.KeepFinished, r.ArchivedDays) > 100000 {
		return core.Errorf(core.Invalid, "worktree_retention values must be between 0 and 100000")
	}
	return nil
}
func within(name string, p *uint32, least, most uint32) error {
	if p != nil && (*p < least || *p > most) {
		return core.Errorf(core.Invalid, "%s must be between %d and %d; it is %d", name, least, most, *p)
	}
	return nil
}
func fallback(order []proto.RunnerModel) error {
	if len(order) > 8 {
		return core.Errorf(core.Invalid, "fallback.order holds at most 8 pairs")
	}
	for i, p := range order {
		p.Runner = strings.TrimSpace(p.Runner)
		if p.Runner == "" {
			return core.Errorf(core.Invalid, "every fallback pair names a runner")
		}
		p.Model = Filled(p.Model)
		if slices.ContainsFunc(order[:i], func(o proto.RunnerModel) bool { return reflect.DeepEqual(o, p) }) {
			return core.Errorf(core.Invalid, "the fallback pair %s is listed twice", p.Runner)
		}
		order[i] = p
	}
	return nil
}
func paths(ctx context.Context, v *proto.Settings) error {
	v.HomeRepo = Filled(v.HomeRepo)
	if p := v.HomeRepo; p != nil {
		if !filepath.IsAbs(*p) {
			return core.Errorf(core.Invalid, "the path of the home repo must be absolute")
		}
		info, err := git.InspectClone(ctx, *p)
		if err != nil {
			return core.Errorf(core.Invalid, "the home repo: %s", err)
		}
		if !utf8.ValidString(info.Root) {
			return core.Errorf(core.Invalid, "the path of the home repo must be valid UTF-8")
		}
		v.HomeRepo = &info.Root
	}
	var roots []string
	for _, raw := range v.ScanRoots {
		root := strings.TrimSpace(raw)
		if root == "" {
			continue
		}
		if !filepath.IsAbs(root) {
			return core.Errorf(core.Invalid, "the path of a scan root must be absolute")
		}
		real, err := files.Canonicalize(root)
		if info, e := os.Stat(real); err != nil || e != nil || !info.IsDir() {
			return core.Errorf(core.Invalid, "the scan root %s is not an existing directory", root)
		}
		if !utf8.ValidString(real) {
			return core.Errorf(core.Invalid, "the path of a scan root must be valid UTF-8")
		}
		if !slices.Contains(roots, real) {
			roots = append(roots, real)
		}
	}
	v.ScanRoots = roots
	v.CloneRoot = Filled(v.CloneRoot)
	if p := v.CloneRoot; p != nil {
		if !filepath.IsAbs(*p) {
			return core.Errorf(core.Invalid, "the path of the clone root must be absolute")
		}
		if info, err := os.Stat(*p); err == nil && !info.IsDir() {
			return core.Errorf(core.Invalid, "the clone root %s is not a directory", *p)
		}
	}
	return nil
}
