package store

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
