package importer

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"calin/internal/core"
	"calin/internal/core/automations"
	"calin/internal/files"
	"calin/internal/proto"
	"calin/internal/text"
)

var errNewerVersion = errors.New("unsupported version")

type proposals struct {
	Proposals []proto.RepoProposal `json:"proposals"`
}

func decodeConfig[T any](data []byte, required ...string) (T, error) {
	var value T
	if data == nil {
		return value, nil
	}
	var header struct {
		Version uint32 `json:"version"`
	}
	if json.Unmarshal(data, &header) != nil {
		return value, errors.New("invalid configuration")
	}
	if header.Version > 1 {
		return value, fmt.Errorf("%w %d", errNewerVersion, header.Version)
	}
	if core.CheckObject(data, required) != nil || json.Unmarshal(data, &value) != nil {
		return value, errors.New("invalid configuration")
	}
	return value, nil
}

func merge[T any](src, dst []byte, fields ...string) (T, T, error) {
	a, err := decodeConfig[T](src, fields...)
	if err != nil {
		return a, a, fromSource(err)
	}
	b, err := decodeConfig[T](dst, fields...)
	return a, b, err
}

func (j *job) settings(data []byte) (any, error) {
	s, err := decodeConfig[proto.Settings](data)
	if err != nil {
		return nil, fromSource(err)
	}
	unsafe := func(path string) bool {
		if !filepath.IsAbs(path) || files.Within(j.source.Root(), path) {
			return true
		}
		real, err := files.Resolve(path)
		return err != nil || files.Within(j.source.Root(), real)
	}
	if s.CloneRoot != nil && unsafe(*s.CloneRoot) {
		s.CloneRoot = nil
	}
	s.ScanRoots = slices.DeleteFunc(s.ScanRoots, unsafe)
	s.HomePull = new(false)
	s.ProjectAutoMove = new(false)
	return s, nil
}

func (j *job) proposals(src, dst []byte) (any, error) {
	from, to, err := merge[proposals](src, dst)
	if err != nil {
		return nil, err
	}
	count := len(to.Proposals)
	for _, p := range from.Proposals {
		p.RepoID = j.repos.Resolve(p.RepoID)
		if !slices.ContainsFunc(to.Proposals, func(q proto.RepoProposal) bool { return q.ID == p.ID || q.RepoID == p.RepoID && q.Key == p.Key }) {
			to.Proposals = append(to.Proposals, p)
		}
	}
	if dst != nil && count == len(to.Proposals) {
		return nil, nil
	}
	return to, nil
}

func (j *job) jobs(src, dst []byte) (any, error) {
	from, to, err := merge[automations.File](src, dst, "version", "automations")
	if err != nil {
		return nil, err
	}
	count := len(to.Automations)
	for _, a := range from.Automations {
		if slices.ContainsFunc(to.Automations, func(b automations.Stored) bool { return a.ID == b.ID }) {
			continue
		}
		a.Enabled = false
		a.EnabledAt = nil
		j.repos.Attachments(a.Session.Repos)
		switch trigger := a.Trigger.(type) {
		case *proto.TriggerIssue:
			trigger.RepoID = j.repos.Resolve(trigger.RepoID)
		case *proto.TriggerPullRequest:
			trigger.RepoID = j.repos.Resolve(trigger.RepoID)
		case *proto.TriggerSchedule:
		}
		to.Automations = append(to.Automations, a)
	}
	if dst != nil && count == len(to.Automations) {
		return nil, nil
	}
	to.Version = 1
	return to, nil
}

func (j *job) skipConfig(path string, err error) bool {
	return failedSource(err) && !(path == j.target.ReposPath() && errors.Is(err, errNewerVersion))
}

func (j *job) configure(options Options) error {
	var ready []string
	for _, path := range []string{j.target.ReposPath(), j.target.RepoProposalsPath(), j.target.AutomationsPath(), j.target.SettingsPath()} {
		name := filepath.Base(path)
		value, err := j.config(path, options)
		if errors.Is(err, os.ErrNotExist) {
			j.report.note("no " + name + " to import")
			continue
		}
		if j.skipConfig(path, err) {
			j.report.note(fmt.Sprintf("skipped %s: %s", name, text.OSError(err)))
			continue
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if value == nil {
			continue
		}
		if err := core.WriteJSON(filepath.Join(j.stage.Root(), name), value); err != nil {
			return err
		}
		ready = append(ready, path)
	}
	for _, path := range ready {
		name := filepath.Base(path)
		if err := j.rename(filepath.Join(j.stage.Root(), name), path); err != nil {
			return err
		}
		j.report.note("imported " + name)
	}
	return nil
}

func (j *job) config(path string, options Options) (any, error) {
	data, err := j.root.read(filepath.Base(path))
	if err != nil && !(path == j.target.SettingsPath() && errors.Is(err, os.ErrNotExist)) {
		return nil, err
	}
	existing, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return j.mergeConfig(path, data, existing, options)
}

func (j *job) mergeConfig(path string, data, existing []byte, options Options) (any, error) {
	switch path {
	case j.target.ReposPath():
		return j.registry(data, existing)
	case j.target.AutomationsPath():
		return j.jobs(data, existing)
	case j.target.RepoProposalsPath():
		return j.proposals(data, existing)
	default:
		value, err := j.settings(data)
		if existing != nil && (data == nil || !options.OverwriteSettings) {
			j.report.note("kept Go settings")
			return nil, err
		}
		return value, err
	}
}
