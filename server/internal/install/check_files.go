package install

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"calin/internal/auth"
	"calin/internal/text"
)

func (c checks) unit() CheckResult {
	data, err := c.Read(UnitPath)
	if errors.Is(err, os.ErrNotExist) {
		return fail(UnitFile, UnitPath+" does not exist", "run the steps that `calin server install` prints")
	}
	if err != nil {
		return unknown(UnitFile, "cannot read "+UnitPath+": "+text.OSError(err))
	}
	want, got := normalizeUnit(RenderUnit(c.layout)), normalizeUnit(text.Lossy(data))
	if slices.Equal(want, got) {
		return pass(UnitFile, UnitPath+" matches what install writes")
	}
	return fail(UnitFile, UnitPath+" drifted from what install writes: "+drift(want, got),
		"install the unit `calin server install` renders, then `systemctl daemon-reload && systemctl restart calin`")
}

func drift(want, got []string) string {
	for n, v := range want {
		if n >= len(got) {
			return "lacks `" + v + "`"
		}
		if v != got[n] {
			return "differs at `" + v + "`"
		}
	}
	return "has lines install does not write"
}

const reinstall = "install the calin.env that `calin server install` renders"

func (c checks) env() CheckResult {
	info, err := c.Metadata(EnvPath)
	if errors.Is(err, os.ErrNotExist) {
		return fail(EnvFile, EnvPath+" does not exist", "install it from the staged calin.env as `calin server install` prints")
	}
	if err != nil {
		return CheckResult{EnvFile, CouldNotCheck, "cannot inspect " + EnvPath + ": " + text.OSError(err), "run the check as root"}
	}
	if mode := info.Mode & 07777; mode != 0600 {
		return fail(EnvFile, fmt.Sprintf("%s has mode %04o; it holds a secret and must be 0600", EnvPath, mode), "chmod 600 "+EnvPath)
	}
	if info.UID != 0 {
		return fail(EnvFile, fmt.Sprintf("%s is owned by uid %d, not root", EnvPath, info.UID), "chown root:root "+EnvPath)
	}
	data, err := c.Read(EnvPath)
	if errors.Is(err, os.ErrPermission) {
		return CheckResult{EnvFile, CouldNotCheck, EnvPath + " has mode 0600 and owner root, but only root can read its variables", "run the check as root to verify the variables"}
	}
	if err != nil {
		return unknown(EnvFile, "cannot read "+EnvPath+": "+text.OSError(err))
	}
	if !utf8.Valid(data) {
		return fail(EnvFile, EnvPath+" is not valid UTF-8", reinstall)
	}
	pairs, err := ParseEnvFile(string(data))
	if err != nil {
		return fail(EnvFile, EnvPath+" cannot be read as systemd reads it ("+err.Error()+")", reinstall)
	}
	return c.envValues(pairs)
}

func (c checks) envValues(pairs []Pair) CheckResult {
	values := map[string]string{}
	for _, v := range pairs {
		values[v.Key] = v.Value
	}
	var missing, mismatch []string
	for _, k := range required {
		if values[k] == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return fail(EnvFile, EnvPath+" lacks "+strings.Join(missing, ", "), reinstall)
	}
	if values[auth.EnvPublicURL] != c.PublicURL() {
		mismatch = append(mismatch, "CALIN_PUBLIC_URL does not match the domain")
	}
	if !auth.SameIssuer(c.issuer, values[auth.EnvIssuer]) {
		mismatch = append(mismatch, "CALIN_OIDC_ISSUER does not match the issuer")
	}
	if len(mismatch) > 0 {
		return fail(EnvFile, EnvPath+": "+strings.Join(mismatch, "; "), "check the domain and issuer given to check, or re-install calin.env")
	}
	return pass(EnvFile, EnvPath+" has mode 0600, owner root, and every required variable")
}
