package auth

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestIdentities(t *testing.T) {
	longest := strings.Repeat("a", 64) + "@" + strings.Repeat("b", 185) + ".com"
	for _, s := range []string{"Alice.O'Neil+calin@Mail.Example.co.uk", "a@b.c", "a_b@sub-domain.example", "josé@examplé.fr", longest} {
		_, e := Email(s)
		noErr(t, e)
	}
	for _, s := range []string{
		"",
		"a",
		"@a.b",
		"a@",
		"a@localhost",
		"a@@b.c",
		"a@.b.c",
		"a@b..c",
		"a@b.c.",
		"a@-b.c",
		"a@b-.c",
		"a@b_.c",
		"a b@b.c",
		"a@b.c\n",
		"a@b.c\x00",
		"A <a@b.c>",
		"\"a\"@b.c",
		"a@[127.0.0.1]",
		"sub:a@b.c",
		"a@b.c;b@c.d",
		"a@b.c/x",
		"a\\@b.c",
		"*@b.c", longest + "m", strings.Repeat("a", 65) + "@b.c",
	} {
		_, e := Email(s)
		equal(t, fmt.Sprint(e), "not a plausible email address")
	}
	for _, s := range []string{"auth0|5", "a b", "a@b.c", "x:y", strings.Repeat("s", 255)} {
		id, e := Subject(s)
		noErr(t, e)
		equal(t, id.String(), "sub:"+s)
	}
	for _, s := range []string{"", " a", "a ", "a\nb", "a\x00b", strings.Repeat("x", 256)} {
		_, e := Subject(s)
		equal(t, fmt.Sprint(e), "not a usable subject")
	}
	a, _ := Email("Alice@Example.COM")
	equal(t, a.String(), "alice@example.com")
	b, _ := Subject("aéb")
	equal(t, fmt.Sprintf("%#v", b), "Identity(sub:a?b)")
	for _, id := range []Identity{a, b} {
		data, e := json.Marshal(id)
		noErr(t, e)
		var got Identity
		noErr(t, json.Unmarshal(data, &got))
		equal(t, got, id)
	}
	data, _ := json.Marshal(b)
	equal(t, string(data), `{"kind":"sub","value":"aéb"}`)
	check(t, json.Unmarshal([]byte(`{"kind":"email","value":"bad"}`), &a) != nil)
}

func TestAllowList(t *testing.T) {
	l, errs := ParseAllowList(
		" Alice@Example.com,sub:auth0|42,sub:bob@example.com,,alice@example.com,sub:auth0|42,Kate@a.b,JOSÉ@example.com, ",
	)
	equal(t, len(errs), 0)
	equal(t, len(l.Identities()), 5)
	for s, want := range map[string]bool{
		"ALICE@EXAMPLE.COM":      true,
		"alice@example.org":      false,
		"alice@example.com.evil": false,
		"sub:auth0|42":           true,
		"sub:AUTH0|42":           false,
		"sub:auth0|4":            false,
		"sub:auth0|421":          false,
		"sub:alice@example.com":  false,
		"sub:bob@example.com":    true,
		"bob@example.com":        false,
		"kate@a.b":               false,
		"josé@example.com":       false,
	} {
		id, e := parseIdentity(s)
		noErr(t, e)
		equal(t, l.Allows(id), want)
	}
	for _, s := range []string{"", " ", ",", " , ,"} {
		_, errs = ParseAllowList(s)
		equal(t, strings.Join(errs, ";"), "the allow-list is empty")
	}
	_, errs = ParseAllowList("bob,sub:,sub: x,SUB:x")
	equal(t, len(errs), 4)
	equal(t, errs[1], `allow-list entry "sub:" is not a usable subject`)
	var names []string
	for i := range 1000 {
		names = append(names, fmt.Sprintf("u%d@a.b", i))
	}
	s := strings.Join(names, ",")
	_, errs = ParseAllowList(s + ",U0@a.b")
	equal(t, len(errs), 0)
	_, errs = ParseAllowList(s + ",a@b.c,bad")
	equal(t, len(errs), 2)
	equal(t, errs[1], "the allow-list has more than 1000 entries")
}

type env map[string]string

func (v env) read(dev bool) (Mode, error) {
	return FromLookup(func(k string) (string, bool) { s, ok := v[k]; return s, ok }, dev)
}

func goodEnv() env {
	return env{
		EnvPublicURL:    "https://Calin.Example.com:443/",
		EnvIssuer:       "https://idp.example/realm/",
		EnvClientID:     "app",
		EnvClientSecret: "private-value",
		EnvAllowedUsers: "A@b.c",
	}
}

