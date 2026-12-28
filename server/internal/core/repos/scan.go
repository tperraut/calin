package repos

import (
	"calin/internal/git"
	"context"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

type clone struct {
	git.CloneInfo
	name, key string
	direct    bool
}

func holdsGit(dir string) bool { _, err := os.Lstat(dir + "/.git"); return err == nil }
func scan(ctx context.Context, roots []string) []clone {
	var found []clone
	seen := map[string]bool{}
	var visit func(string, int)
	visit = func(dir string, depth int) {
		if ctx.Err() != nil {
			return
		}
		if holdsGit(dir) {
			info, e := git.InspectClone(ctx, dir)
			if e == nil && !seen[info.Root] && utf8.ValidString(info.Root) && info.Root != "/" {
				c := clone{CloneInfo: info, name: filepath.Base(info.Root), direct: depth == 1}
				if info.RemoteURL != nil {
					c.key = URLKey(*info.RemoteURL)
				}
				found = append(found, c)
				seen[info.Root] = true
			}
			return
		}
		if depth == 3 {
			return
		}
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() && utf8.ValidString(name) && !strings.HasPrefix(name, ".") && name != "node_modules" && name != "target" {
				visit(dir+"/"+name, depth+1)
			}
		}
	}
	for _, root := range roots {
		visit(root, 0)
	}
	return found
}
