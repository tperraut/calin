package workspace

import (
	"testing"
	"time"
)

func TestSizeCache(t *testing.T) {
	var c SizeCache
	now := time.Now()
	if c.Lookup("a", now).State != Measure || c.Lookup("a", now).State != Pending || c.Lookup("a", now).Bytes != nil {
		t.Fatal()
	}
	c.Record("a", new(uint64(42)), now)
	if c.Lookup("b", now).State != Measure {
		t.Fatal()
	}
	c.Forget("b")
	c.Record("b", new(uint64(1)), now)
	if c.Lookup("b", now).State != Measure {
		t.Fatal()
	}
	if x := c.Lookup("a", now.Add(5*time.Minute)); x.State != Known || *x.Bytes != 42 {
		t.Fatal(x)
	}
	if c.Lookup("a", now.Add(10*time.Minute)).State != Measure || c.Lookup("a", now).State != Pending {
		t.Fatal()
	}
	c.Record("a", nil, now)
	if x := c.Lookup("a", now); x.State != Known || x.Bytes != nil {
		t.Fatal(x)
	}
	c.Forget("a")
	if x := c.Lookup("a", now); x.State != Measure || x.Bytes != nil {
		t.Fatal(x)
	}
}
