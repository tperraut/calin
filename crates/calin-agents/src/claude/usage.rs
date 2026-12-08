//! The CLI's answer to `get_usage`: the plan's windows with no agent running
//! (integrations spec, section 1). Recorded from CLI 2.1.333
//! (`fixtures/claude-probes/2.1.333/usage`). Every field is optional on the
//! wire, so an odd window is skipped rather than the whole answer.

use calin_proto::LimitWindow;
use serde_json::Value;

/// The id of the request, to tell its answer from the lines around it.
pub(crate) const REQUEST_ID: &str = "calin-usage";

/// The windows of the `response` object of a successful answer. `Err` when
/// the CLI has no limits to report (signed out, or on an API key) or none of
/// its windows says anything: that is a failure to report, not an empty report.
pub(crate) fn windows(response: &Value) -> Result<Vec<LimitWindow>, String> {
    if response.get("rate_limits_available") == Some(&Value::Bool(false)) {
        return Err("the CLI has no plan limits to report (signed out, or on an API key)".into());
    }
    let windows: Vec<LimitWindow> = response
        .get("rate_limits")
        .and_then(Value::as_object)
        .into_iter()
        .flatten()
        // The other keys (spend, extra usage, ...) are not windows of the plan.
        .filter(|(name, _)| name.starts_with("five_hour") || name.starts_with("seven_day"))
        .filter_map(|(name, window)| window_of(name, window))
        .collect();
    match windows.is_empty() {
        true => Err("the CLI's answer holds no plan limit window".into()),
        false => Ok(windows),
    }
}

/// One window. A window that gives no figure and is not locked says nothing
/// worth showing. It refuses when the CLI says it is locked or when it is
/// used up (⚠️ the CLI's `locked_reason` was never observed set: a window at
/// 100% must refuse even if it stays null).
fn window_of(name: &str, window: &Value) -> Option<LimitWindow> {
    if !window.is_object() {
        return None;
    }
    let locked = window.get("locked_reason").is_some_and(is_set);
    let percent = ["utilization_precise", "utilization"]
        .into_iter()
        .find_map(|key| window.get(key)?.as_f64())
        .filter(|percent| percent.is_finite());
    let used = match percent {
        Some(percent) => (percent / 100.0).clamp(0.0, 1.0),
        None if locked => 1.0,
        None => return None,
    };
    Some(LimitWindow {
        name: name.to_owned(),
        used,
        resets_at: window
            .get("resets_at")
            .and_then(Value::as_str)
            .and_then(|date| date.parse::<jiff::Timestamp>().ok())
            .map(jiff::Timestamp::as_millisecond),
        refused: locked || used >= 1.0,
    })
}

/// Whether a `locked_reason` says something: `null`, an empty text and `false` do not.
fn is_set(reason: &Value) -> bool {
    match reason {
        Value::Null => false,
        Value::String(text) => !text.trim().is_empty(),
        Value::Bool(set) => *set,
        _ => true,
    }
}

#[cfg(test)]
mod tests {
    use serde_json::json;

    use super::*;

    fn window(percent: f64, date: &str) -> Value {
        json!({ "utilization": percent.round(), "utilization_precise": percent, "resets_at": date,
                "limit_dollars": null, "locked_reason": null })
    }

    #[test]
    fn the_five_hour_and_seven_day_windows_are_read_by_the_names_of_the_rate_limit_event() {
        let found = windows(&json!({
            "rate_limits_available": true,
            "rate_limits": {
                "five_hour": window(56.5, "2026-12-08T11:59:59.773834+00:00"),
                "seven_day": window(66.7, "2026-12-11T17:59:59+00:00"),
                "seven_day_opus": null,
                "spend": { "utilization": 5 },
                "limits": [{ "kind": "session", "percent": 57 }],
            },
        }))
        .unwrap();
        let names: Vec<_> = found.iter().map(|w| w.name.as_str()).collect();
        assert_eq!(names, ["five_hour", "seven_day"]);
        assert!((found[0].used - 0.565).abs() < 1e-9);
        assert_eq!(found[0].resets_at, Some(1_796_731_199_773));
        assert!(found.iter().all(|w| !w.refused));
    }

    #[test]
    fn a_missing_precise_figure_falls_back_to_the_rounded_one_and_the_figure_is_clamped() {
        let found = windows(&json!({ "rate_limits": {
            "five_hour": { "utilization": 57 },
            "seven_day": { "utilization_precise": 140.0 },
            "seven_day_sonnet": { "utilization": -3 },
        } }))
        .unwrap();
        let used: Vec<_> = found.iter().map(|w| (w.used, w.refused)).collect();
        assert_eq!(used, [(0.57, false), (1.0, true), (0.0, false)]);
        assert!(found.iter().all(|w| w.resets_at.is_none()));
    }

    #[test]
    fn a_locked_window_refuses_even_without_a_figure() {
        let found = windows(&json!({ "rate_limits": {
            "five_hour": { "utilization": 40, "locked_reason": "session_limit" },
            "seven_day": { "locked_reason": "weekly_limit" },
            "seven_day_opus": { "locked_reason": null },
            "seven_day_sonnet": { "locked_reason": "" },
        } }))
        .unwrap();
        let state: Vec<_> = found.iter().map(|w| (w.used, w.refused)).collect();
        assert_eq!(state, [(0.4, true), (1.0, true)]);
    }

    #[test]
    fn a_bad_date_only_loses_the_reset_time() {
        let found = windows(&json!({ "rate_limits": { "five_hour": window(10.0, "tomorrow") } }));
        assert_eq!(found.unwrap()[0].resets_at, None);
    }

    #[test]
    fn a_cli_without_limits_or_with_nothing_to_show_is_a_failure_to_report() {
        let signed_out = json!({ "rate_limits_available": false, "rate_limits": null });
        assert!(windows(&signed_out).unwrap_err().contains("no plan limits"));
        for odd in [
            json!({}),
            json!({ "rate_limits": null }),
            json!({ "rate_limits": [] }),
            json!({ "rate_limits": { "five_hour": null, "seven_day": "x" } }),
            json!({ "rate_limits": { "five_hour": {} } }),
        ] {
            assert!(windows(&odd).is_err(), "{odd}");
        }
    }
}
