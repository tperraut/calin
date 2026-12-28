package push

import (
	"strings"
	"testing"
)

func TestGoneWithPipeInEndpoint(t *testing.T) {
	f := deliveries(t)
	f.add("a", "/410/x-y")
	path := f.store.path
	write(t, path, strings.Replace(read(t, path), "x-y", "x|y", 1))
	f.store = reopen(t, f.store)
	equal(t, len(f.store.List("a")), 1)
	d := f.once()
	equal(t, d.Outcome, Gone)
	equal(t, d.Removed, true)
	equal(t, len(f.store.List("a")), 0)
}

func TestLoadKeepsUnescapedPercent(t *testing.T) {
	s, _ := fixture(t)
	subscribe(t, s, "a", "x-y")
	write(t, s.path, strings.Replace(read(t, s.path), "x-y", "x%y", 1))
	r := reopen(t, s)
	equal(t, r.LoadReport().InvalidDropped, 0)
	equal(t, len(r.List("a")), 1)
}
