package main

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"calin/internal/agents"
	"calin/internal/install"
)

const (
	catalog         = "https://models.dev/api.json"
	maxCatalogBytes = 16 * 1024 * 1024
)

type priceStore interface {
	SetModelPrices(context.Context, []byte) error
}

type fetch func(ctx context.Context, url string, maxBytes int64) (install.HTTPResponse, error)

func wantsPrices(dryRun bool, runners []string) bool {
	return !dryRun && (slices.Contains(runners, agents.CodexID) || slices.Contains(runners, agents.ClaudeID))
}

// refreshPrices keeps the token prices of the models fresh until ctx is done.
func refreshPrices(ctx context.Context, store priceStore, get fetch) {
	for {
		delay := 24 * time.Hour
		if err := loadPrices(ctx, store, get); err != nil {
			slog.Warn("could not refresh model token prices", "error", err)
			delay = 15 * time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func loadPrices(ctx context.Context, store priceStore, get fetch) error {
	response, err := get(ctx, catalog, maxCatalogBytes)
	if err != nil {
		return err
	}
	if response.Status != 200 {
		return fmt.Errorf("models.dev returned HTTP %d", response.Status)
	}
	return store.SetModelPrices(ctx, response.Body)
}
