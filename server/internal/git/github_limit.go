package git

import (
	"context"
	"math"
)

// RateWindow is one budget window of GitHub's.
type RateWindow struct {
	Limit     uint32
	Remaining uint32

	// ResetsAt is when the window resets, in Unix milliseconds.
	ResetsAt int64
}

// RateLimit is the windows Calin spends: `gh` uses the GraphQL one on `issue list`, `pr list` and
// `api graphql`, and the REST one, Core, on the rest.
type RateLimit struct {
	GraphQL *RateWindow
	Core    *RateWindow
}

// Tightest is the window with the fewest requests left: the one to wait for.
func (l RateLimit) Tightest() *RateWindow {
	if l.GraphQL == nil || l.Core != nil && l.Core.Remaining < l.GraphQL.Remaining {
		return l.Core
	}
	return l.GraphQL
}

// RateLimit is the budget GitHub reports now. Reading it does not spend any.
func (g GitHub) RateLimit(ctx context.Context) (RateLimit, error) {
	const what = "api rate_limit"
	out, err := g.ghAnywhere(ctx, what, "api", "rate_limit")
	if err != nil {
		return RateLimit{}, err
	}
	raw, err := parseAnswer[rawRateLimit](what, out)
	return RateLimit{raw.Resources.GraphQL.window(), raw.Resources.Core.window()}, err
}

type rawRateLimit struct {
	Resources struct {
		GraphQL *rawWindow `json:"graphql"`
		Core    *rawWindow `json:"core"`
	} `json:"resources"`
}

type rawWindow struct {
	Limit     uint32 `json:"limit"`
	Remaining uint32 `json:"remaining"`

	// Reset is in Unix seconds.
	Reset int64 `json:"reset"`
}

func (raw *rawWindow) window() *RateWindow {
	if raw == nil {
		return nil
	}
	seconds := min(max(raw.Reset, math.MinInt64/1000), math.MaxInt64/1000)
	return &RateWindow{raw.Limit, raw.Remaining, seconds * 1000}
}
