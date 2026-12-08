use serde_json::json;

use super::super::tests::Fake;

#[test]
fn the_budget_is_read_with_the_free_rate_limit_call() {
    let fake = Fake::new();
    fake.set(
        "out-api-rate_limit",
        json!({"resources": {
            "core": {"limit": 5000, "used": 10, "remaining": 4990, "reset": 1_800_000_000},
            "graphql": {"limit": 5000, "used": 4999, "remaining": 1, "reset": 1_800_003_600},
            "search": {"limit": 30, "used": 0, "remaining": 30, "reset": 1_800_000_060}
        }, "rate": {}})
        .to_string(),
    );
    let read = fake.github().rate_limit().unwrap();
    assert_eq!(fake.args("api-rate_limit"), ["api", "rate_limit"]);
    let graphql = read.graphql.unwrap();
    assert_eq!(
        (graphql.limit, graphql.remaining, graphql.resets_at_ms),
        (5000, 1, 1_800_003_600_000)
    );
    assert_eq!(read.core.unwrap().remaining, 4990);
    assert_eq!(read.tightest(), read.graphql);
}

#[test]
fn a_missing_window_is_none_and_an_unreadable_answer_is_an_error() {
    let fake = Fake::new();
    fake.set(
        "out-api-rate_limit",
        json!({"resources": {"core": {"limit": 60, "remaining": 59, "reset": 1}}}).to_string(),
    );
    let read = fake.github().rate_limit().unwrap();
    assert_eq!(read.graphql, None);
    assert_eq!(read.tightest(), read.core);
    fake.set("out-api-rate_limit", "not json");
    assert!(fake.github().rate_limit().is_err());
    fake.set("out-api-rate_limit", "");
    fake.set("code-api-rate_limit", "1");
    fake.set("err-api-rate_limit", "gh: no network");
    assert!(fake.github().rate_limit().is_err());
}