func TestConfig(t *testing.T) {
	for k, v := range goodEnv() {
		t.Setenv(k, v)
	}
	t.Setenv(EnvPrivateURLs, "")
	_, environmentErr := FromEnvironment(false)
	check(t, strings.Contains(fmt.Sprint(environmentErr), "both set"))
	equal(t, alice.Email(), "alice@example.com")
	equal(t, alice.Subject(), "")
	equal(t, bob.Email(), "")
	equal(t, bob.Subject(), "robot-1")
	m, e := env{}.read(false)
	noErr(t, e)
	check(t, m.Public == nil && m.Private == nil)
	v := goodEnv()
	m, e = v.read(false)
	noErr(t, e)
	equal(t, m.Public.Origin, "https://calin.example.com")
	equal(t, m.Public.Authority, "calin.example.com")
	equal(t, m.Public.RedirectURI(), "https://calin.example.com/auth/callback")
	equal(t, m.Public.Issuer, "https://idp.example/realm/")
	check(t, m.Public.HasClientSecret())
	safe(t, m, v[EnvClientSecret])
	safe(t, *m.Public, v[EnvClientSecret])
	for _, k := range []string{EnvPublicURL, EnvIssuer, EnvClientID, EnvAllowedUsers} {
		v[k] = " " + v[k] + " "
	}
	for _, s := range []string{"", "  "} {
		v[EnvClientSecret] = s
		m, e = v.read(false)
		noErr(t, e)
		check(t, !m.Public.HasClientSecret())
		equal(t, m.Public.ClientID, "app")
	}
	for _, s := range []string{" secret", "secret ", "a\x07b"} {
		v[EnvClientSecret] = s
		_, e = v.read(false)
		check(t, strings.Contains(fmt.Sprint(e), "has surrounding whitespace or a control character"))
	}
	for _, k := range []string{EnvIssuer, EnvClientID, EnvAllowedUsers, EnvClientSecret} {
		_, e = env{k: "a"}.read(false)
		equal(
			t,
			fmt.Sprint(e),
			"sign-in is not configured correctly: CALIN_PUBLIC_URL is not set although "+k+" is set; refusing to run without the sign-in that was configured",
		)
	}
	_, e = env{EnvPublicURL: "https://a"}.read(false)
	equal(
		t,
		fmt.Sprint(e),
		"sign-in is not configured correctly: CALIN_OIDC_ISSUER is not set; CALIN_OIDC_CLIENT_ID is not set; CALIN_ALLOWED_USERS: the allow-list is empty",
	)
	_, e = env{
		EnvPublicURL:    "http://a/app",
		EnvIssuer:       "idp",
		EnvClientSecret: " secret ",
		EnvAllowedUsers: "bob, a@b.c, sub:",
	}.read(
		false,
	)
	equal(
		t,
		fmt.Sprint(e),
		`sign-in is not configured correctly: CALIN_PUBLIC_URL must be an https URL; CALIN_OIDC_ISSUER must be an https URL; CALIN_OIDC_CLIENT_ID is not set; CALIN_OIDC_CLIENT_SECRET has surrounding whitespace or a control character; CALIN_ALLOWED_USERS: allow-list entry "bob" is not a plausible email address; CALIN_ALLOWED_USERS: allow-list entry "sub:" is not a usable subject`,
	)
	v = goodEnv()
	v[EnvPrivateURLs] = ""
	_, e = v.read(false)
	check(t, strings.Contains(fmt.Sprint(e), "both set"))
	delete(v, EnvPublicURL)
	_, e = v.read(false)
	check(t, strings.Contains(fmt.Sprint(e), "are set; refusing"))
}

