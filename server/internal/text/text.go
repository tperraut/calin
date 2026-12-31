// Package text writes values the way they are shown to a person: bytes a program
// wrote, quoted strings and errors of the operating system.
package text

import (
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

// Lossy is b as text, with one U+FFFD for each maximal invalid sequence, as
// https://encoding.spec.whatwg.org/#utf-8-decoder replaces them.
func Lossy(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var out strings.Builder
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if r == utf8.RuneError && size == 1 {
			size = invalidPrefix(b)
		}
		out.WriteRune(r)
		b = b[size:]
	}
	return out.String()
}

// Lower is s in lower case, with the one letter that becomes two characters
// (https://www.unicode.org/Public/UCD/latest/ucd/SpecialCasing.txt).
func Lower(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "İ", "i\u0307"))
}

func invalidPrefix(b []byte) int {
	low, high, need := byte(0x80), byte(0xBF), 0
	switch lead := b[0]; {
	case lead >= 0xC2 && lead <= 0xDF:
		need = 1
	case lead >= 0xE0 && lead <= 0xEF:
		need = 2
		if lead == 0xE0 {
			low = 0xA0
		}
		if lead == 0xED {
			high = 0x9F
		}
	case lead >= 0xF0 && lead <= 0xF4:
		need = 3
		if lead == 0xF0 {
			low = 0x90
		}
		if lead == 0xF4 {
			high = 0x8F
		}
	}
	size := 1
	for size <= need && size < len(b) && b[size] >= low && b[size] <= high {
		low, high = 0x80, 0xBF
		size++
	}
	return size
}

// Quote is s in double quotes, with quotes, control and unprintable characters escaped.
func Quote(s string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		case 0:
			out.WriteString(`\0`)
		default:
			if !unicode.IsPrint(r) || unicode.In(r, unicode.Mn, unicode.Me, unicode.Other_Grapheme_Extend) {
				fmt.Fprintf(&out, `\u{%x}`, r)
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteByte('"')
	return out.String()
}

// Cut is s when it has fewer characters than limit, else its start and "…", limit characters in all.
func Cut(s string, limit int) string {
	runes := []rune(s)
	if len(runes) < limit {
		return s
	}
	return string(runes[:limit-1]) + "…"
}

// OSError is what the operating system said of err, without the path or the call Go adds:
// "No such file or directory (os error 2)".
func OSError(err error) string {
	errno, ok := Errno(err)
	if !ok {
		return err.Error()
	}
	said := errno.Error()
	return fmt.Sprintf("%s%s (os error %d)", strings.ToUpper(said[:1]), said[1:], int(errno))
}

func Errno(err error) (syscall.Errno, bool) {
	if errno, ok := errors.AsType[syscall.Errno](err); ok {
		return errno, true
	}
	switch {
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, fs.ErrNotExist):
		return syscall.ENOENT, true
	case errors.Is(err, fs.ErrExist):
		return syscall.EEXIST, true
	}
	return 0, false
}
func LogSafe(s string, limit int) string {
	var out strings.Builder
	for _, r := range s {
		if out.Len() == limit {
			return out.String() + "..."
		}
		if r < 32 || r > 126 {
			r = '?'
		}
		out.WriteRune(r)
	}
	return out.String()
}

// Uint16 reads a number, which may start with "+". People see the text of its errors.
func Uint16(s string) (uint16, error) {
	if s == "" {
		return 0, errors.New("cannot parse integer from empty string")
	}
	digits := s
	if len(s) > 1 {
		digits = strings.TrimPrefix(s, "+")
	}
	n := 0
	for _, c := range []byte(digits) {
		if c < '0' || c > '9' {
			return 0, errors.New("invalid digit found in string")
		}
		if n = n*10 + int(c-'0'); n > 65535 {
			return 0, errors.New("number too large to fit in target type")
		}
	}
	return uint16(n), nil
}
