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
	for _, pair := range [][2]string{{"Kate@example.com", "kate@example.com"}, {"JOSÉ@example.com", "josé@example.com"}} {
		left, err := Email(pair[0])
		noErr(t, err)
		right, err := Email(pair[1])
		noErr(t, err)
		check(t, left != right)
	}
	upper, _ := Subject("Abc")
	lower, _ := Subject("abc")
	check(t, upper != lower)
	equal(t, lower.Subject(), "abc")
	equal(t, lower.Email(), "")
	equal(t, a.Email(), "alice@example.com")
	equal(t, a.Subject(), "")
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
	equal(t, errs[0], `allow-list entry "bob" is not a plausible email address`)
	equal(t, errs[2], `allow-list entry "sub: x" is not a usable subject`)
	equal(t, errs[3], `allow-list entry "SUB:x" is not a plausible email address`)
	var names []string
	for i := range 1000 {
		names = append(names, fmt.Sprintf("u%d@a.b", i))
	}
	s := strings.Join(names, ",")
	_, errs = ParseAllowList(s + ",U0@a.b")
	equal(t, len(errs), 0)
	_, errs = ParseAllowList(s + ",a@b.c,bad")
	equal(t, len(errs), 2)
	equal(t, errs[0], `allow-list entry "bad" is not a plausible email address`)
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
	equal(t, m.Public.ClientID, "app")
	identity, err := Email("A@b.c")
	noErr(t, err)
	check(t, m.Public.AllowList.Allows(identity))
	check(t, !m.Public.LoopbackHTTP)
	safe(t, m, v[EnvClientSecret])
	safe(t, *m.Public, v[EnvClientSecret])
	for _, k := range []string{EnvPublicURL, EnvIssuer, EnvClientID, EnvAllowedUsers} {
		v[k] = " " + v[k] + " "
	}
	delete(v, EnvClientSecret)
	m, e = v.read(false)
	noErr(t, e)
	check(t, !m.Public.HasClientSecret())
	equal(t, m.Public.Issuer, "https://idp.example/realm/")
	equal(t, m.Public.Origin, "https://calin.example.com")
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
	equal(t, fmt.Sprint(e), "sign-in is not configured correctly: CALIN_PUBLIC_URL is not set although CALIN_OIDC_ISSUER, CALIN_OIDC_CLIENT_ID, CALIN_OIDC_CLIENT_SECRET, CALIN_ALLOWED_USERS are set; refusing to run without the sign-in that was configured")
}

func TestMissingConfiguration(t *testing.T) {
	for _, tc := range []struct{ name, value, want string }{
		{EnvIssuer, "", " is not set"}, {EnvClientID, "", " is not set"}, {EnvClientID, "  ", " is not set"},
		{EnvAllowedUsers, "", ": the allow-list is empty"}, {EnvAllowedUsers, " , ", ": the allow-list is empty"},
	} {
		v := goodEnv()
		if tc.value == "" {
			delete(v, tc.name)
		} else {
			v[tc.name] = tc.value
		}
		_, err := v.read(false)
		equal(t, fmt.Sprint(err), "sign-in is not configured correctly: "+tc.name+tc.want)
	}
}

