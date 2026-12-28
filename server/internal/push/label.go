package push

import (
	"crypto/rand"
	"strings"
	"unicode"
)

func randomID() string { var b [16]byte; rand.Read(b[:]); return raw.EncodeToString(b[:]) }
func cleanText(s string, limit int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
	for i := range s {
		if limit == 0 {
			return s[:i]
		}
		limit--
	}
	return s
}

func token(s, word string) int {
	for i := 0; i < len(s); {
		j := strings.Index(s[i:], word)
		if j < 0 {
			return -1
		}
		i += j
		if i == 0 {
			return i
		}
		c := s[i-1]
		if !asciiAlphanumeric(c) {
			return i
		}
		i += len(word)
	}
	return -1
}

func match(s string, table ...[]string) string {
	for _, row := range table {
		for _, word := range row[1:] {
			if token(s, word) >= 0 {
				return row[0]
			}
		}
	}
	return ""
}

func DescribeUserAgent(s string) string {
	s = cleanText(s, len(s))
	if s == "" {
		return "Unknown browser"
	}
	browser := match(s, []string{"Edge", "Edg/", "Edge/", "EdgA/", "EdgiOS/"}, []string{"Opera", "OPR/", "Opera/"}, []string{"Samsung Internet", "SamsungBrowser/"}, []string{"Firefox", "Firefox/", "FxiOS/"}, []string{"Chrome", "HeadlessChrome/", "Chrome/", "CriOS/", "Chromium/"})
	if browser == "" {
		if i := token(s, "Version/"); i >= 0 && strings.Contains(s[i:], "Safari/") {
			browser = "Safari"
		} else {
			if r := []rune(s); len(r) > 60 {
				return string(r[:59]) + "…"
			}
			return s
		}
	}
	system := match(s, []string{"iPadOS", "iPad"}, []string{"iOS", "iPhone", "iPod"}, []string{"Android", "Android"}, []string{"ChromeOS", "CrOS"}, []string{"Windows", "Windows"}, []string{"macOS", "Mac OS X", "Macintosh"}, []string{"Linux", "Linux"})
	if system != "" {
		return browser + " on " + system
	}
	return browser
}

func asciiAlphanumeric(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
