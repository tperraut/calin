package git

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"calin/internal/proto"
)

const maxReferences = 20

var closingKeywords = []string{
	"resolved", "resolves", "resolve", "closed", "closes", "close", "fixed", "fixes", "fix",
}

// IssueReferences are the issues the pull request number of repository (`owner/name`, "" when not
// known) refers to: GitHub's closing references, then closing words in the body, then the title's
// references. Each once, never the pull request itself, at most 20.
//
// GitHub's references stay empty for a pull request that does not target the default branch, so
// the text is read too.
func IssueReferences(repository string, number uint32, closing []proto.IssueReference, title, body string) []proto.IssueReference {
	var found []proto.IssueReference
	for _, reference := range slices.Concat(closing, closingWords(body), hashReferences(title), closingWords(title)) {
		if reference.Repository == "" {
			reference.Repository = repository
		}
		same := func(one proto.IssueReference) bool {
			return one.Number == reference.Number && strings.EqualFold(one.Repository, reference.Repository)
		}
		own := same(proto.IssueReference{Repository: repository, Number: number})
		if reference.Repository != "" && !own && !slices.ContainsFunc(found, same) && len(found) < maxReferences {
			found = append(found, reference)
		}
	}
	return found
}

func isAlphanumeric(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Other_Alphabetic, r)
}

func isWordRune(r rune) bool { return isAlphanumeric(r) || r == '_' }

func isASCIIAlphanumeric(r rune) bool {
	return r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

func startsWord(text string, at int) bool {
	before, size := utf8.DecodeLastRuneInString(text[:at])
	return size == 0 || !isAlphanumeric(before) && !strings.ContainsRune("_/.-:&#", before)
}

func startsWithWordRune(text string) bool {
	next, size := utf8.DecodeRuneInString(text)
	return size > 0 && isWordRune(next)
}

func numberAt(text string) (number uint32, digits int, ok bool) {
	digits = len(text) - len(strings.TrimLeft(text, "0123456789"))
	if digits > 9 || startsWithWordRune(text[digits:]) {
		return 0, 0, false
	}
	number, ok = parseUint32(text[:digits])
	return number, digits, ok && number > 0
}

func nameLength(text, extra string) int {
	return len(text) - len(strings.TrimLeftFunc(text, func(r rune) bool {
		return isASCIIAlphanumeric(r) || strings.ContainsRune(extra, r)
	}))
}

func namedReference(text, separator string) (reference proto.IssueReference, length int, ok bool) {
	owner := nameLength(text, "-")
	rest, slash := strings.CutPrefix(text[owner:], "/")
	name := nameLength(rest, "._-")
	rest, separated := strings.CutPrefix(rest[name:], separator)
	number, digits, numbered := numberAt(rest)
	if !slash || !separated || !numbered || owner == 0 || name == 0 {
		return reference, 0, false
	}
	repository := text[:owner+1+name]
	return proto.IssueReference{Repository: repository, Number: number}, len(repository) + len(separator) + digits, true
}

func hashReference(text string) (reference proto.IssueReference, length int, ok bool) {
	if rest, hash := strings.CutPrefix(text, "#"); hash {
		number, digits, ok := numberAt(rest)
		return proto.IssueReference{Number: number}, 1 + digits, ok
	}
	return namedReference(text, "#")
}

func linkReference(text string) (reference proto.IssueReference, length int, ok bool) {
	for _, scheme := range []string{"https://github.com/", "http://github.com/"} {
		if hasPrefixFold(text, scheme) {
			reference, length, ok = namedReference(text[len(scheme):], "/issues/")
			return reference, len(scheme) + length, ok
		}
	}
	return reference, 0, false
}

func hasPrefixFold(text, prefix string) bool {
	return len(text) >= len(prefix) && strings.EqualFold(text[:len(prefix)], prefix)
}

func hashReferences(text string) []proto.IssueReference {
	var found []proto.IssueReference
	for at := 0; at < len(text); {
		if utf8.RuneStart(text[at]) && startsWord(text, at) {
			if reference, length, ok := hashReference(text[at:]); ok {
				found = append(found, reference)
				at += length
				continue
			}
		}
		at++
	}
	return found
}

func closingWords(text string) []proto.IssueReference {
	var found []proto.IssueReference
	for at := 0; at < len(text); {
		word := keywordAt(text, at)
		if word == 0 {
			at++
			continue
		}
		rest := strings.TrimLeft(text[at+word:], " ")
		rest = strings.TrimLeft(strings.TrimPrefix(rest, ":"), " ")
		for {
			reference, length, ok := linkReference(rest)
			if !ok {
				reference, length, ok = hashReference(rest)
			}
			if !ok {
				break
			}
			found = append(found, reference)
			rest = rest[length:]
			next, comma := strings.CutPrefix(strings.TrimLeft(rest, " "), ",")
			if !comma {
				break
			}
			rest = strings.TrimLeft(next, " ")
		}
		at = len(text) - len(rest)
	}
	return found
}

func keywordAt(text string, at int) int {
	if before, size := utf8.DecodeLastRuneInString(text[:at]); !utf8.RuneStart(text[at]) || size > 0 && isWordRune(before) {
		return 0
	}
	for _, word := range closingKeywords {
		if hasPrefixFold(text[at:], word) {
			if startsWithWordRune(text[at+len(word):]) {
				return 0
			}
			return len(word)
		}
	}
	return 0
}
