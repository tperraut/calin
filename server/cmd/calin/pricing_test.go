package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"calin/internal/install"
)

type priced struct{ saved []string }

func (p *priced) SetModelPrices(_ context.Context, catalog []byte) error {
	p.saved = append(p.saved, string(catalog))
	return nil
}

func TestPricesAreRefreshedDailyAndRetriedAfterAQuarter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		start := time.Now()
		var asked []time.Duration
		answers := []install.HTTPResponse{{Status: 500}, {Status: 200, Body: []byte("a")}, {Status: 200, Body: []byte("b")}}
		store := &priced{}
		done := make(chan struct{})
		go func() {
			defer close(done)
			refreshPrices(ctx, store, func(context.Context, string, int64) (install.HTTPResponse, error) {
				asked = append(asked, time.Since(start))
				if len(asked) > len(answers) {
					return install.HTTPResponse{}, errors.New("offline")
				}
				return answers[len(asked)-1], nil
			})
		}()
		time.Sleep(25 * time.Hour)
		cancel()
		<-done
		want := []time.Duration{0, 15 * time.Minute, 24*time.Hour + 15*time.Minute}
		if len(asked) != 3 || asked[1] != want[1] || asked[2] != want[2] || len(store.saved) != 2 || store.saved[0] != "a" {
			t.Errorf("%v %q", asked, store.saved)
		}
	})
}

func TestPricesAreFetchedForARealPricedRunnerOnly(t *testing.T) {
	for _, c := range []struct {
		dry  bool
		ids  []string
		want bool
	}{
		{false, []string{"claude", "mock"}, true},
		{false, []string{"codex"}, true},
		{false, []string{"mock"}, false},
		{true, []string{"claude"}, false},
	} {
		if got := wantsPrices(c.dry, c.ids); got != c.want {
			t.Errorf("%v %q: %v", c.dry, c.ids, got)
		}
	}
}
