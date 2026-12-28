package workflow

import (
	"strings"
	"testing"
)

func TestDraftAliasBudget(t *testing.T) {
	for _, r := range []struct {
		max   int
		valid bool
	}{{7, false}, {8, true}} {
		v, err := ReadDraft("a: &a [1, true]\nb: [*a,*a]", r.max)
		if (err == nil) != r.valid || r.valid && string(v) != `{"a":[1,true],"b":[[1,true],[1,true]]}` {
			t.Fatal(v, err)
		}
	}
	if _, err := ReadDraft("a: &a ["+strings.Repeat("x,", 2000)+"]\nb: ["+strings.Repeat("*a,", 2000)+"]", 10000); err == nil {
		t.Fatal("unbounded replay")
	}
}
