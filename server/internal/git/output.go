package git

import (
	"bytes"
	"iter"
	"strconv"
	"strings"

	"calin/internal/text"
)

// fields gives the NUL-separated fields of what git printed with `-z`, empty ones left out.
func fields(out []byte) iter.Seq[[]byte] {
	return func(yield func([]byte) bool) {
		for field := range bytes.SplitSeq(out, []byte{0}) {
			if len(field) > 0 && !yield(field) {
				return
			}
		}
	}
}

// statusRecords gives the entries of `git status --porcelain -z`, a rename or a copy once.
func statusRecords(status []byte) iter.Seq[[]byte] {
	return func(yield func([]byte) bool) {
		source := false
		for entry := range fields(status) {
			if source {
				source = false
				continue
			}
			// `XY to\0from\0`: a rename or a copy names its source in the next field.
			source = len(entry) >= 2 && bytes.ContainsAny(entry[:2], "RC")
			if !yield(entry) {
				return
			}
		}
	}
}

func count[T any](seq iter.Seq[T]) int {
	n := 0
	for range seq {
		n++
	}
	return n
}

// lines are the lines of s, without their ends.
func lines(s string) []string {
	var split []string
	for line := range strings.Lines(s) {
		if cut, ended := strings.CutSuffix(line, "\n"); ended {
			line = strings.TrimSuffix(cut, "\r")
		}
		split = append(split, line)
	}
	return split
}

// parseCount reads what a counting command printed; shown names it in the error.
func parseCount(out, shown string) (uint32, error) {
	n, err := strconv.ParseUint(strings.TrimSpace(out), 10, 32)
	if err != nil {
		return 0, &CommandError{shown, "unexpected output " + text.Quote(out)}
	}
	return uint32(n), nil
}

// parseUint32 reads digits, which one `+` may come before.
func parseUint32(s string) (uint32, bool) {
	n, err := strconv.ParseUint(strings.TrimPrefix(s, "+"), 10, 32)
	return uint32(n), err == nil
}