func TestConfigURLs(t *testing.T) {
	for _, s := range []string{"https://localhost", "https://192.0.2.7", "https://calin.example:8443", "http://localhost:4680", "http://127.0.0.1:4680"} {
		v := goodEnv()
		v[EnvPublicURL] = s + "/"
		m, e := v.read(true)
		noErr(t, e)
		equal(t, m.Public.Origin, s)
	}
	for _, s := range []string{
		"",
		"   ",
		"app",
		"http://app",
		"https:///",
		"https://",
		"HTTPS://app",
		"https:app",
		"https://app:99999",
		"https://app\\evil",
		"https://a b",
		"https://app//",
		"https://app/.",
		"https://app/a/..",
		"https://app?x",
		"https://app/?",
		"https://app/#",
		"http://localhost:4680",
		"https://me:private-value@app",
	} {
		v := goodEnv()
		v[EnvPublicURL] = s
		_, e := v.read(false)
		check(t, e != nil, s)
		safe(t, e, "private-value")
	}
	for _, s := range []string{"http://localhost", "http://127.0.0.1", "http://localhost:80", "http://app:1", "http://127.0.0.2:1", "http://[::1]:1", "http://localhost.evil:1", "http://0.0.0.0:1"} {
		v := goodEnv()
		v[EnvPublicURL] = s
		_, e := v.read(true)
		check(t, e != nil, s)
	}
	for s, w := range map[string]string{
		"ftp://a b/" + strings.Repeat("a", 2100): "is too long",
		"ftp://a b":                              "contains whitespace, a control character or a backslash",
		"ftp://u:p@a":                            "must be an https URL",
		"https://user@":                          "is not a valid URL",
		"https://:pw@a":                          "must not contain credentials",
		"https://u@a":                            "must not contain credentials",
	} {
		_, e := strictURL(s)
		equal(t, fmt.Sprint(e), w)
	}
	v := goodEnv()
	v[EnvIssuer] = "https://idp/" + strings.Repeat("x", 2036)
	v[EnvClientID] = strings.Repeat("a", 512)
	_, e := v.read(false)
	noErr(t, e)
	v[EnvIssuer] += "x"
	v[EnvClientID] += "\a"
	_, e = v.read(false)
	equal(t, strings.Count(fmt.Sprint(e), "is too long"), 2)
	for _, s := range []string{"http://localhost:9000", "https://idp?a", "https://idp/#", "https://a b", "https://", "https://me:pw@a"} {
		v := goodEnv()
		v[EnvIssuer] = s
		_, e = v.read(false)
		check(t, e != nil, s)
	}
	v = goodEnv()
	v[EnvClientID] = "a\ab"
	_, e = v.read(false)
	check(t, strings.Contains(fmt.Sprint(e), "contains a control character"))
}

func TestPrivate(t *testing.T) {
	m, e := env{
		EnvPrivateURLs: " http://Calin.Tail:4680, http://100.64.5:4680,http://[fd7a:115c:a1e0::5]:4680,https://calin.tail ",
	}.read(
		false,
	)
	noErr(t, e)
	equal(t, m.Private.Origins[0].Authority, "calin.tail:4680")
	equal(t, fmt.Sprint(m.Private.ListenAddrs()), "[100.64.0.5:4680 [fd7a:115c:a1e0::5]:4680]")
	check(t, m.Private.Origins[3].IsHTTPS())
	for _, s := range []string{"http://127.0.0.2:80", "http://[::1]", "http://100.127.255.255", "https://100.64.0.5:8443", "https://calin.tail"} {
		_, e := ParsePrivate(s)
		noErr(t, e)
	}
	for reason, values := range map[string][]string{
		"is empty":                     {"", " , ,"},
		"must be an http or https URL": {"a", "ftp://a", "ws://a"},
		"must be an origin only":       {"http://a/app", "http://a?x"},
		"credentials":                  {"http://u:hunter2@a"},
		"whitespace":                   {"http://a :1"},
		"this computer":                {"http://localhost", "https://a.localhost"},
		"same host":                    {"http://100.64.0.1,http://100.64.0.1/"},
		"no http entry":                {"http://calin.tail", "http://a:1,http://100.64.0.1:2"},
		"unspecified":                  {"http://0.0.0.0", "http://[::]"},
		"LAN address":                  {"http://192.168.1.1", "http://10.0.0.1", "http://172.16.0.1", "https://192.168.1"},
		"not in a Tailscale range": {"http://203.0.113.7",
			"http://8.8.8.8",
			"http://100.63.255.255",
			"http://100.128.0.1",
			"http://169.254.1.1",
			"http://224.0.0.1",
			"http://255.255.255.255",
			"http://[fd7a:115c:a1e1::1]",
			"http://[fd00::1]",
			"http://[fe80::1]",
			"http://[2001:db8::1]",
			"http://[::ffff:100.64.0.5]",
			"https://203.0.113.7"},
	} {
		for _, v := range values {
			_, e := ParsePrivate(v)
			check(t, strings.Contains(fmt.Sprint(e), reason), v, e)
			safe(t, e, "hunter2")
		}
	}
	peers := []string{
		"100.64.0.9",
		"100.127.255.255",
		"fd7a:115c:a1e0::9",
		"127.0.0.1",
		"::1",
		"::ffff:100.64.0.9",
		"::ffff:127.0.0.1",
	}
	for _, v := range append(peers, "192.168.50.2", "10.0.0.1", "100.128.0.1", "8.8.8.8", "fe80::1", "fd00::1") {
		equal(t, IsPrivatePeer(ip(v)), slices.Contains(peers, v))
	}
}
