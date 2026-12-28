package repos

import (
	"calin/internal/text"
	"encoding/json/v2"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var shellSafe = regexp.MustCompile("^[a-zA-Z0-9/._+:-]+$")

func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
func (r Report) count() string {
	switch len(r.Repos) {
	case 0:
		if len(r.ScanRoots) == 0 {
			return "a commented example"
		}
		return "no clone found; a commented example"
	case 1:
		return "1 repo"
	default:
		return fmt.Sprintf("%d repos", len(r.Repos))
	}
}
func Summary(r Report, server string) string {
	var b strings.Builder
	root := text.Lossy([]byte(r.Root))
	if r.Initialized {
		fmt.Fprintf(&b, "Initialized a git repository in %s.\n", root)
	}
	fmt.Fprintf(&b, "Home repo: %s\n", root)
	var tops []string
	if len(r.Created) > 0 {
		b.WriteString("\nCreated:\n")
		for _, path := range r.Created {
			top, _, _ := strings.Cut(path, "/")
			tops = append(tops, top)
			if path == HomeFilePath {
				path += " (" + r.count() + ")"
			}
			b.WriteString("  " + path + "\n")
		}
	}
	if len(r.Kept) > 0 {
		b.WriteString("\nKept as they were:\n  " + strings.Join(r.Kept, "\n  ") + "\n")
	}
	for _, note := range r.Notes {
		b.WriteString("\nNote: " + note + "\n")
	}
	b.WriteString("\nNext steps:\n  1. Review " + HomeFilePath + ": names, URLs, and the commented setup and checks lines.\n")
	if len(tops) == 0 {
		b.WriteString("  2. Commit any changes you made.\n")
	} else {
		fmt.Fprintf(&b, "  2. Commit:\n       cd %s\n       git add %s\n       git commit -m \"Calin home repo\"\n", shellQuote(root), strings.Join(slices.Compact(tops), " "))
	}
	roots := slices.Clone(r.ScanRoots)
	for i, path := range roots {
		roots[i] = text.Lossy([]byte(path))
	}
	scan := strings.Join(roots, ", ")
	if len(roots) == 0 {
		scan = "the folders that hold your clones"
		roots = []string{"/path/to/your/clones"}
	}
	fmt.Fprintf(&b, "  3. Start Calin (`calin serve`), open Settings, set these and save:\n       Home repo:  %s\n       Scan roots: %s\n", root, scan)
	body, err := json.Marshal(struct {
		Home string   `json:"home_repo"`
		Scan []string `json:"scan_roots"`
	}{root, roots})
	if err != nil {
		panic(err)
	}
	fmt.Fprintf(&b, "     Or, from this machine (this replaces all of Calin's settings):\n       curl -X PUT %s/api/v1/settings -H 'Content-Type: application/json' \\\n         -d %s\n", server, shellQuote(string(body)))
	fmt.Fprintf(&b, "  4. Optionally, see how %s would link skills/, agents/, commands/ and\n     CLAUDE.md into ~/.claude:\n       %s/%s --dry-run\n", LinkScript, shellQuote(root), LinkScript)
	return b.String()
}
