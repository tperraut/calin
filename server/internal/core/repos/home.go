package repos

import (
	"context"
	"embed"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"calin/internal/core"
	"calin/internal/files"
	"calin/internal/git"
	"calin/internal/proto"
)

const LinkScript = "scripts/link-claude.sh"

//go:embed templates/*
var templates embed.FS

type Report struct {
	Root                     string
	Initialized              bool
	Created, Kept, ScanRoots []string
	Repos                    []Found
	Notes                    []string
}

var scaffold = []string{
	HomeFilePath,
	".calin/workflows/implement-and-check.yaml",
	".calin/workflows/implement-review-ship.yaml",
	".calin/workflows/cross-review.yaml",
	LinkScript,
	"README.md",
	"skills/.gitkeep", "agents/.gitkeep", "commands/.gitkeep",
}

func template(name string) string {
	data, err := templates.ReadFile("templates/" + filepath.Base(name))
	if err != nil {
		panic(err)
	}
	return string(data)
}
func exists(path string) bool { _, e := os.Lstat(path); return e == nil }
func inspect(path string) (proto.HomeSetupPlan, error) {
	var p proto.HomeSetupPlan
	if err := Absolute(path); err != nil {
		return p, err
	}
	info, err := os.Stat(path)
	if err == nil && !info.IsDir() {
		return p, core.Errorf(core.Invalid, "%s is a file, not a directory.", path)
	}
	if err != nil && !os.IsNotExist(err) {
		return p, ioSentence(err, "read", path)
	}
	p.Path = path
	p.Exists = err == nil
	p.GitInit = !p.Exists || !holdsGit(path)
	return p, nil
}
func checked(path string) (string, error) {
	dir, err := files.Canonicalize(path)
	if err != nil {
		return "", ioSentence(err, "read", path)
	}
	for _, item := range scaffold {
		if _, err := git.ResolvePath(dir, item); err != nil {
			return "", core.GitFailure(err)
		}
	}
	return dir, nil
}
func (r *Report) populate(plan bool, src string) error {
	entries, err := os.ReadDir(r.Root)
	if err != nil && !os.IsNotExist(err) {
		return ioSentence(err, "read", r.Root)
	}
	readme := ""
	for _, entry := range entries {
		if utf8.ValidString(entry.Name()) && strings.HasPrefix(core.LowerASCII(entry.Name()), "readme") {
			readme = entry.Name()
			r.Kept = append(r.Kept, readme)
			break
		}
	}
	for _, item := range scaffold {
		if item == "README.md" && readme != "" {
			continue
		}
		name := strings.TrimSuffix(item, ".gitkeep")
		if exists(r.Root + "/" + strings.TrimSuffix(name, "/")) {
			r.Kept = append(r.Kept, name)
			continue
		}
		if !plan {
			if err := r.writeNew(item, src); err != nil {
				return err
			}
		} else {
			r.Created = append(r.Created, item)
		}
	}
	return nil
}
func Plan(dir string) (proto.HomeSetupPlan, error) {
	p, err := inspect(dir)
	if err != nil {
		return p, err
	}
	if p.Exists {
		p.Path, err = checked(dir)
		if err != nil {
			return p, err
		}
	}
	r := Report{Root: p.Path}
	err = r.populate(true, "")
	p.Create, p.Keep = r.Created, r.Kept
	return p, err
}

func scanRoots(roots []string) ([]string, error) {
	var out []string
	for _, path := range roots {
		if err := Absolute(path); err != nil {
			return nil, err
		}
		real, e := files.Canonicalize(path)
		if e != nil || !isDir(real) {
			return nil, core.Errorf(core.Invalid, "The scan directory %s does not exist or is not a directory.", path)
		}
		if !slices.Contains(out, real) {
			out = append(out, real)
		}
	}
	return out, nil
}
func Init(ctx context.Context, dir string, roots []string) (Report, error) {
	var r Report
	p, err := inspect(dir)
	if err != nil {
		return r, err
	}
	r.ScanRoots, err = scanRoots(roots)
	if err != nil {
		return r, err
	}
	if p.Exists {
		if _, err = checked(dir); err != nil {
			return r, err
		}
	}
	ctx = context.WithoutCancel(ctx)
	if _, err = git.Version(ctx); err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, exec.ErrNotFound) {
			return r, core.Errorf(core.Conflict, "git was not found. Install git, or put it on PATH, and run this again.")
		}
		return r, core.Errorf(core.Conflict, "git cannot be run: %s.", err)
	}
	if !p.Exists {
		if err = os.MkdirAll(dir, 0777); err != nil {
			return r, ioSentence(err, "create", dir)
		}
	}
	r.Root, err = checked(dir)
	if err != nil {
		return r, err
	}
	if p.GitInit {
		if err = git.InitRepository(ctx, r.Root); err != nil {
			return r, core.GitFailure(err)
		}
		r.Initialized = true
	}
	var src string
	if exists(r.Root + "/" + HomeFilePath) {
		if len(r.ScanRoots) > 0 {
			r.Notes = append(r.Notes, HomeFilePath+" already exists, so the scan was not used; nothing in it changed.")
		}
	} else {
		r.Repos, r.Notes, err = Scan(ctx, r.ScanRoots, r.Root)
		if err != nil {
			return r, err
		}
		src = Render(r.Repos, r.ScanRoots)
	}
	err = r.populate(false, src)
	return r, err
}
func (r *Report) writeNew(item, src string) error {
	path, err := git.ResolvePath(r.Root, item)
	if err != nil {
		return core.GitFailure(err)
	}
	rel, err := filepath.Rel(r.Root, path)
	if err != nil {
		return core.Storage(err)
	}
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return ioSentence(err, "read", r.Root)
	}
	defer root.Close()
	if filepath.Base(item) == ".gitkeep" {
		src = ""
		err = root.Mkdir(filepath.Dir(rel), 0777)
	} else {
		if item != HomeFilePath {
			src = template(item)
		}
		err = root.MkdirAll(filepath.Dir(rel), 0777)
	}
	if err != nil {
		return ioSentence(err, "create", filepath.Dir(path))
	}
	mode := os.FileMode(0644)
	if item == LinkScript {
		mode = 0755
	}
	f, err := root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if os.IsExist(err) {
		r.Kept = append(r.Kept, item)
		return nil
	}
	if err == nil {
		_, err = f.WriteString(src)
		if closed := f.Close(); err == nil {
			err = closed
		}
	}
	if err != nil {
		return ioSentence(err, "write", path)
	}
	r.Created = append(r.Created, item)
	return nil
}
