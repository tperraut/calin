package install

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"calin/internal/text"
)

const noControl = "must not contain line breaks or other control characters (the environment file cannot carry them)"

var (
	domainChars    = regexp.MustCompile("^[a-z0-9.-]+$")
	upper          = regexp.MustCompile("[A-Z]")
	digits         = regexp.MustCompile("^[0-9]+$")
	authorityChars = regexp.MustCompile(`^[a-zA-Z0-9.:\[\]-]+$`)
	username       = regexp.MustCompile("^[a-z_][a-z0-9_-]*$")
	pathChars      = regexp.MustCompile("^[a-zA-Z0-9/._+@-]+$")
)

func escaped(s string) string {
	q := text.Quote(s)
	return "`" + strings.ReplaceAll(q[1:len(q)-1], "'", "\\'") + "`"
}

func validateDomain(s string) string {
	q := "`" + s + "`"
	switch {
	case s == "":
		return "is required, for example calin.example.com"
	case strings.Contains(s, "://"):
		return q + " has a scheme; give the host name alone, for example calin.example.com"
	case strings.Contains(s, "/"):
		return q + " has a path; give the host name alone"
	case strings.ContainsAny(s, "[]"):
		return ipMessage(q)
	case strings.Contains(s, ":"):
		return q + " has a port; give the host name alone (HTTPS uses 443)"
	case upper.MatchString(s):
		return q + " must be lowercase"
	case !domainChars.MatchString(s):
		return escaped(s) + " may contain only lowercase letters, digits, hyphens and dots"
	case !strings.Contains(s, "."):
		return q + " needs at least one dot, for example calin.example.com"
	}
	return domainLabels(s, q)
}

func ipMessage(q string) string {
	return q + " is an IP address; a domain name is needed for a certificate"
}

func domainLabels(s, q string) string {
	if len(s) > 253 {
		return "is longer than 253 characters"
	}
	labels := strings.Split(s, ".")
	switch {
	case slices.Contains(labels, ""):
		return q + " has an empty label (two dots in a row, or a dot at an end)"
	case slices.ContainsFunc(labels, func(l string) bool { return len(l) > 63 }):
		return q + " has a label longer than 63 characters"
	case slices.ContainsFunc(labels, func(l string) bool { return l[0] == '-' || l[len(l)-1] == '-' }):
		return q + " has a label that starts or ends with a hyphen"
	case digits.MatchString(labels[len(labels)-1]):
		return ipMessage(q)
	}
	return ""
}

func validateIssuer(s string) string {
	q := "`" + s + "`"
	rest, https := strings.CutPrefix(s, "https://")
	host, _, _ := strings.Cut(rest, "/")
	switch {
	case s == "":
		return "is required, for example https://your-tenant.eu.auth0.com/"
	case strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0:
		return "must not contain spaces, line breaks or control characters"
	case !https:
		return q + " must start with https://"
	case strings.ContainsAny(s, "?#"):
		return q + " must not have a query or a fragment"
	case host == "":
		return q + " has no host"
	case strings.Contains(host, "@"):
		return q + " must not contain credentials"
	case !authorityChars.MatchString(host):
		return q + " has an invalid host"
	}
	return ""
}

func validateAllowedUser(s string) string {
	q := "`" + s + "`"
	switch {
	case strings.IndexFunc(s, unicode.IsControl) >= 0:
		return escaped(s) + ": " + noControl
	case strings.Contains(s, ","):
		return q + " contains a comma, which separates entries; give each entry separately"
	case strings.IndexFunc(s, unicode.IsSpace) >= 0:
		return q + " contains a space"
	case s == "sub:":
		return "`sub:` needs a subject after the colon"
	case strings.HasPrefix(s, "sub:"):
		return ""
	}
	return validateEmail(s)
}

func validateEmail(s string) string {
	q := "`" + s + "`"
	local, domain, ok := strings.Cut(s, "@")
	if !ok {
		return q + " is neither an email address nor sub:<subject>"
	}
	if local == "" || !strings.Contains(domain, ".") || strings.Contains(domain, "@") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return q + " is not a valid email address"
	}
	return ""
}

func validateUser(s string) string {
	switch {
	case s == "":
		return "is required"
	case len(s) > 32:
		return "`" + s + "` is longer than 32 characters"
	case !username.MatchString(s):
		return escaped(s) + " must start with a lowercase letter or _ and contain only lowercase letters, digits, _ and -"
	case s == "root":
		return "must not be root: the service runs unprivileged"
	}
	return ""
}

func validatePath(s string) string {
	switch {
	case !utf8.ValidString(s):
		return "is not valid UTF-8"
	case s == "":
		return "is required"
	case s[0] != '/':
		return escaped(s) + " must be absolute"
	case !pathChars.MatchString(s):
		return escaped(s) + " may contain only letters, digits, and / . _ - + @"
	}
	return pathComponents(s)
}

func pathComponents(s string) string {
	switch {
	case s == "/":
		return "must not be the root directory"
	case strings.HasSuffix(s, "/") || strings.Contains(s, "//"):
		return "`" + s + "` must not end with / or contain //"
	}
	for part := range strings.SplitSeq(s, "/") {
		if part == "." || part == ".." {
			return "`" + s + "` must not contain . or .. components"
		}
	}
	return ""
}

func validateStateDir(s string) string {
	if m := validatePath(s); m != "" {
		return m
	}
	for _, root := range []string{"/etc", "/usr", "/boot", "/proc", "/sys", "/dev", "/bin", "/sbin", "/lib", "/lib64", "/run", "/root", "/tmp", "/var/tmp"} {
		if s == root || strings.HasPrefix(s, root+"/") {
			return "`" + s + "` is a system location; the service must not own it"
		}
	}
	if strings.Count(s, "/") < 2 {
		return "`" + s + "` is a top-level directory; use a directory inside it, such as " + s + "/calin"
	}
	return ""
}
