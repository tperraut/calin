package agents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUsageRecordings(t *testing.T) {
	for _, path := range recordings(t, "claude-probes", 2) {
		var input string
		var output []string
		for _, line := range lines(t, path) {
			rec := object(parse(line))
			m := string(raw(rec["msg"]))
			if rec["dir"] == "in" {
				input = m
			} else {
				output = append(output, m)
			}
		}
		bin := script(t, `set -e
 test "$*" = "-p --input-format stream-json --output-format stream-json --verbose --safe-mode --no-session-persistence"
 test -z "$(ls -A)"
 pwd > "$0.cwd"
 ls -ld . > "$0.mode"
 IFS= read -r line
 echo "$line" > "$0.in"
 echo garbage
 echo '{"type":"control_response","response":{"request_id":"other"}}'
 cat <<'END'
`+strings.Join(output, "\n")+"\nEND")
		windows, err := ClaudeRunner{Bin: bin}.LimitsNow(t.Context())
		if strings.Contains(path, "signed-out") {
			if err == nil || !strings.Contains(err.Error(), "no plan limits") {
				t.Fatal(err)
			}
		} else if err != nil || len(windows) != 2 || windows[0].Name != "five_hour" || windows[0].Used != .415 || *windows[0].ResetsAt != 1767243600000 || windows[1].Name != "seven_day" || windows[1].Used != .165 {
			t.Fatal(windows, err)
		}
		if lines(t, bin+".in")[0] != input || !strings.HasPrefix(lines(t, bin+".mode")[0], "drwx------") {
			t.Fatal("probe invocation")
		}
		if _, err := os.Stat(lines(t, bin+".cwd")[0]); !os.IsNotExist(err) {
			t.Fatal("probe directory survived")
		}
	}
}

func TestUsageWindows(t *testing.T) {
	w, err := usageWindows(object(parse(`{"rate_limits":{"five_hour":{"utilization":-12,"resets_at":"bad","locked_reason":" "},"seven_day":{"locked_reason":"restricted"},"seven_day_sonnet":{"utilization":110},"other":{"utilization":1}}}`)))
	if err != nil || len(w) != 3 || w[0].Used != 0 || w[0].ResetsAt != nil || w[0].Refused || !w[1].Refused || w[1].Used != 1 || w[2].Used != 1 || !w[2].Refused {
		t.Fatal(w, err)
	}
	if _, err := usageWindows(nil); err == nil {
		t.Fatal("no windows")
	}
}

func TestClaudeDiscovery(t *testing.T) {
	for _, status := range []string{"true", "false", "null"} {
		bin := script(t, `if [ "$*" = "auth status" ];then echo '{"loggedIn":`+status+`}';exit 1;fi
 read line
 echo '{"type":"system"}'
 echo '{"type":"control_response","response":{"request_id":"calin-list-models","subtype":"success","response":{"models":[{"value":"default","resolvedModel":"v"},{"value":"alias","displayName":"Alias","resolvedModel":"v"},{"value":"alias"},{"value":"new","resolvedModel":"v2"},{"value":"v2","displayName":"Explicit"}]}}}'`)
		d := ClaudeRunner{Bin: bin}.Discover(t.Context())
		if d.Err != nil || len(d.Models) != 4 || !d.Models[0].Default || d.Models[2].Label != "Explicit" || d.Models[3].ID != "v" || string(raw(d.SignedIn)) != status {
			t.Fatal(d)
		}
	}
	m := claudeModels([]any{obj{"value": "default", "resolvedModel": "v"}})
	if len(m) != 1 || !m[0].Default || m[0].ID != "v" {
		t.Fatal(m)
	}
	var rows []any
	for i := range 200 {
		rows = append(rows, obj{"value": fmt.Sprint(i), "resolvedModel": "extra"})
	}
	if m = claudeModels(rows); len(m) != 200 || m[199].ID != "199" {
		t.Fatal(m)
	}
}

