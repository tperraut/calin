package core

import (
	"calin/internal/secret"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

func TestATokenNamesItsAgentUntilItIsDropped(t *testing.T) {
	var tokens Tokens
	a, b := AgentRef{"s1", "a1"}, AgentRef{"s1", "a2"}
	x, y := tokens.Issue(a), tokens.Issue(b)
	defer y.Revoke()
	raw := x.Value().Reveal()
	if _, err := hex.DecodeString(raw); err != nil || len(raw) != 64 || x.Value().Equal(y.Value()) {
		t.Fatal("bad token")
	}
	if strings.Contains(fmt.Sprintf("%#v %v %x", x, &tokens, x.Value()), raw) {
		t.Fatal("token disclosed")
	}
	if got, ok := tokens.Agent(x.Value()); !ok || got != a || !tokens.IsLive(a) {
		t.Fatal(got)
	}
	for _, bad := range []string{"", raw[1:]} {
		if _, ok := tokens.Agent(secret.New(bad)); ok {
			t.Fatal("accepted invalid token")
		}
	}
	x.Revoke()
	if _, ok := tokens.Agent(secret.New(raw)); ok || tokens.IsLive(a) {
		t.Fatal("still live")
	}
	if got, ok := tokens.Agent(y.Value()); !ok || got != b {
		t.Fatal(got)
	}
}
func TestTwoStartsOfOneAgentHaveTwoTokens(t *testing.T) {
	var tokens Tokens
	a := AgentRef{"s1", "a1"}
	x, y := tokens.Issue(a), tokens.Issue(a)
	defer y.Revoke()
	if x.Value().Equal(y.Value()) {
		t.Fatal("same token")
	}
	x.Revoke()
	if got, ok := tokens.Agent(y.Value()); !ok || got != a || !tokens.IsLive(a) {
		t.Fatal(got)
	}
}
