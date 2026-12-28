package git

import (
	"testing"

	"calin/internal/proto"
)

func TestOnlyASCIILettersOfARemoteAreReadInAnyCase(t *testing.T) {
	isTrue(t, isGitHubURL("https://GITHUB.com/acme/api"))
	isTrue(t, !isGitHubURL("https://G\u0130THUB.com/acme/api"))
	isTrue(t, !sameName("\u212aey", "key") && sameName("KEY", "key"))
	isTrue(t, !sameName("\xff", "\xfe"))
	refers(t, 1, "", "close\u017f #5")
	equal(t, runState("\u017fuccess", nil), proto.RunStateInProgress)
}

// Each value is what Rust's to_lowercase gives.
func TestNamesAreLowercasedAsRustDoes(t *testing.T) {
	for name, want := range map[string]string{
		"README.md":           "readme.md",
		"\u0130.png":          "i\u0307.png",
		"\u03a3":              "\u03c3",
		"\u0391\u03a3":        "\u03b1\u03c2",
		"\u0391\u03a3.\u0391": "\u03b1\u03c3.\u03b1",
		"\u0391\u03a3'":       "\u03b1\u03c2'",
		"\u0391.\u03a3 b":     "\u03b1.\u03c2 b",
		"1\u03a3":             "1\u03c3",
		"\u212a\u1e9e":        "k\u00df",
	} {
		equal(t, lowercase(name), want, name)
	}
}
