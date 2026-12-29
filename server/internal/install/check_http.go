package install

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"calin/internal/auth"
)

const healthPath = "/api/v1/health"

func healthBody(body []byte) (calin, public bool) {
	var obj map[string]any
	if json.Unmarshal(body, &obj, jsontext.AllowDuplicateNames(true)) != nil || obj["name"] != "calin" {
		return false, false
	}
	return true, len(obj) == 2 && obj["auth"] == "required"
}

func (c checks) loopback(ctx context.Context) (CheckResult, CheckResult) {
	bind := c.layout.Bind()
	url := "http://" + bind + healthPath
	r, err := c.Get(ctx, url)
	if errors.Is(err, ErrConnect) {
		return fail(LoopbackListening, "nothing listens on "+bind, "`journalctl -u calin -n 50` shows why the service is not serving"),
			unknown(LoopbackHealth, "nothing to ask: the port is closed")
	}
	if err != nil {
		return fail(LoopbackListening, bind+" does not answer HTTP: "+err.Error(), fmt.Sprintf("make sure no other program uses port %d", c.layout.Port)),
			unknown(LoopbackHealth, "no answer to ask")
	}
	listening := pass(LoopbackListening, bind+" answers HTTP")
	calin, public := healthBody(r.Body)
	if r.Status != 200 || !calin {
		return listening, fail(LoopbackHealth, noHealth(url, r.Status), fmt.Sprintf("another program may hold port %d; `ss -ltnp` shows which", c.layout.Port))
	}
	if !public {
		return listening, fail(LoopbackHealth, "Calin answers without requiring sign-in: public mode is off", "check that the unit has EnvironmentFile="+EnvPath+" and that it sets CALIN_PUBLIC_URL")
	}
	return listening, pass(LoopbackHealth, healthPath+" answers {\"name\":\"calin\",\"auth\":\"required\"}: sign-in is required")
}

func noHealth(url string, status int) string {
	return fmt.Sprintf("%s answered HTTP %d without Calin's health body", url, status)
}

func (c checks) public(ctx context.Context) CheckResult {
	origin := c.PublicURL()
	url := origin + healthPath
	r, err := c.Get(ctx, url)
	switch {
	case errors.Is(err, ErrTLS):
		return fail(PublicURL, "TLS to "+c.domain+" failed: "+strings.TrimPrefix(err.Error(), ErrTLS.Error()+": "),
			"Caddy gets a certificate once the domain's DNS points here and ports 80 and 443 are open; `journalctl -u caddy` says why it has not")
	case errors.Is(err, ErrConnect):
		return fail(PublicURL, "cannot connect to "+c.domain+": "+strings.TrimPrefix(err.Error(), ErrConnect.Error()+": "),
			"check the DNS record for the domain, the firewall (port 443) and that Caddy runs")
	case err != nil:
		return fail(PublicURL, url+": "+err.Error(), "check that Caddy runs: `systemctl status caddy`")
	case r.Status >= 502 && r.Status <= 504:
		return fail(PublicURL, fmt.Sprintf("the proxy answers HTTP %d at %s: it cannot reach Calin", r.Status, origin), "check that calin runs and that the Caddy site proxies to "+c.layout.Bind())
	}
	if _, public := healthBody(r.Body); r.Status == 200 && public {
		return pass(PublicURL, origin+" answers through the proxy with a valid certificate")
	}
	return fail(PublicURL, noHealth(url, r.Status), "check that the main Caddyfile imports the Calin site, then `systemctl reload caddy`")
}

func (c checks) provider(ctx context.Context) CheckResult {
	url := strings.TrimSuffix(c.issuer, "/") + "/.well-known/openid-configuration"
	const remedy = "check the issuer URL with your identity provider, and that this server can reach it"
	r, err := c.Get(ctx, url)
	if err != nil {
		return fail(Provider, url+": "+err.Error(), remedy)
	}
	if r.Status != 200 {
		return fail(Provider, fmt.Sprintf("%s answered HTTP %d", url, r.Status), remedy)
	}
	var d struct {
		Issuer *string `json:"issuer"`
	}
	if json.Unmarshal(r.Body, &d, jsontext.AllowDuplicateNames(true)) != nil || d.Issuer == nil {
		return fail(Provider, url+" is not an OpenID Connect discovery document", remedy)
	}
	if auth.SameIssuer(c.issuer, *d.Issuer) {
		return pass(Provider, url+" is reachable and names this issuer")
	}
	return fail(Provider, "the provider calls itself `"+*d.Issuer+"`, not `"+c.issuer+"`", "set CALIN_OIDC_ISSUER to `"+*d.Issuer+"` (re-run install with it)")
}
