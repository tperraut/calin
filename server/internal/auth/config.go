package auth

import (
	"errors"
	"net/url"
	"os"
	"strings"
	"unicode"

	whatwg "github.com/nationallibraryofnorway/whatwg-url/url"

	"calin/internal/outbound"
	"calin/internal/secret"
)

const (
	EnvPublicURL    = "CALIN_PUBLIC_URL"
	EnvIssuer       = "CALIN_OIDC_ISSUER"
	EnvClientID     = "CALIN_OIDC_CLIENT_ID"
	EnvClientSecret = "CALIN_OIDC_CLIENT_SECRET"
	EnvAllowedUsers = "CALIN_ALLOWED_USERS"
	EnvPrivateURLs  = "CALIN_PRIVATE_URLS"
	CallbackPath    = "/auth/callback"
)

type Mode struct {
	Public  *PublicConfig
	Private *PrivateConfig
}

type PublicConfig struct {
	Origin, Authority, Issuer, ClientID string
	clientSecret                        secret.Secret
	AllowList                           AllowList
	LoopbackHTTP                        bool
}

func (p PublicConfig) RedirectURI() string   { return p.Origin + CallbackPath }
func (p PublicConfig) HasClientSecret() bool { return p.clientSecret.Reveal() != "" }

type ConfigError struct{ Problems []string }

func (e *ConfigError) Error() string {
	return "sign-in is not configured correctly: " + strings.Join(e.Problems, "; ")
}

func FromEnvironment(dev bool) (Mode, error) { return FromLookup(os.LookupEnv, dev) }

func FromLookup(lookup func(string) (string, bool), dev bool) (Mode, error) {
	var present []string
	value := func(k string) string {
		s, _ := lookup(k)
		if strings.TrimSpace(s) == "" {
			return ""
		}
		present = append(present, k)
		return s
	}
	issuer := strings.TrimSpace(value(EnvIssuer))
	id := strings.TrimSpace(value(EnvClientID))
	password := value(EnvClientSecret)
	users := value(EnvAllowedUsers)
	private, hasPrivate := lookup(EnvPrivateURLs)
	public, ok := lookup(EnvPublicURL)
	if !ok {
		if len(present) > 0 {
			verb := "are"
			if len(present) == 1 {
				verb = "is"
			}
			msg := EnvPublicURL + " is not set although " + strings.Join(present, ", ") + " " + verb +
				" set; refusing to run without the sign-in that was configured"
			return Mode{}, &ConfigError{[]string{msg}}
		}
		if hasPrivate {
			p, err := ParsePrivate(private)
			return Mode{Private: p}, err
		}
		return Mode{}, nil
	}
	return publicMode(strings.TrimSpace(public), issuer, id, password, users, dev, hasPrivate)
}

func publicMode(public, issuer, id, password, users string, dev, hasPrivate bool) (Mode, error) {
	var problems []string
	if hasPrivate {
		problems = append(problems, "CALIN_PUBLIC_URL and CALIN_PRIVATE_URLS are both set; set one of them")
	}
	u, err := publicURL(public, dev)
	if err != nil {
		problems = append(problems, EnvPublicURL+" "+err.Error())
	}
	if issuer == "" {
		problems = append(problems, EnvIssuer+" is not set")
	} else if err := checkIssuer(issuer, dev); err != nil {
		problems = append(problems, EnvIssuer+" "+err.Error())
	}
	if reason := invalidClientID(id); reason != "" {
		problems = append(problems, EnvClientID+" "+reason)
	}
	if invalidClientSecret(password) {
		problems = append(problems, EnvClientSecret+" has surrounding whitespace or a control character")
	}
	list, bad := ParseAllowList(users)
	for _, msg := range bad {
		problems = append(problems, EnvAllowedUsers+": "+msg)
	}
	if len(problems) > 0 {
		return Mode{}, &ConfigError{problems}
	}
	return Mode{Public: &PublicConfig{
		Origin: u.Scheme + "://" + u.Host, Authority: u.Host, Issuer: issuer, ClientID: id,
		clientSecret: secret.New(password), AllowList: list, LoopbackHTTP: dev,
	}}, nil
}

func invalidClientSecret(password string) bool {
	return strings.TrimSpace(password) != password || strings.ContainsFunc(password, unicode.IsControl)
}

func invalidClientID(id string) string {
	switch {
	case id == "":
		return "is not set"
	case len(id) > 512:
		return "is too long"
	case strings.ContainsFunc(id, unicode.IsControl):
		return "contains a control character"
	}
	return ""
}

func webScheme(s string) bool {
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

func repaired(r rune) bool { return r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) }

func strictURL(s string) (*url.URL, error) {
	switch {
	case len(s) > 2048:
		return nil, errors.New("is too long")
	case strings.ContainsFunc(s, repaired):
		return nil, errors.New("contains whitespace, a control character or a backslash")
	case !webScheme(s):
		return nil, errors.New("must be an https URL")
	}
	parsed, err := whatwg.Parse(s)
	if err != nil {
		return nil, errors.New("is not a valid URL")
	}
	if parsed.Username() != "" || parsed.Password() != "" {
		return nil, errors.New("must not contain credentials")
	}
	u, err := url.Parse(parsed.String())
	if err != nil {
		return nil, errors.New("is not a valid URL")
	}
	return u, nil
}

func checkOrigin(s string) error {
	_, host, _ := strings.Cut(s, "://")
	if i := strings.IndexAny(host, "/?#"); i >= 0 && host[i:] != "/" {
		return errors.New("must be an origin only, with no path, query or fragment")
	}
	return nil
}

func publicURL(s string, dev bool) (*url.URL, error) {
	if s == "" {
		return nil, errors.New("is empty")
	}
	u, err := strictURL(s)
	if err != nil {
		return nil, err
	}
	if err = outbound.CheckScheme(u, dev); err != nil {
		return nil, err
	}
	return u, checkOrigin(s)
}

func checkIssuer(s string, dev bool) error {
	u, err := strictURL(s)
	if err != nil {
		return err
	}
	if err = outbound.CheckScheme(u, dev); err != nil {
		return err
	}
	if strings.ContainsAny(s, "?#") {
		return errors.New("must not have a query or a fragment")
	}
	return nil
}
