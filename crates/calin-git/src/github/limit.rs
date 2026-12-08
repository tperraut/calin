//! What GitHub says of its request budget (`gh api rate_limit`, which costs nothing): how many
//! requests a window allows, how many are left and when it resets. `gh` spends the GraphQL
//! budget (5,000 points an hour) on `issue list`, `pr list` and `api graphql`.

use serde::Deserialize;

use super::{GitHub, parse};
use crate::error::Result;

/// One budget window of GitHub's.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct RateWindow {
    pub limit: u32,
    pub remaining: u32,
    /// When the window resets, in Unix milliseconds.
    pub resets_at_ms: i64,
}

/// The windows Calin spends: the GraphQL one (`gh` lists) and the REST one.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct RateLimit {
    pub graphql: Option<RateWindow>,
    pub core: Option<RateWindow>,
}

impl RateLimit {
    /// The window with the fewest requests left: the one to wait for.
    pub fn tightest(&self) -> Option<RateWindow> {
        [self.graphql, self.core]
            .into_iter()
            .flatten()
            .min_by_key(|window| window.remaining)
    }
}

impl GitHub {
    /// The budget GitHub reports now. Reading it does not spend any.
    pub fn rate_limit(&self) -> Result<RateLimit> {
        let out = self.gh_anywhere("api rate_limit", &["api", "rate_limit"])?;
        let raw: RawRateLimit = parse("api rate_limit", &out)?;
        Ok(RateLimit {
            graphql: raw.resources.graphql.map(RawWindow::into_window),
            core: raw.resources.core.map(RawWindow::into_window),
        })
    }
}

#[derive(Deserialize)]
struct RawRateLimit {
    resources: RawResources,
}

#[derive(Deserialize)]
struct RawResources {
    graphql: Option<RawWindow>,
    core: Option<RawWindow>,
}

#[derive(Deserialize)]
struct RawWindow {
    limit: u32,
    remaining: u32,
    /// Unix seconds.
    reset: i64,
}

impl RawWindow {
    fn into_window(self) -> RateWindow {
        RateWindow {
            limit: self.limit,
            remaining: self.remaining,
            resets_at_ms: self.reset.saturating_mul(1000),
        }
    }
}

#[cfg(test)]
mod tests;
