package auth

import (
	"strings"
	"unicode"
)

type LoadedFile string

const (
	Missing LoadedFile = "missing"
	Loaded  LoadedFile = "loaded"
	Corrupt LoadedFile = "corrupt"
)

func cleanText(text string) string {
	var b strings.Builder
	n := 0
	for _, r := range text {
		if !unicode.IsControl(r) {
			b.WriteRune(r)
			n++
			if n == 200 {
				break
			}
		}
	}
	return b.String()
}
