package store

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"calin/internal/core"
	"calin/internal/proto"
)

type rates struct {
	Input      *float64 `json:"input"`
	Output     *float64 `json:"output"`
	CacheRead  *float64 `json:"cache_read"`
	CacheWrite *float64 `json:"cache_write"`
}

func (r *rates) usable() bool {
	free := func(rate *float64) bool { return rate == nil || *rate >= 0 }
	return r.Input != nil && *r.Input > 0 && r.Output != nil && *r.Output > 0 &&
		free(r.CacheRead) && free(r.CacheWrite)
}

const codexRunner = "codex"

var priceProviders = map[string]string{codexRunner: "openai", "claude": "anthropic"}

// modelPrices is by runner id, then model id; a runner whose provider has no usable price is left
// out.
type modelPrices map[string]map[string]rates

// RunnerModel is a model as a runner names it.
type RunnerModel struct {
	Runner, Model string
}

func parsePrices(catalog []byte) (modelPrices, error) {
	value, err := proto.Canonical(catalog)
	if err != nil {
		return nil, core.EncodingFailure(err)
	}
	prices := make(modelPrices)
	providers := members(value)
	for runner, provider := range priceProviders {
		models := make(map[string]rates)
		for id, model := range members(members(providers[provider])["models"]) {
			var cost rates
			if json.Unmarshal(members(model)["cost"], &cost) == nil && cost.usable() {
				models[id] = cost
			}
		}
		if len(models) > 0 {
			prices[runner] = models
		}
	}
	return prices, nil
}

// members is empty for a value that is not an object.
func members(value jsontext.Value) map[string]jsontext.Value {
	var all map[string]jsontext.Value
	if json.Unmarshal(value, &all) != nil {
		return nil
	}
	return all
}

// createPriceTables makes the tables of model prices and the view that estimates a cost where the
// runner reports none. They live as long as the connection.
func createPriceTables(db *database) error {
	return db.script(`
        CREATE TEMP TABLE model_prices (
            runner TEXT NOT NULL, model TEXT NOT NULL, input REAL NOT NULL, output REAL NOT NULL,
            cache_read REAL, cache_write REAL, PRIMARY KEY (runner, model)
        ) WITHOUT ROWID;
        CREATE TEMP VIEW display_usage AS
        SELECT u.*, CASE
            WHEN u.cost_usd > 0 OR (u.tokens_in = 0 AND u.tokens_out = 0) THEN u.cost_usd
            WHEN u.counter_reset OR u.tokens_in < u.cache_read + COALESCE(u.cache_write, 0) THEN NULL
            ELSE (
                CASE WHEN u.tokens_in = 0 THEN 0 ELSE
                    (u.tokens_in - u.cache_read - COALESCE(u.cache_write, 0)) * p.input
                    + CASE WHEN u.cache_read > 0 THEN u.cache_read * p.cache_read ELSE 0 END
                    + CASE WHEN u.cache_write > 0 THEN u.cache_write * p.cache_write ELSE 0 END
                END + u.tokens_out * p.output
            ) / 1000000.0
        END AS display_cost
        FROM usage u LEFT JOIN model_prices p
            ON u.runner = 'codex' AND p.runner = u.runner AND p.model = u.model;
    `)
}

func replacePrices(db *database, prices modelPrices) error {
	return db.transaction(func() error {
		for runner, models := range prices {
			if err := db.exec("DELETE FROM model_prices WHERE runner = ?1", text(runner)); err != nil {
				return err
			}
			for model, r := range models {
				err := db.exec("INSERT INTO model_prices VALUES (?1, ?2, ?3, ?4, ?5, ?6)", text(runner), text(model),
					double(*r.Input), double(*r.Output), optional(r.CacheRead, double), optional(r.CacheWrite, double))
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func outputPrices(db *database) (map[RunnerModel]float64, error) {
	prices := make(map[RunnerModel]float64)
	err := db.query("SELECT runner, model, output FROM model_prices", func(r *row) bool {
		prices[RunnerModel{r.text(0), r.text(1)}] = r.double(2)
		return true
	})
	return prices, err
}
