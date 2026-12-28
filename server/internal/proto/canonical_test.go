package proto

import "testing"

func TestCanonicalSortsNamesAndKeepsTheLastDuplicate(t *testing.T) {
	got, err := Canonical([]byte(` {"b": 1.50, "a": {"z": [1e2, "\u0041"], "y": null}, "b": 2} `))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"a":{"y":null,"z":[100.0,"A"]},"b":2}`; string(got) != want {
		t.Errorf("got %s, want %s", got, want)
	}
	for _, invalid := range []string{``, `{`, `{} {}`, `nope`} {
		if got, err := Canonical([]byte(invalid)); err == nil {
			t.Errorf("%q reads as %s", invalid, got)
		}
	}
}
