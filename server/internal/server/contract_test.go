package server

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

var (
	rustRoute = regexp.MustCompile(`\broute\(\s*(Get|Post|Put|Delete),\s*("[^"]+"|[A-Z_]+),\s*(\w+),\s*\w+::\w+,?\s*\)`)
	rustConst = regexp.MustCompile(`const ([A-Z_]+): &str = ("[^"]+");`)
	accessOf  = map[string]access{"Anyone": anyone, "SignedIn": signedIn, "Paired": paired, "Confirmed": confirmed, "AgentToken": tool}
)

func TestRouteContract(t *testing.T) {
	data, err := os.ReadFile("../../../crates/calin-server/src/lib.rs")
	check(t, err)
	named := map[string]string{}
	for _, m := range rustConst.FindAllStringSubmatch(string(data), -1) {
		named[m[1]] = m[2]
	}
	want := map[string]access{}
	for _, m := range rustRoute.FindAllStringSubmatch(string(data), -1) {
		path := m[2]
		if constant, ok := named[path]; ok {
			path = constant
		}
		level, known := accessOf[m[3]]
		equal(t, known, true)
		want[strings.ToUpper(m[1])+" "+apiRoot+strings.Trim(path, `"`)] = level
	}
	equal(t, len(want), strings.Count(string(data), "        route("))
	for _, row := range allRoutes() {
		if !apiPath(row.path) {
			continue
		}
		key := row.method + " " + row.path
		rust, ok := want[key]
		if !ok {
			t.Errorf("duplicate route, or one the Rust server does not have: %s", key)
		} else if rust != row.access {
			t.Errorf("wrong access for %s", key)
		}
		delete(want, key)
	}
	for key := range want {
		t.Errorf("missing route %s", key)
	}
}
