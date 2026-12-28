package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func diff(expected, actual string) string {
	lines := func(s string) []string {
		if s == "" {
			return nil
		}
		return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	}
	a, b := lines(expected), lines(actual)
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i][j+1], lcs[i+1][j])
			}
		}
	}
	var out strings.Builder
	for i, j := 0, 0; i < len(a) || j < len(b); {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			out.WriteString("  " + a[i] + "\n")
			i++
			j++
		case j < len(b) && (i == len(a) || lcs[i][j+1] >= lcs[i+1][j]):
			out.WriteString("+ " + b[j] + "\n")
			j++
		default:
			out.WriteString("- " + a[i] + "\n")
			i++
		}
	}
	return out.String()
}

func golden(t *testing.T, name string, b Builder) {
	i := build(t, b)
	plan, err := InstallPlan(i, "/root/calin-staging")
	check(t, err)
	outputs := map[string]string{
		"calin.service": RenderUnit(i.Layout()),
		"calin.env":     RenderEnv(i),
		"calin.caddy":   RenderCaddy(i.Domain(), i.Layout()),
		"install.txt":   RenderSteps(plan.Steps),
		"uninstall.txt": Uninstall(i).String(),
	}
	for _, f := range plan.Files {
		if f.Content() != outputs[f.StagingName] {
			t.Errorf("different staged %s", f.StagingName)
		}
	}
	for file, actual := range outputs {
		expected, err := os.ReadFile(filepath.Join("../../../crates/calin-install/golden", name, file))
		check(t, err)
		if string(expected) != actual {
			t.Errorf("%s differs\n%s", file, diff(string(expected), actual))
		}
	}
}
func TestTypical(t *testing.T) { golden(t, "typical", typical()) }
func TestAwkward(t *testing.T) { golden(t, "awkward", awkward()) }
func TestDiff(t *testing.T)    { equal(t, diff("a\nb\nc\n", "a\nx\nc\n"), "  a\n+ x\n- b\n  c\n") }
