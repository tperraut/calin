package server

import (
	"fmt"
	"strings"
	"testing"
)

var accessNames = map[access]string{anyone: "anyone", signedIn: "signed-in", paired: "paired", confirmed: "confirmed", tool: "tool"}

func TestRouteContract(t *testing.T) {
	want := map[string]bool{}
	for line := range strings.Lines(contents(t, "testdata/routes.txt")) {
		want[strings.TrimSpace(line)] = true
	}
	for _, row := range allRoutes() {
		if !apiPath(row.path) {
			continue
		}
		key := fmt.Sprintf("%s %s %s", row.method, row.path, accessNames[row.access])
		if !want[key] {
			t.Errorf("%s is served twice, or is not in testdata/routes.txt with that access", key)
		}
		delete(want, key)
	}
	for key := range want {
		t.Errorf("%s is not served", key)
	}
}

func TestAStrangerIsRefusedOnEveryRoute(t *testing.T) {
	a := routeApp(t, publicEnv())
	for _, row := range allRoutes() {
		if !apiPath(row.path) || row.access == anyone {
			continue
		}
		path := strings.NewReplacer("{", "", "}", "").Replace(row.path)
		want := 401
		if row.access == tool {
			want = 404
		}
		if w := call(a, row.method, path, "{}", "Host", public); w.Code != want {
			t.Errorf("%s %s answered %d", row.method, path, w.Code)
		}
	}
}
