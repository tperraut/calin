package install

import (
	"context"
	"fmt"
	"strings"
)

type Check string

const (
	UnitFile          Check = "unit file"
	ServiceActive     Check = "service running"
	ServiceEnabled    Check = "starts at boot"
	EnvFile           Check = "environment file"
	LoopbackListening Check = "loopback port"
	LoopbackHealth    Check = "public mode"
	PublicURL         Check = "public URL"
	Provider          Check = "identity provider"
	Claude            Check = "claude CLI"
	GH                Check = "gh signed in"
)

func (c Check) Essential() bool {
	switch c {
	case ServiceActive, EnvFile, LoopbackListening, LoopbackHealth, PublicURL, Provider:
		return true
	case UnitFile, ServiceEnabled, Claude, GH:
		return false
	}
	return false
}

type Status string

const (
	Pass          Status = "pass"
	Fail          Status = "FAIL"
	CouldNotCheck Status = "could not check"
)

type CheckResult struct {
	Check          Check
	Status         Status
	Reason, Remedy string
}

func pass(k Check, reason string) CheckResult         { return CheckResult{k, Pass, reason, ""} }
func fail(k Check, reason, remedy string) CheckResult { return CheckResult{k, Fail, reason, remedy} }
func unknown(k Check, reason string) CheckResult      { return CheckResult{k, CouldNotCheck, reason, ""} }

type Usability string

const (
	Usable    Usability = "yes"
	NotUsable Usability = "no"
	Unknown   Usability = "unknown: some essential checks could not run (try as root)"
)

type CheckReport struct{ Results []CheckResult }

func (r CheckReport) Usability() Usability {
	verdict := Usable
	for _, v := range r.Results {
		if !v.Check.Essential() {
			continue
		}
		switch v.Status {
		case Fail:
			return NotUsable
		case CouldNotCheck:
			verdict = Unknown
		case Pass:
		}
	}
	return verdict
}

func (r CheckReport) IsUsable() bool { return r.Usability() == Usable }

func (r CheckReport) Get(k Check) CheckResult {
	for _, v := range r.Results {
		if v.Check == k {
			return v
		}
	}
	return CheckResult{}
}

func (r CheckReport) String() string {
	var out strings.Builder
	width := 0
	for _, v := range r.Results {
		width = max(width, len(v.Check))
	}
	for _, v := range r.Results {
		fmt.Fprintf(&out, "%-*s  %-*s  %s\n", width, v.Check, len(CouldNotCheck), v.Status, v.Reason)
		if v.Remedy != "" {
			fmt.Fprintf(&out, "%-*s  %-*s  -> %s\n", width, "", len(CouldNotCheck), "", v.Remedy)
		}
	}
	fmt.Fprintf(&out, "\nUsable: %s\n", r.Usability())
	return out.String()
}

type checks struct {
	CheckTarget
	Probes
}

func RunChecks(ctx context.Context, target CheckTarget, p Probes) CheckReport {
	c := checks{target, p}
	r := []CheckResult{
		c.unit(),
		c.systemctl(ctx, ServiceActive, "is-active", "active", "`journalctl -u calin -n 50` shows why; start it with `systemctl start calin`"),
		c.systemctl(ctx, ServiceEnabled, "is-enabled", "enabled", "`systemctl enable calin` (as root)"),
		c.env(),
	}
	listening, health := c.loopback(ctx)
	r = append(r, listening, health, c.public(ctx), c.provider(ctx), c.agent(ctx, Claude, "claude", "--version"), c.agent(ctx, GH, "gh", "auth", "status"))
	return CheckReport{r}
}