func TestConfigURLs(t *testing.T) {
	for input, want := range map[string]string{
		"https://localhost/": "https://localhost", "https://192.0.2.7": "https://192.0.2.7",
		"https://Calin.Example.COM": "https://calin.example.com", "https://calin.example:443/": "https://calin.example",
		"https://calin.example:8443": "https://calin.example:8443",
		"http://localhost:4680":      "http://localhost:4680", "http://localhost:4680/": "http://localhost:4680", "http://127.0.0.1:4680": "http://127.0.0.1:4680",
	} {
		v := goodEnv()
		v[EnvPublicURL] = input
		dev := strings.HasPrefix(input, "http:")
		m, e := v.read(dev)
		noErr(t, e)
		equal(t, m.Public.Origin, want)
		equal(t, m.Public.Authority, strings.Split(want, "://")[1])
		equal(t, m.Public.LoopbackHTTP, dev)
	}
	const https = "must be an https URL"
	const repaired = "contains whitespace, a control character or a backslash"
	const invalid = "is not a valid URL"
	const creds = "must not contain credentials"
	const origin = "must be an origin only, with no path, query or fragment"
	refuse := func(name, input, reason string, dev bool) {
		t.Helper()
		v := goodEnv()
		v[name] = input
		_, err := v.read(dev)
		equal(t, fmt.Sprint(err), "sign-in is not configured correctly: "+name+" "+reason)
	}
	for reason, inputs := range map[string][]string{
		"is empty": {"", "   "}, https: {"app", "http://app", "http://localhost:4680", "http://127.0.0.1:4680", "ftp://app", "HTTPS://app", "https:app"},
		invalid:       {"https:///", "https://", "https://app:99999", "https://192.168.1", "https://Bücher.example", "https://[::ffff:100.64.0.5]"},
		repaired:      {"https://app\\evil", "https://a\tb", "https://a b"},
		origin:        {"https://app/app", "https://app//", "https://app/.", "https://app/a/..", "https://app?x", "https://app/?", "https://app#top", "https://app/#"},
		creds:         {"https://me:private-value@app", "https://me@app"},
		"is too long": {"https://" + strings.Repeat("x", 2100)},
	} {
		for _, s := range inputs {
			refuse(EnvPublicURL, s, reason, false)
		}
	}
	for _, s := range []string{"http://localhost", "http://127.0.0.1", "http://localhost:80", "http://app:1", "http://127.0.0.2:1", "http://[::1]:1", "http://localhost.evil:1", "http://0.0.0.0:1"} {
		refuse(EnvPublicURL, s, https, true)
	}
	for s, w := range map[string]string{"ftp://a b/" + strings.Repeat("a", 2100): "is too long", "ftp://a b": repaired, "ftp://u:p@a": https, "https://user@": invalid, "https://:pw@a": creds, "https://u@a": creds} {
		_, e := strictURL(s)
		equal(t, fmt.Sprint(e), w)
	}
	_, err := strictURL("https://idp/a?b#c")
	noErr(t, err)
	for _, s := range []string{"https://accounts.google.com", "https://tenant.eu.auth0.com/", "https://login.microsoftonline.com/tenant-id/v2.0", "https://idp.example.com:8443/realms/calin", "http://127.0.0.1:9000", "https://idp/" + strings.Repeat("x", 2036)} {
		v := goodEnv()
		v[EnvIssuer] = s
		m, e := v.read(strings.HasPrefix(s, "http:"))
		noErr(t, e)
		equal(t, m.Public.Issuer, s)
	}
	for reason, inputs := range map[string][]string{
		https: {"idp", "http://idp", "http://127.0.0.1:9000"}, invalid: {"https://"}, repaired: {"https://a b"}, creds: {"https://me:pw@a"},
		"must not have a query or a fragment": {"https://idp?a", "https://idp/#"},
		"is too long":                         {"https://idp/" + strings.Repeat("x", 2037)},
	} {
		for _, s := range inputs {
			refuse(EnvIssuer, s, reason, false)
		}
	}
	v := goodEnv()
	v[EnvClientID] = strings.Repeat("a", 512)
	m, err := v.read(false)
	noErr(t, err)
	equal(t, m.Public.ClientID, v[EnvClientID])
	refuse(EnvClientID, v[EnvClientID]+"x", "is too long", false)
	refuse(EnvClientID, v[EnvClientID]+"\a", "is too long", false)
	refuse(EnvClientID, "a\ab", "contains a control character", false)
}

