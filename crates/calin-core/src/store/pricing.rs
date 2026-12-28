use std::collections::HashMap;

use rusqlite::{Connection, params};
use serde::Deserialize;

use crate::error::Result;

#[derive(Deserialize)]
pub(super) struct Rates {
    input: f64,
    output: f64,
    cache_read: Option<f64>,
    cache_write: Option<f64>,
}

const PROVIDERS: [(&str, &str); 2] = [
    (calin_agents::CODEX_RUNNER_ID, "openai"),
    (calin_agents::CLAUDE_RUNNER_ID, "anthropic"),
];

/// By runner id, then model id; a runner whose provider has no usable price is left out.
pub(super) type Prices = HashMap<&'static str, HashMap<String, Rates>>;
pub(crate) type OutputPrices = HashMap<(String, String), f64>;

pub(super) fn parse(bytes: &[u8]) -> Result<Prices> {
    let mut catalog: serde_json::Value = serde_json::from_slice(bytes)?;
    Ok(PROVIDERS
        .into_iter()
        .filter_map(|(runner, provider)| {
            let models = catalog.get_mut(provider)?.get_mut("models")?.take();
            let prices = usable(serde_json::from_value(models).ok()?);
            (!prices.is_empty()).then_some((runner, prices))
        })
        .collect())
}

fn usable(models: HashMap<String, serde_json::Value>) -> HashMap<String, Rates> {
    models
        .into_iter()
        .filter_map(|(id, mut model)| {
            let rates: Rates = serde_json::from_value(model.get_mut("cost")?.take()).ok()?;
            (rates.input > 0.0
                && rates.output > 0.0
                && rates.cache_read.is_none_or(|v| v >= 0.0)
                && rates.cache_write.is_none_or(|v| v >= 0.0))
            .then_some((id, rates))
        })
        .collect()
}

pub(super) fn init(db: &Connection) -> Result<()> {
    db.execute_batch("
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
    ")?;
    Ok(())
}

pub(super) fn replace(db: &mut Connection, prices: Prices) -> Result<()> {
    let tx = db.transaction()?;
    {
        let mut insert = tx.prepare("INSERT INTO model_prices VALUES (?1, ?2, ?3, ?4, ?5, ?6)")?;
        for (runner, models) in prices {
            tx.execute("DELETE FROM model_prices WHERE runner = ?1", [runner])?;
            for (model, rates) in models {
                insert.execute(params![
                    runner,
                    model,
                    rates.input,
                    rates.output,
                    rates.cache_read,
                    rates.cache_write
                ])?;
            }
        }
    }
    tx.commit()?;
    Ok(())
}

pub(super) fn output_prices(db: &Connection) -> Result<OutputPrices> {
    let mut select = db.prepare("SELECT runner, model, output FROM model_prices")?;
    let rows = select.query_map([], |row| Ok(((row.get(0)?, row.get(1)?), row.get(2)?)))?;
    Ok(rows.collect::<rusqlite::Result<_>>()?)
}
