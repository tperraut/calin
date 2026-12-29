package repos

import (
	"calin/internal/core"
	"strings"
)

func URLKey(url string) string {
	url = strings.TrimSpace(url)
	if scheme, rest, ok := strings.Cut(url, "://"); ok {
		authority, path, slash := strings.Cut(rest, "/")
		if core.LowerASCII(scheme) == "file" {
			if slash {
				path = "/" + path
			}
			return "local:" + trimPath(path)
		}
		return remote(authority, path)
	}
	if host, path, ok := strings.Cut(url, ":"); ok && host != "" && !strings.Contains(host, "/") && host[0] != '.' && host[0] != '~' {
		return remote(host, path)
	}
	return "local:" + trimPath(url)
}
func remote(authority, path string) string {
	host := authority[strings.LastIndexByte(authority, '@')+1:]
	if strings.HasPrefix(host, "[") {
		if end := strings.IndexByte(host, ']'); end >= 0 {
			host = host[:end+1]
		}
	} else {
		host, _, _ = strings.Cut(host, ":")
	}
	return core.LowerASCII(host) + "/" + strings.TrimLeft(trimPath(path), "/")
}
func trimPath(s string) string {
	return strings.TrimRight(strings.TrimSuffix(strings.TrimRight(s, "/"), ".git"), "/")
}