func TestCodexDiscovery(t *testing.T) {
	const hello = `if [ "$*" = "login status" ];then exit 0;fi
 test "$*" = app-server || exit 1
 read line;echo "$line" > "$0.in"
 echo '{"method":"account/updated"}';echo '{"id":0,"result":{}}'
 read line;echo "$line" >> "$0.in"
 read line;echo "$line" >> "$0.in"
 `
	bin := script(t, hello+`echo '{"id":1,"result":{"nextCursor":"c2","data":[{"model":"a","isDefault":true},{"model":"b","hidden":true}]}}'
 read line;echo "$line" >> "$0.in"
 echo '{"id":2,"result":{"data":[{"model":"c"}]}}'`)
	d := CodexRunner{Bin: bin}.Discover(t.Context())
	if d.Err != nil || !*d.SignedIn || len(d.Models) != 2 || !d.Models[0].Default || d.Models[1].ID != "c" {
		t.Fatal(d)
	}
	requests := lines(t, bin+".in")
	if len(requests) != 4 || !strings.Contains(requests[3], `"cursor":"c2"`) {
		t.Fatal(requests)
	}
	bin = script(t, hello+`echo '{"id":1,"result":{"rateLimits":{"primary":{"usedPercent":7,"windowDurationMins":300,"resetsAt":1796744810},"secondary":{"usedPercent":100,"windowDurationMins":10080},"rateLimitReachedType":"limit"}}}'`)
	w, err := CodexRunner{Bin: bin}.LimitsNow(t.Context())
	if err != nil || len(w) != 2 || w[0].Used != .07 || *w[0].ResetsAt != 1796744810000 || w[1].Name != "seven_day" || !w[1].Refused {
		t.Fatal(w, err)
	}
	requests = lines(t, bin+".in")
	if len(requests) != 3 || requests[2] != `{"id":1,"method":"account/rateLimits/read"}` {
		t.Fatal(requests)
	}
	for _, test := range []struct {
		line  string
		fails bool
	}{{`{"id":1,"error":{"message":"not signed in"}}`, true}, {`{"id":10,"result":{"nextCursor":"more"}}`, false}} {
		d := CodexRunner{Bin: script(t, hello+"echo '"+test.line+"'")}.Discover(t.Context())
		if (d.Err != nil) != test.fails {
			t.Fatal(d)
		}
	}
}

func TestProbeFailures(t *testing.T) {
	for _, body := range []string{"read line;echo garbage", "exit 3", `read line;echo '{"type":"control_response","response":{"request_id":"calin-usage","subtype":"error","error":"Unsupported"}}'`, "sleep 600"} {
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		_, err := ClaudeRunner{Bin: script(t, body)}.LimitsNow(ctx)
		cancel()
		if err == nil || strings.Contains(body, "Unsupported") && err.Error() != "Unsupported" {
			t.Fatal(err)
		}
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := (ClaudeRunner{Bin: missing}).LimitsNow(t.Context()); err == nil {
		t.Fatal("missing probe")
	}
}

func TestProbeConversation(t *testing.T) {
	var count int
	p := probe{bin: script(t, `while IFS= read -r line;do printf '{"seen":%s}\n' "$line";done`), opening: obj{"id": 1}, answer: func(m obj) ([]obj, bool, error) {
		count++
		if unsigned(m.child("seen")["id"]) != uint64(count) {
			t.Fatal(m)
		}
		return []obj{{"id": 2}}, count == 2, nil
	}}
	if err := p.run(t.Context(), 5*time.Second); err != nil || count != 2 {
		t.Fatal(err, count)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	for _, tc := range []struct{ bin, want string }{
		{script(t, "read line; exec sleep 600"), "the CLI did not answer in time"},
		{script(t, "read line;exit 0"), "the CLI exited without answering"},
		{missing, missing + ": "},
		{script(t, `read line; printf '\377\n'`), "stream did not contain valid UTF-8"},
	} {
		p.bin = tc.bin
		limit := 5 * time.Second
		if tc.want == "the CLI did not answer in time" {
			limit = 100 * time.Millisecond
		}
		if err := p.run(t.Context(), limit); err == nil || !strings.HasPrefix(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.want, err)
		}
	}
}

func TestUsageResetTimes(t *testing.T) {
	for _, date := range []string{"2026-12-28 10:00:00Z", "2026-12-28T10:00:00+0000", "2026-12-28 11:30:00+0130"} {
		w, err := usageWindows(object(parse(`{"rate_limits":{"five_hour":{"utilization":3,"resets_at":"` + date + `","locked_reason":false}}}`)))
		if err != nil || len(w) != 1 || w[0].Refused || w[0].ResetsAt == nil || *w[0].ResetsAt != time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC).UnixMilli() {
			t.Errorf("%s: %v %v", date, w, err)
		}
	}
}
