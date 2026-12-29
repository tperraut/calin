package install

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"calin/internal/secret"
)

const (
	DefaultUser            = "calin"
	DefaultDataDir         = "/var/lib/calin"
	DefaultBinary          = "/usr/local/bin/calin"
	DefaultPort     uint16 = 4680
	DefaultExtraDir        = "/srv/calin"
)

type Field string

const (
	Domain       Field = "domain"
	Issuer       Field = "issuer"
	ClientID     Field = "client id"
	ClientSecret Field = "client secret"
	AllowedUsers Field = "allowed users"
	User         Field = "service user"
	HomeDir      Field = "home directory"
	DataDir      Field = "data directory"
	Binary       Field = "binary"
	Port         Field = "port"
	ExtraDirs    Field = "extra directories"
)

type FieldError struct {
	Field   Field
	Message string
}
type InputErrors []FieldError

func (e InputErrors) Error() string {
	lines := make([]string, len(e))
	for n, p := range e {
		lines[n] = string(p.Field) + ": " + p.Message
	}
	return strings.Join(lines, "\n")
}

func (e InputErrors) Has(field Field) bool {
	return slices.ContainsFunc(e, func(v FieldError) bool { return v.Field == field })
}

func (e *InputErrors) add(field Field, message string) {
	if message != "" {
		*e = append(*e, FieldError{field, message})
	}
}

type Builder struct {
	Domain, Issuer, ClientID       string
	ClientSecret                   *secret.Secret
	AllowedUsers                   []string
	User, HomeDir, DataDir, Binary *string
	Port                           *uint16
	ExtraDirs                      []string
}

type ServiceLayout struct {
	User, HomeDir, DataDir, Binary string
	Port                           uint16
	ExtraDirs                      []string
}

func (l ServiceLayout) Bind() string { return fmt.Sprintf("127.0.0.1:%d", l.Port) }

type CheckTarget struct {
	domain, issuer string
	layout         ServiceLayout
}

func (t CheckTarget) Domain() string    { return t.domain }
func (t CheckTarget) Issuer() string    { return t.issuer }
func (t CheckTarget) PublicURL() string { return "https://" + t.domain }
func (t CheckTarget) Layout() ServiceLayout {
	l := t.layout
	l.ExtraDirs = slices.Clone(l.ExtraDirs)
	return l
}

type Input struct {
	CheckTarget
	id      string
	secret  *secret.Secret
	allowed []string
}

func (i Input) ClientID() string { return i.id }
func (i Input) ClientSecret() *secret.Secret {
	if i.secret == nil {
		return nil
	}
	return new(*i.secret)
}
func (i Input) AllowedUsers() []string { return slices.Clone(i.allowed) }

func (b Builder) Build() (Input, error) {
	target, err := b.build(true)
	if err != nil {
		return Input{}, err
	}
	i := Input{CheckTarget: target, id: b.ClientID, allowed: slices.Clone(b.AllowedUsers)}
	if b.ClientSecret != nil {
		i.secret = new(*b.ClientSecret)
	}
	return i, nil
}
func (b Builder) BuildCheckTarget() (CheckTarget, error) { return b.build(false) }

func (b Builder) build(credentials bool) (CheckTarget, error) {
	var problems InputErrors
	problems.add(Domain, validateDomain(b.Domain))
	problems.add(Issuer, validateIssuer(b.Issuer))
	if credentials {
		b.credentials(&problems)
		b.checkUsers(&problems)
	}
	l := b.serviceLayout()
	problems.add(User, validateUser(l.User))
	problems.add(HomeDir, validateStateDir(l.HomeDir))
	problems.add(DataDir, validateStateDir(l.DataDir))
	problems.add(Binary, validatePath(l.Binary))
	if l.Port < 1024 {
		problems.add(Port, fmt.Sprintf("%d is not allowed: use 1024 to 65535, which an unprivileged service may bind", l.Port))
	}
	l.checkExtraDirs(&problems)
	if len(problems) > 0 {
		return CheckTarget{}, problems
	}
	return CheckTarget{b.Domain, b.Issuer, l}, nil
}

func (b Builder) credentials(e *InputErrors) {
	switch {
	case b.ClientID == "":
		e.add(ClientID, "is required")
	case strings.IndexFunc(b.ClientID, unicode.IsControl) >= 0:
		e.add(ClientID, noControl)
	case strings.TrimSpace(b.ClientID) != b.ClientID:
		e.add(ClientID, "must not start or end with spaces")
	}
	if b.ClientSecret != nil {
		v := b.ClientSecret.Reveal()
		if v == "" {
			e.add(ClientSecret, "is empty; leave it out for a public client")
		} else if strings.IndexFunc(v, unicode.IsControl) >= 0 {
			e.add(ClientSecret, noControl)
		}
	}
}

func (b Builder) checkUsers(e *InputErrors) {
	if len(b.AllowedUsers) == 0 {
		e.add(AllowedUsers, "needs at least one entry (an email address or sub:<subject>)")
	}
	seen := map[string]bool{}
	for _, entry := range b.AllowedUsers {
		if problem := validateAllowedUser(entry); problem != "" {
			e.add(AllowedUsers, problem)
			continue
		}
		key := entry
		if !strings.HasPrefix(entry, "sub:") {
			key = strings.ToLower(entry)
		}
		if seen[key] {
			e.add(AllowedUsers, "`"+entry+"` is listed twice")
		}
		seen[key] = true
	}
}

func value[T any](p *T, fallback T) T {
	if p == nil {
		return fallback
	}
	return *p
}

func (b Builder) serviceLayout() ServiceLayout {
	user := value(b.User, DefaultUser)
	extra := slices.Clone(b.ExtraDirs)
	if extra == nil {
		extra = []string{DefaultExtraDir}
	}
	return ServiceLayout{
		User: user, HomeDir: value(b.HomeDir, "/home/"+user), DataDir: value(b.DataDir, DefaultDataDir),
		Binary: value(b.Binary, DefaultBinary), Port: value(b.Port, DefaultPort), ExtraDirs: extra,
	}
}

func (l ServiceLayout) checkExtraDirs(e *InputErrors) {
	seen := map[string]bool{}
	for _, dir := range l.ExtraDirs {
		switch problem := validateStateDir(dir); {
		case problem != "":
			e.add(ExtraDirs, problem)
		case dir == l.DataDir || dir == l.HomeDir:
			e.add(ExtraDirs, dir+" is already the data or home directory")
		case seen[dir]:
			e.add(ExtraDirs, dir+" is listed twice")
		default:
			seen[dir] = true
		}
	}
}
