package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func logged(t *testing.T, filter *string) string {
	t.Helper()
	var out bytes.Buffer
	vars := []string{}
	if filter != nil {
		vars = append(vars, "CALIN_LOG="+*filter)
	}
	environment(t, vars...)
	before := slog.Default()
	t.Cleanup(func() { slog.SetDefault(before) })
	initLogging(&out)
	for n, level := range []slog.Level{levelTrace, slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError} {
		slog.Log(context.Background(), level, fmt.Sprintf("m%d", n))
	}
	return out.String()
}

func TestTheLogFilter(t *testing.T) {
	for filter, first := range map[string]int{
		"trace": 0, "DEBUG": 1, "info": 2, "warn": 3, "error": 4, "off": 5, "3": 2, "": 4,
		"calin=debug": 1, "calin": 0, "warn,calin=debug": 1, "calin=warn,trace": 3, "tower_http=trace": 5,
		"tower_http=trace,info": 2, "calin_core=trace": 5, "calin=": 0,
	} {
		out := logged(t, &filter)
		for n := range 5 {
			if strings.Contains(out, fmt.Sprintf("msg=m%d\n", n)) != (n >= first) {
				t.Errorf("%q: m%d in\n%s", filter, n, out)
			}
		}
	}
	out := logged(t, nil)
	if strings.Contains(out, "msg=m1\n") || !strings.Contains(out, "msg=m2\n") {
		t.Error(out)
	}
}

func TestAFilterThatDoesNotParseIsIgnoredWithAWarning(t *testing.T) {
	for _, filter := range []string{"calin=nonsense", "a=b=c", "=debug", "info, calin=debug"} {
		out := logged(t, &filter)
		contains(t, out, "ignoring CALIN_LOG="+filter+"; using info", "msg=m2\n")
	}
}

func TestATargetIsThePackageThatLogs(t *testing.T) {
	for function, want := range map[string]string{
		"calin/internal/core.RefuseRustHome":      "calin_core",
		"calin/internal/core/store.(*Store).Open": "calin_core::store",
		"calin/internal/server.openPush.func1":    "calin_server",
		"main.serve":                              "calin",
		"net/http.(*Server).logf":                 "net::http",
	} {
		if got := target(function); got != want {
			t.Errorf("%s: %s", function, got)
		}
	}
}
