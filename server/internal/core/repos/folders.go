package repos

import (
	"calin/internal/core"
	"calin/internal/files"
	"calin/internal/proto"
	"calin/internal/text"
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"
)

const MaxFolders = 1000

func Absolute(path string) error {
	if !filepath.IsAbs(path) {
		return core.Errorf(core.Invalid, "%s is not an absolute path.", path)
	}
	return nil
}
func ioSentence(err error, verb, path string) error {
	reason := text.OSError(err)
	switch {
	case errors.Is(err, os.ErrPermission):
		reason = "permission denied"
	case errors.Is(err, syscall.ENOTDIR):
		reason = "a part of the path is a file, not a directory"
	case errors.Is(err, syscall.EROFS):
		reason = "the file system is read-only"
	}
	return core.Errorf(core.Conflict, "Cannot %s %s: %s.", verb, text.Lossy([]byte(path)), reason)
}
func ListFolders(path *string, hidden bool) (proto.FolderListing, error) {
	var result proto.FolderListing
	home, _ := os.UserHomeDir()
	if filepath.IsAbs(home) {
		home, _ = files.Canonicalize(home)
	} else {
		home = ""
	}
	home = cmp.Or(home, "/")
	if path == nil {
		path = &home
	}
	if err := Absolute(*path); err != nil {
		return result, err
	}
	folder, err := files.Canonicalize(*path)
	if os.IsNotExist(err) {
		return result, core.Errorf(core.Missing, "%s does not exist.", *path)
	}
	if err != nil {
		return result, ioSentence(err, "read", *path)
	}
	if !isDir(folder) {
		return result, core.Errorf(core.Invalid, "%s is a file, not a folder.", folder)
	}
	dir, err := os.Open(folder)
	if err != nil {
		return result, ioSentence(err, "read", folder)
	}
	defer dir.Close()
	result.Path = text.Lossy([]byte(folder))
	result.Home = text.Lossy([]byte(home))
	if folder != "/" {
		result.Parent = new(filepath.Dir(result.Path))
	}
	result.Git = holdsGit(folder)
	entries, _ := dir.Readdirnames(10 * MaxFolders)
	for _, name := range entries {
		if utf8.ValidString(name) && (hidden || !strings.HasPrefix(name, ".")) && isDir(folder+"/"+name) {
			result.Folders = append(result.Folders, proto.FolderEntry{Name: name, Git: holdsGit(folder + "/" + name)})
		}
	}
	slices.SortFunc(result.Folders, func(a, b proto.FolderEntry) int {
		return cmp.Or(strings.Compare(lower(a.Name), lower(b.Name)), strings.Compare(a.Name, b.Name))
	})
	result.Truncated = len(result.Folders) > MaxFolders || len(entries) == 10*MaxFolders
	result.Folders = result.Folders[:min(len(result.Folders), MaxFolders)]
	return result, nil
}
func lower(s string) string  { return strings.ToLower(strings.ReplaceAll(s, "İ", "i\u0307")) }
func isDir(path string) bool { info, e := os.Stat(path); return e == nil && info.IsDir() }
