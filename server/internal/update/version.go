package update

import (
	"regexp"
	"slices"
	"strconv"
)

// version is MAJOR, MINOR and PATCH.
type version [3]int

var versionText = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

func parseVersion(text string) (v version, ok bool) {
	parts := versionText.FindStringSubmatch(text)
	if parts == nil {
		return version{}, false
	}
	for i := range v {
		v[i], _ = strconv.Atoi(parts[i+1])
	}
	return v, true
}

func (v version) newerThan(other version) bool { return slices.Compare(v[:], other[:]) > 0 }
