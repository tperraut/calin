package agents

import (
	"context"
	"errors"

	"calin/internal/proto"
)

func (r CodexRunner) probe(ctx context.Context, limits bool) ([]proto.ModelInfo, Limits, error) {
	var models []proto.ModelInfo
	var windows Limits
	limit := listLimit
	fallback := "the CLI cannot list its models"
	if limits {
		limit = limitsLimit
		fallback = "the CLI cannot report its limits"
	}
	p := probe{bin: r.Binary(), args: []string{"app-server"}, opening: obj{"id": 0, "method": "initialize", "params": clientInfo()}}
	p.answer = func(m obj) ([]obj, bool, error) {
		id := uintPtr(m["id"])
		if id == nil || m.has("method") {
			return nil, false, nil
		}
		if m.has("error") {
			return nil, true, errors.New(textOr(m.child("error")["message"], fallback))
		}
		result := m.child("result")
		if limits {
			if *id != 1 {
				return []obj{initialized(), {"id": 1, "method": "account/rateLimits/read"}}, false, nil
			}
			windows = codexWindows(result.child("rateLimits"))
			if len(windows) == 0 {
				return nil, true, errors.New(noWindow)
			}
			return nil, true, nil
		}
		if *id == 0 {
			return []obj{initialized(), modelPage(1, nil)}, false, nil
		}
		for _, row := range array(result["data"]) {
			if len(models) >= maxModels {
				break
			}
			entry := object(row)
			model := entry.str("model")
			if model == "" || entry["hidden"] == true {
				continue
			}
			models = append(models, proto.ModelInfo{ID: model, Label: textOr(entry["displayName"], model), Description: entry.str("description"), Default: entry["isDefault"] == true})
		}
		if cursor := textPtr(result["nextCursor"]); cursor != nil && *id < 10 {
			return []obj{modelPage(*id+1, cursor)}, false, nil
		}
		return nil, true, nil
	}
	err := p.run(ctx, limit)
	return models, windows, err
}

func modelPage(id uint64, cursor *string) obj {
	return obj{"id": id, "method": "model/list", "params": obj{"includeHidden": false, "cursor": cursor}}
}

func (r CodexRunner) Discover(ctx context.Context) Discovery {
	signed, _ := statusOf(ctx, r.Binary(), "login", "status")
	models, _, err := r.probe(ctx, false)
	return Discovery{SignedIn: signed, Models: models, Err: err}
}

func (r CodexRunner) LimitsNow(ctx context.Context) (Limits, error) {
	_, windows, err := r.probe(ctx, true)
	return windows, err
}
