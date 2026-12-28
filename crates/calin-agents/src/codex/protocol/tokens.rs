//! What an agent's threads spent, as one total that goes on over restarts.

use std::collections::{HashMap, HashSet};

use calin_proto::EventBody;
use serde_json::Value;

use crate::runner::TokenTotals;

impl TokenTotals {
    fn of(usage: &Value) -> Self {
        Self {
            input: usage["inputTokens"].as_u64().unwrap_or(0),
            output: usage["outputTokens"].as_u64().unwrap_or(0),
            cache_read: usage["cachedInputTokens"].as_u64(),
            cache_write: usage["cacheWriteInputTokens"].as_u64(),
        }
    }

    fn since(self, base: Self) -> Self {
        let cache = |now: Option<u64>, base: Option<u64>| {
            now.map(|now| now.saturating_sub(base.unwrap_or(0)))
        };
        Self {
            input: self.input.saturating_sub(base.input),
            output: self.output.saturating_sub(base.output),
            cache_read: cache(self.cache_read, base.cache_read),
            cache_write: cache(self.cache_write, base.cache_write),
        }
    }

    fn plus(self, other: Self) -> Self {
        let cache = |a: Option<u64>, b: Option<u64>| a.zip(b).map(|(a, b)| a + b);
        Self {
            input: self.input + other.input,
            output: self.output + other.output,
            cache_read: cache(self.cache_read, other.cache_read),
            cache_write: cache(self.cache_write, other.cache_write),
        }
    }
}

#[derive(Debug)]
struct Meter {
    /// What the thread had spent before this process.
    base: TokenTotals,
    now: TokenTotals,
}

#[derive(Debug)]
pub(super) struct TokenMeter {
    /// What the agent reported before this process.
    reported: TokenTotals,
    threads: HashMap<String, Meter>,
    turns: HashSet<String>,
}

impl TokenMeter {
    pub(super) fn new(reported: TokenTotals) -> Self {
        Self {
            reported: TokenTotals {
                // A log from before Codex said it: what follows still counts.
                cache_read: reported.cache_read.or(Some(0)),
                cache_write: reported.cache_write.or(Some(0)),
                ..reported
            },
            threads: HashMap::new(),
            turns: HashSet::new(),
        }
    }

    /// A turn this process runs, on any thread.
    pub(super) fn turn_started(&mut self, turn: &str) {
        self.turns.insert(turn.to_owned());
    }

    /// Takes a `thread/tokenUsage/updated` and gives the agent's new total.
    ///
    /// A thread's `total` covers its whole life, and a resumed one repeats
    /// it under the id of its last turn before anything runs (recorded in
    /// `resume-subagent`). That part was reported by the process before.
    pub(super) fn reading(&mut self, params: &Value) -> EventBody {
        let thread = params["threadId"].as_str().unwrap_or_default();
        let usage = &params["tokenUsage"];
        let now = TokenTotals::of(&usage["total"]);
        let earlier_turn = params["turnId"]
            .as_str()
            .is_some_and(|turn| !self.turns.contains(turn));
        let first = || Meter {
            base: if earlier_turn {
                now
            } else if usage["last"].is_object() {
                now.since(TokenTotals::of(&usage["last"]))
            } else {
                TokenTotals::default()
            },
            now,
        };
        self.threads
            .entry(thread.to_owned())
            .or_insert_with(first)
            .now = now;
        let total = self
            .threads
            .values()
            .map(|meter| meter.now.since(meter.base))
            .fold(self.reported, TokenTotals::plus);
        EventBody::Usage {
            // A ChatGPT plan has no price per call; Codex reports none.
            cost_usd: 0.0,
            cache_read: total.cache_read,
            cache_write: total.cache_write,
            tokens_in: total.input,
            tokens_out: total.output,
        }
    }
}
