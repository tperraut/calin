package server

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"calin/internal/proto"
	"calin/internal/testkit"
)

const cloudPath = apiRoot + "/gcloud"
const link = "https://accounts.google.com/o/oauth2/auth?fake=1"
const script = `#!/bin/sh
dir=${0%/*}
case "$*" in
 --version) exit 0;;
 "auth list --filter=status:ACTIVE --format=value(account)") [ ! -f "$dir/account" ] || echo dev@example.com; exit 0;;
 "auth print-access-token") [ -f "$dir/account" ] && [ ! -f "$dir/expired" ] || exit 1; echo ya29.SECRET-TOKEN;;
 "auth login"|"auth login --no-launch-browser")
 echo started >> "$dir/started"
 echo $$ > "$dir/pid"
 echo "Visit https://accounts.google.com.example.org/sign-in" >&2
 echo 'Visit ` + link + `' >&2
 if [ -f "$dir/hang" ]; then exec sleep 30; fi
 if [ -f "$dir/fail" ]; then echo "ERROR: it broke" >&2; echo 'ERROR: ` + link + `' >&2; exit 1; fi
 if [ "$3" = "--no-launch-browser" ]; then
 read -r code
 if [ "$code" != "4/good" ]; then echo "ERROR: bad code" >&2; exit 1; fi
 else sleep 0.3; fi
 touch "$dir/account";;
 *) exit 2;;
esac
`

type fakeCloud struct {
	a   *App
	dir string
	h   []string
}

func cloud(t *testing.T, markers ...string) fakeCloud {
	c := config(t, nil)
	c.GcloudBin = filepath.Join(c.Home, "gcloud")
	check(t, os.WriteFile(c.GcloudBin, []byte(script), 0700))
	for _, name := range markers {
		check(t, os.WriteFile(filepath.Join(c.Home, name), nil, 0600))
	}
	a := open(t, c)
	t.Cleanup(func() { check(t, a.Close()) })
	return fakeCloud{a, c.Home, pair(t, a, local, "")}
}
func (f fakeCloud) login(t *testing.T, remote bool) {
	status(t, call(f.a, "POST", cloudPath+"/login", `{"remote":`+strconv.FormatBool(remote)+"}", f.h...), 200)
}
func (f fakeCloud) code(t *testing.T, code string, want int) {
	data, err := proto.Marshal(&proto.GcloudLoginCodeRequest{Code: code})
	check(t, err)
	status(t, call(f.a, "POST", cloudPath+"/login/code", string(data), f.h...), want)
}
func (f fakeCloud) until(t *testing.T, done func(proto.GcloudStatus) bool) proto.GcloudStatus {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		w := call(f.a, "GET", cloudPath, "")
		if strings.Contains(w.Body.String(), "ya29.SECRET-TOKEN") {
			t.Fatal("token in response")
		}
		s := read[proto.GcloudStatus](t, w, 200)
		if done(s) {
			return s
		}
	}
	t.Fatal("gcloud state timed out")
	return proto.GcloudStatus{}
}
func waiting(s proto.GcloudStatus) bool { return s.Login != nil && s.Login.URL != nil }
func TestCloudMissing(t *testing.T) {
	c := config(t, nil)
	c.GcloudBin = filepath.Join(c.Home, "absent")
	a := open(t, c)
	equal(t, read[proto.GcloudStatus](t, call(a, "GET", cloudPath, ""), 200), proto.GcloudStatus{})
	status(t, call(a, "POST", cloudPath+"/login", `{"remote":false}`, pair(t, a, local, "")...), 409)
}
func TestCloudProbe(t *testing.T) {
	for _, markers := range [][]string{nil, {"account", "expired"}, {"account"}} {
		f := cloud(t, markers...)
		s := f.until(t, func(proto.GcloudStatus) bool { return true })
		equal(t, s.Installed, true)
		equal(t, s.SignedIn, len(markers) == 1)
		equal(t, s.Account != nil, len(markers) > 0)
		equal(t, s.Login, nil)
		if s.Account != nil {
			equal(t, *s.Account, "dev@example.com")
		}
	}
}
func TestCloudLogin(t *testing.T) {
	for _, remote := range []bool{false, true} {
		f := cloud(t)
		f.code(t, "good", 409)
		f.login(t, remote)
		s := f.until(t, waiting)
		equal(t, s.Login.State, proto.GcloudLoginStateWaiting)
		equal(t, *s.Login.URL, link)
		equal(t, s.Login.NeedsCode, remote)
		f.login(t, remote)
		if remote {
			for _, bad := range []string{"", "   ", "two words", "line\nbreak", "tab\tinside", "\abell", strings.Repeat("x", 513)} {
				f.code(t, bad, 400)
			}
			f.code(t, " 4/good ", 200)
		} else {
			f.code(t, "good", 409)
		}
		s = f.until(t, func(s proto.GcloudStatus) bool { return s.Login == nil && s.SignedIn })
		equal(t, *s.Account, "dev@example.com")
		data, err := os.ReadFile(filepath.Join(f.dir, "started"))
		check(t, err)
		equal(t, string(data), "started\n")
	}
}
func TestCloudFailure(t *testing.T) {
	for _, remote := range []bool{false, true} {
		var f fakeCloud
		want := "ERROR: it broke"
		if remote {
			f = cloud(t)
			want = "ERROR: bad code"
		} else {
			f = cloud(t, "fail")
		}
		f.login(t, remote)
		if remote {
			f.code(t, "wrong", 200)
		}
		s := f.until(t, func(s proto.GcloudStatus) bool {
			return s.Login != nil && s.Login.State == proto.GcloudLoginStateFailed
		})
		equal(t, s.Login.URL, nil)
		equal(t, *s.Login.Problem, want)
		equal(t, s.SignedIn, false)
		equal(t, read[proto.GcloudStatus](t, call(f.a, "DELETE", cloudPath+"/login", "", f.h...), 200).Login, nil)
	}
}
func TestCloudCancel(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		f := cloud(t, "hang")
		_, stop := startServer(t, f.a)
		status(t, call(f.a, "POST", cloudPath+"/login", `{"remote":false}`), 403)
		f.login(t, false)
		f.until(t, waiting)
		b, err := os.ReadFile(filepath.Join(f.dir, "pid"))
		check(t, err)
		pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
		check(t, err)
		equal(t, testkit.Alive(pid), true)
		if !shutdown {
			status(t, call(f.a, "DELETE", cloudPath+"/login", "", f.h...), 200)
		}
		stop()
		equal(t, testkit.Alive(pid), false)
	}
}
