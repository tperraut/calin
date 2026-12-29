package install

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

func (c checks) systemctl(ctx context.Context, k Check, verb, want, remedy string) CheckResult {
	out, err := c.Run(ctx, "systemctl", verb, UnitName)
	if errors.Is(err, ErrNotFound) {
		return unknown(k, "systemctl not found: this machine does not run systemd")
	}
	if err != nil {
		return unknown(k, "systemctl "+verb+" failed: "+err.Error())
	}
	state := strings.TrimSpace(out.Stdout)
	if state == want {
		return pass(k, UnitName+" is "+state)
	}
	if state == "" {
		state = "unknown"
	}
	return fail(k, UnitName+" is "+state, remedy)
}

func (c checks) agent(ctx context.Context, k Check, program string, args ...string) CheckResult {
	me, err := c.Run(ctx, "id", "-un")
	if err != nil || me.Code == nil || *me.Code != 0 {
		return unknown(k, "cannot tell which user runs this check")
	}
	user := c.layout.User
	env := append([]string{"HOME=" + c.layout.HomeDir, "PATH=" + c.layout.servicePath(), program}, args...)
	var out CommandOutput
	switch strings.TrimSpace(me.Stdout) {
	case user:
		out, err = c.Run(ctx, "env", env...)
	case "root":
		out, err = c.Run(ctx, "runuser", append([]string{"-u", user, "--", "env"}, env...)...)
		if errors.Is(err, ErrNotFound) {
			return unknown(k, "runuser not found")
		}
	default:
		return unknown(k, "run the check as root or as `"+user+"` to check this")
	}
	if err != nil {
		return unknown(k, "could not run "+program+": "+err.Error())
	}
	return c.agentResult(k, program, out)
}

func (c checks) agentResult(k Check, program string, out CommandOutput) CheckResult {
	user := c.layout.User
	code := value(out.Code, -1)
	if code == 0 {
		if k == GH {
			return pass(k, "`gh auth status` succeeds as "+user)
		}
		version, _, _ := strings.Cut(out.Stdout, "\n")
		return pass(k, "`claude --version` runs as "+user+": "+strings.TrimSpace(version))
	}
	if code == 127 {
		fix := "install the GitHub CLI (gh)"
		if k == Claude {
			fix = "install Claude Code for " + user + " (in " + c.layout.HomeDir + "/.local/bin or /usr/local/bin)"
		}
		return fail(k, "`"+program+"` is not on "+user+"'s PATH", fix)
	}
	exit := "a signal"
	if out.Code != nil {
		exit = fmt.Sprintf("code %d", code)
	}
	if k == Claude {
		return fail(k, "`claude --version` exited with "+exit, "run `sudo -u "+user+" -H claude --version` to see why")
	}
	return fail(k, "`gh auth status` exited with "+exit+": not signed in", "sign in as "+user+": in Calin's terminal, or `sudo -u "+user+" -H gh auth login`")
}
