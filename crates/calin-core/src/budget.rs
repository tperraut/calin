//! Session budgets (integrations spec, section 1): what a budget may hold,
//! and when the use of a tree reaches it.

use calin_proto::{Budget, SessionUsage};

use crate::error::{Error, Result};

/// The share of a budget at which the transcript says it is nearly spent.
pub(crate) const NOTICE_AT: f64 = 0.8;

/// `wanted` as it is kept: a cost is finite and not negative; none is `None`.
pub(crate) fn validated(wanted: Budget) -> Result<Option<Budget>> {
    if let Some(cost) = wanted.cost_usd
        && !(cost.is_finite() && cost >= 0.0)
    {
        return Err(Error::Invalid(format!(
            "a budget's cost must be a number of dollars, 0 or more; it is {cost}"
        )));
    }
    Ok((!wanted.is_none()).then_some(wanted))
}

/// How much of `budget` the tree used: 0 for no budget.
pub(crate) fn share(budget: Option<&Budget>, used: SessionUsage) -> f64 {
    budget.map_or(0.0, |budget| budget.share(used.cost_usd, used.tokens))
}

/// "1.2M of 1M tokens", "$2.10 of $2.00", both when both are capped.
pub(crate) fn said(budget: &Budget, used: SessionUsage) -> String {
    let tokens = budget
        .tokens
        .map(|cap| format!("{} of {} tokens", count(used.tokens), count(cap)));
    let cost = budget
        .cost_usd
        .map(|cap| format!("${:.2} of ${cap:.2}", used.cost_usd));
    [tokens, cost]
        .into_iter()
        .flatten()
        .collect::<Vec<_>>()
        .join(", ")
}

/// 1234 → "1.2k", 2_500_000 → "2.5M".
fn count(n: u64) -> String {
    match n {
        0..1_000 => n.to_string(),
        1_000..1_000_000 => format!("{:.1}k", n as f64 / 1e3),
        _ => format!("{:.1}M", n as f64 / 1e6),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn budget(tokens: Option<u64>, cost_usd: Option<f64>) -> Budget {
        Budget { tokens, cost_usd }
    }

    #[test]
    fn a_budget_is_kept_when_it_caps_something_sane() {
        assert_eq!(validated(budget(None, None)).unwrap(), None);
        assert_eq!(
            validated(budget(Some(5), None)).unwrap(),
            Some(budget(Some(5), None))
        );
        for bad in [-1.0, f64::NAN, f64::INFINITY] {
            assert!(matches!(
                validated(budget(None, Some(bad))),
                Err(Error::Invalid(_))
            ));
        }
    }

    #[test]
    fn use_is_said_against_each_cap() {
        let used = SessionUsage {
            cost_usd: 2.1,
            tokens: 1_234_567,
        };
        assert_eq!(
            said(&budget(Some(1_000_000), Some(2.0)), used),
            "1.2M of 1.0M tokens, $2.10 of $2.00"
        );
        assert_eq!(said(&budget(Some(900), None), used), "1.2M of 900 tokens");
        assert_eq!(share(None, used), 0.0);
        assert!(share(Some(&budget(None, Some(2.0))), used) > 1.0);
        assert_eq!(count(1_500), "1.5k");
    }
}
