//! The CLI's answer to `get_context_usage`: how full the context window is and
//! what fills it. Recorded from CLI 2.1.333 (`fixtures/claude/2.1.333/context-usage`).
//! Every field is optional on the wire, so a missing or odd one skips its row
//! rather than the whole answer.

use std::collections::BTreeMap;

use calin_proto::{ContextCategory, ContextDetail, ContextKind, EventBody};
use serde_json::Value;

/// Prefix of the request ids written here, so that an answer is told from the
/// answers to the interrupt and permission requests.
pub(super) const REQUEST_PREFIX: &str = "calin-context-";

/// The event for the `response` object of a successful answer; `None` when it
/// lacks the two totals.
pub(super) fn usage(response: &Value) -> Option<EventBody> {
    let used_tokens = tokens(response.get("totalTokens"))?;
    let max_tokens = tokens(response.get("maxTokens"))?;
    let categories = rows(response.get("categories"))
        .filter_map(|row| {
            Some(ContextCategory {
                id: text(row, "id")?.to_owned(),
                name: text(row, "name").or(text(row, "id"))?.to_owned(),
                tokens: tokens(row.get("tokens"))?,
                kind: match text(row, "kind") {
                    Some("deferred") => ContextKind::Deferred,
                    Some("buffer") => ContextKind::Buffer,
                    Some("free") => ContextKind::Free,
                    _ => ContextKind::Used,
                },
            })
        })
        .collect();
    let mut details = message_details(response.get("messageBreakdown"));
    details.extend(memory_details(response.get("memoryFiles")));
    Some(EventBody::ContextUsage {
        used_tokens,
        max_tokens,
        categories,
        details,
        estimated: false,
    })
}

/// What the messages are made of: each tool's calls and results together, then
/// the user's and the agent's own words and the attachments.
fn message_details(breakdown: Option<&Value>) -> Vec<ContextDetail> {
    let Some(breakdown) = breakdown else {
        return Vec::new();
    };
    let mut tools: Vec<(String, u64)> = rows(breakdown.get("toolCallsByType"))
        .filter_map(|row| {
            let total = tokens(row.get("callTokens"))? + tokens(row.get("resultTokens"))?;
            Some((text(row, "name")?.to_owned(), total))
        })
        .collect();
    tools.sort_by(|a, b| b.1.cmp(&a.1).then_with(|| a.0.cmp(&b.0)));
    let words = [
        ("userMessageTokens", "Your messages"),
        ("assistantMessageTokens", "Agent's messages"),
        ("attachmentTokens", "Attachments"),
    ]
    .into_iter()
    .filter_map(|(key, name)| Some((name.to_owned(), tokens(breakdown.get(key))?)));
    tools
        .into_iter()
        .chain(words)
        .filter(|(_, tokens)| *tokens > 0)
        .map(|(name, tokens)| ContextDetail {
            category: "messages".into(),
            name,
            tokens,
        })
        .collect()
}

/// The memory files added up by their type (user, project, ...). File names
/// stay out: they carry the user's home directory.
fn memory_details(files: Option<&Value>) -> Vec<ContextDetail> {
    let mut by_type: BTreeMap<&str, u64> = BTreeMap::new();
    for file in rows(files) {
        if let (Some(kind), Some(size)) = (text(file, "type"), tokens(file.get("tokens"))) {
            *by_type.entry(kind).or_default() += size;
        }
    }
    by_type
        .into_iter()
        .map(|(name, tokens)| ContextDetail {
            category: "memory_files".into(),
            name: name.to_owned(),
            tokens,
        })
        .collect()
}

fn rows(value: Option<&Value>) -> impl Iterator<Item = &Value> {
    value.and_then(Value::as_array).into_iter().flatten()
}

fn text<'a>(row: &'a Value, key: &str) -> Option<&'a str> {
    row.get(key).and_then(Value::as_str)
}

fn tokens(value: Option<&Value>) -> Option<u64> {
    value.and_then(Value::as_u64)
}

#[cfg(test)]
mod tests {
    use serde_json::json;

    use super::*;

    #[test]
    fn reads_the_totals_the_categories_and_the_details() {
        let event = usage(&json!({
            "totalTokens": 300,
            "maxTokens": 1000,
            "categories": [
                { "id": "system_prompt", "name": "System prompt", "tokens": 100, "kind": "used" },
                { "id": "autocompact_buffer", "name": "Buffer", "tokens": 50, "kind": "buffer" },
                { "id": "free_space", "name": "Free space", "tokens": 650, "kind": "free" },
                { "id": "mcp_tools_deferred", "tokens": 9, "kind": "deferred" },
                { "id": "new_thing", "name": "New thing", "tokens": 7, "kind": "from the future" },
                { "name": "no id", "tokens": 1 },
            ],
            "messageBreakdown": {
                "userMessageTokens": 5,
                "assistantMessageTokens": 0,
                "attachmentTokens": 20,
                "toolCallsByType": [
                    { "name": "Read", "callTokens": 10, "resultTokens": 40 },
                    { "name": "Bash", "callTokens": 1, "resultTokens": 2 },
                ],
            },
            "memoryFiles": [
                { "type": "User", "tokens": 3, "path": "/home/someone/a.md" },
                { "type": "Project", "tokens": 4, "path": "/home/someone/b.md" },
                { "type": "User", "tokens": 5, "path": "/home/someone/c.md" },
            ],
        }))
        .unwrap();
        let EventBody::ContextUsage {
            used_tokens,
            max_tokens,
            categories,
            details,
            estimated,
        } = event
        else {
            panic!("not a context usage: {event:?}");
        };
        assert_eq!((used_tokens, max_tokens, estimated), (300, 1000, false));
        let kinds: Vec<_> = categories.iter().map(|c| (c.id.as_str(), c.kind)).collect();
        assert_eq!(
            kinds,
            [
                ("system_prompt", ContextKind::Used),
                ("autocompact_buffer", ContextKind::Buffer),
                ("free_space", ContextKind::Free),
                ("mcp_tools_deferred", ContextKind::Deferred),
                ("new_thing", ContextKind::Used),
            ]
        );
        assert_eq!(categories[3].name, "mcp_tools_deferred");
        let rows: Vec<_> = details
            .iter()
            .map(|d| (d.category.as_str(), d.name.as_str(), d.tokens))
            .collect();
        assert_eq!(
            rows,
            [
                ("messages", "Read", 50),
                ("messages", "Bash", 3),
                ("messages", "Your messages", 5),
                ("messages", "Attachments", 20),
                ("memory_files", "Project", 4),
                ("memory_files", "User", 8),
            ]
        );
        assert!(!format!("{details:?}").contains("/home"));
    }

    #[test]
    fn an_answer_without_its_totals_is_nothing() {
        assert_eq!(usage(&json!({ "categories": [] })), None);
        assert_eq!(usage(&json!({ "totalTokens": 1 })), None);
        assert_eq!(usage(&json!("garbage")), None);
        assert_eq!(usage(&json!({ "totalTokens": "1", "maxTokens": 2 })), None);
    }

    #[test]
    fn the_totals_alone_are_an_answer() {
        let event = usage(&json!({ "totalTokens": 1, "maxTokens": 2 })).unwrap();
        assert!(matches!(
            event,
            EventBody::ContextUsage { categories, details, .. }
                if categories.is_empty() && details.is_empty()
        ));
    }
}
