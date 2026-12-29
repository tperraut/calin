package auth

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Identity struct{ kind, value string }

func (i Identity) String() string {
	if i.kind == "sub" {
		return "sub:" + i.value
	}
	return i.value
}

func (i Identity) GoString() string { return "Identity(" + logSafe(i.String()) + ")" }
func (i Identity) Email() string    { return i.as("email") }
func (i Identity) Subject() string  { return i.as("sub") }

func (i Identity) as(kind string) string {
	if i.kind == kind {
		return i.value
	}
	return ""
}

func Email(s string) (Identity, error) {
	if !plausible(s) {
		return Identity{}, errors.New("not a plausible email address")
	}
	return Identity{"email", strings.Map(func(c rune) rune {
		if c >= 'A' && c <= 'Z' {
			return c + 32
		}
		return c
	}, s)}, nil
}

func plausible(s string) bool {
	if len(s) > 254 || !utf8.ValidString(s) || strings.ContainsAny(s, ",;:<>()[]\"\\/*") ||
		strings.ContainsFunc(s, unicode.IsSpace) ||
		strings.ContainsFunc(s, unicode.IsControl) {
		return false
	}
	local, domain, _ := strings.Cut(s, "@")
	if local == "" || len(local) > 64 || !strings.Contains(domain, ".") {
		return false
	}
	return plausibleDomain(domain)
}

func plausibleDomain(domain string) bool {
	for label := range strings.SplitSeq(domain, ".") {
		if label == "" || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		if strings.ContainsFunc(label, invalidLabelChar) {
			return false
		}
	}
	return true
}

func invalidLabelChar(r rune) bool {
	return r != '-' && !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.Is(unicode.Other_Alphabetic, r)
}

func Subject(s string) (Identity, error) {
	if s == "" || len(s) > 255 || !utf8.ValidString(s) || strings.TrimSpace(s) != s ||
		strings.ContainsFunc(s, unicode.IsControl) {
		return Identity{}, errors.New("not a usable subject")
	}
	return Identity{"sub", s}, nil
}

type identityJSON struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

func (i Identity) MarshalJSON() ([]byte, error) { return json.Marshal(identityJSON{i.kind, i.value}) }
func (i *Identity) UnmarshalJSON(data []byte) error {
	var v identityJSON
	if err := parseObject(data, &v, "kind", "value"); err != nil {
		return err
	}
	var err error
	switch v.Kind {
	case "email":
		*i, err = Email(v.Value)
	case "sub":
		*i, err = Subject(v.Value)
	default:
		return errors.New("invalid identity kind")
	}
	return err
}

type AllowList struct{ ids []Identity }

func (l AllowList) Allows(i Identity) bool { return slices.Contains(l.ids, i) }
func (l AllowList) Identities() []Identity { return slices.Clone(l.ids) }
func parseIdentity(s string) (Identity, error) {
	if sub, ok := strings.CutPrefix(s, "sub:"); ok {
		return Subject(sub)
	}
	return Email(s)
}

func commaEntries(text string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for s := range strings.SplitSeq(text, ",") {
			if v := strings.TrimSpace(s); v != "" && !yield(v) {
				return
			}
		}
	}
}

func ParseAllowList(text string) (AllowList, []string) {
	var l AllowList
	var problems []string
	for entry := range commaEntries(text) {
		id, err := parseIdentity(entry)
		if err != nil {
			problems = append(problems, fmt.Sprintf("allow-list entry \"%s\" is %s", logSafe(entry), err))
		} else if !l.Allows(id) {
			l.ids = append(l.ids, id)
		}
	}
	if len(l.ids) == 0 && len(problems) == 0 {
		problems = append(problems, "the allow-list is empty")
	}
	if len(l.ids) > 1000 {
		problems = append(problems, "the allow-list has more than 1000 entries")
	}
	if len(problems) > 0 {
		return AllowList{}, problems
	}
	return l, nil
}