func TestPrivate(t *testing.T) {
	_, err := ParsePrivate("http://100.64.5:4680")
	equal(t, fmt.Sprint(err), "sign-in is not configured correctly: CALIN_PRIVATE_URLS entry 1 is not a valid URL")
	_, err = env{EnvPrivateURLs: "http://admin:hunter2@100.64.0.5:4680"}.read(false)
	check(t, err != nil)
	safe(t, err, "hunter2")
	_, err = ParsePrivate("https://a.localhost")
	check(t, strings.Contains(fmt.Sprint(err), "names this computer only"))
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

func TestPrivateOrigins(t *testing.T) {
	m, err := env{EnvPrivateURLs: " http://Calin-Perso.Tail.Example:4680 , http://100.64.0.5:4680,http://[fd7a:115c:a1e0::5]:4680,https://calin-perso.tail.example "}.read(false)
	noErr(t, err)
	equal(t, len(m.Private.Origins), 4)
	for i, tc := range []struct {
		scheme, authority string
		listen            bool
	}{
		{"http", "calin-perso.tail.example:4680", false}, {"http", "100.64.0.5:4680", true},
		{"http", "[fd7a:115c:a1e0::5]:4680", true}, {"https", "calin-perso.tail.example", false},
	} {
		o := m.Private.Origins[i]
		equal(t, o.Origin, tc.scheme+"://"+tc.authority)
		equal(t, o.Authority, tc.authority)
		equal(t, o.IsHTTPS(), tc.scheme == "https")
		equal(t, o.Listen.IsValid(), tc.listen)
		if tc.listen {
			equal(t, o.Listen.String(), tc.authority)
		}
	}
	equal(t, fmt.Sprint(m.Private.ListenAddrs()), "[100.64.0.5:4680 [fd7a:115c:a1e0::5]:4680]")
	c, err := ParsePrivate("http://127.0.0.2:80")
	noErr(t, err)
	equal(t, c.Origins[0].Origin, "http://127.0.0.2")
	equal(t, c.Origins[0].Authority, "127.0.0.2")
	equal(t, fmt.Sprint(c.ListenAddrs()), "[127.0.0.2:80]")
	c, err = ParsePrivate("https://100.64.0.5:8443")
	noErr(t, err)
	equal(t, len(c.ListenAddrs()), 0)
	const origin = "http://100.64.0.9:1"
	c, err = ParsePrivate(origin)
	noErr(t, err)
	m, err = env{EnvPrivateURLs: origin}.read(false)
	noErr(t, err)
	check(t, slices.Equal(c.Origins, m.Private.Origins))
}

func TestPrivateURLRefusals(t *testing.T) {
	const scheme = "entry 1 must be an http or https URL"
	const only = "entry 1 must be an origin only, with no path, query or fragment"
	const listener = "entry 1 is a name with no http entry of an IP address on its port: add one, it is the address Calin listens on"
	for input, want := range map[string]string{
		"": "is empty", " , ,": "is empty", "100.64.0.5:4680": scheme, "ftp://100.64.0.5": scheme, "ws://100.64.0.5:4680": scheme,
		"http://100.64.0.5:4680/app": only, "http://100.64.0.5:4680?x": only,
		"http://u:p@100.64.0.5:4680":                     "entry 1 must not contain credentials",
		"http://100.64.0.5 :4680":                        "entry 1 contains whitespace, a control character or a backslash",
		"http://localhost:4681":                          "entry 1 names this computer only: use local mode's address for that",
		"http://100.64.0.5:4680,http://100.64.0.5:4680/": "entry 2 names the same host and port as an earlier entry",
		"http://calin.tail.example:4680":                 listener, "http://calin.tail.example:4681,http://100.64.0.5:4680": listener,
		"http://10.1.1.1:1,http://100.64.0.5:4680,ftp://x": "entry 1 is a LAN address (RFC 1918): anyone on that network could reach it; CALIN_PRIVATE_URLS entry 3 must be an http or https URL",
	} {
		_, err := ParsePrivate(input)
		equal(t, fmt.Sprint(err), "sign-in is not configured correctly: CALIN_PRIVATE_URLS "+want)
	}
	c, err := ParsePrivate("https://calin.tail.example")
	noErr(t, err)
	equal(t, len(c.ListenAddrs()), 0)
}

func TestConfigurationSecrets(t *testing.T) {
	v := goodEnv()
	m, err := v.read(false)
	noErr(t, err)
	safe(t, m, v[EnvClientSecret])
	safe(t, *m.Public, v[EnvClientSecret])
	v[EnvPublicURL] = "https://admin:hunter2@calin.example.com"
	v[EnvIssuer] = "https://admin:hunter2@idp.example.com"
	_, err = v.read(false)
	equal(t, fmt.Sprint(err), "sign-in is not configured correctly: CALIN_PUBLIC_URL must not contain credentials; CALIN_OIDC_ISSUER must not contain credentials")
	safe(t, err, "hunter2", v[EnvClientSecret])
}

func TestPrivateAddresses(t *testing.T) {
	for reason, hosts := range map[string][]string{
		"is the unspecified address: Calin never listens on every interface": {"0.0.0.0", "[::]"},
		"is a LAN address (RFC 1918): anyone on that network could reach it": {"192.168.1.10", "10.0.0.2", "172.16.0.1"},
		"is not in a Tailscale range (100.64.0.0/10 or fd7a:115c:a1e0::/48)": {"203.0.113.7", "8.8.8.8", "100.63.255.255", "100.128.0.1", "169.254.1.1", "224.0.0.1", "255.255.255.255", "[fd7a:115c:a1e1::1]", "[fd00::1]", "[fe80::1]", "[2001:db8::1]"},
	} {
		for _, host := range hosts {
			for _, scheme := range []string{"http", "https"} {
				_, err := ParsePrivate(scheme + "://" + host + ":4680")
				equal(t, fmt.Sprint(err), "sign-in is not configured correctly: CALIN_PRIVATE_URLS entry 1 "+reason)
			}
		}
	}
	for _, host := range []string{"100.64.0.1", "100.127.255.254", "127.0.0.2", "[::1]", "[fd7a:115c:a1e0:ab12::1]"} {
		c, err := ParsePrivate("http://" + host + ":4680")
		noErr(t, err)
		equal(t, len(c.ListenAddrs()), 1)
	}
}
