use std::time::Duration;

use anyhow::{Result, ensure};
use calin_core::Store;
use calin_install::SystemProbes;

const CATALOG: &str = "https://models.dev/api.json";
const MAX_BYTES: usize = 16 * 1024 * 1024;

pub(super) async fn refresh(store: Store) {
    loop {
        let delay = match load(&store).await {
            Ok(()) => Duration::from_hours(24),
            Err(error) => {
                tracing::warn!(%error, "could not refresh Codex token prices");
                Duration::from_mins(15)
            }
        };
        tokio::time::sleep(delay).await;
    }
}

async fn load(store: &Store) -> Result<()> {
    let response = SystemProbes::new()?.get_limited(CATALOG, MAX_BYTES).await?;
    ensure!(
        response.status == 200,
        "models.dev returned HTTP {}",
        response.status
    );
    store.set_model_prices(response.body).await?;
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use calin_core::Home;

    #[tokio::test]
    #[ignore = "requires network access to models.dev"]
    async fn live_catalog_supplies_openai_prices() {
        let dir = tempfile::tempdir().unwrap();
        let store = Store::open(Home::new(dir.path())).await.unwrap();
        load(&store).await.unwrap();
        store.close().await;
    }
}
