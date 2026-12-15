//! What a tool result handed the model, and what the CLI held back from it
//! (tool output spec, section 3). The shapes were read from CLI 2.1.332's
//! transcripts and code; the spec cites them.

use std::collections::VecDeque;

use calin_proto::{EventBody, OutputBound, OutputBoundKind, SizeUnit};
use serde_json::Value;

/// How many saved outputs an agent can read back and still be recognised.
const SAVED_KEPT: usize = 64;

const MCP_TOO_LARGE: &str = "Error: result (";
const MCP_SAVED_TO: &str = "exceeds maximum allowed tokens. Output has been saved to ";
const READ_TOO_LARGE: &str = "File content (";
const READ_REFUSED: &str = " tokens) exceeds maximum allowed tokens";

/// The files this agent's CLI saved whole outputs to, newest last.
#[derive(Debug, Default)]
pub(crate) struct SavedOutputs {
    by_path: VecDeque<(String, String)>,
}

impl SavedOutputs {
    /// Measures the result of the call `item_id` and remembers where its
    /// whole output went, if the CLI saved it.
    pub(crate) fn measure(
        &mut self,
        item_id: &str,
        tool: &str,
        input: &Value,
        content: &Value,
        tool_use_result: &Value,
    ) -> EventBody {
        let reads_back = self.read_back(input);
        let held = held_back(tool, &text_of(content), tool_use_result);
        if let Some(Held {
            path: Some(path), ..
        }) = &held
        {
            if self.by_path.len() == SAVED_KEPT {
                self.by_path.pop_front();
            }
            self.by_path.push_back((path.clone(), item_id.to_owned()));
        }
        EventBody::ToolOutputMeasured {
            item_id: item_id.to_owned(),
            tool: tool.to_owned(),
            model_bytes: text_bytes(content),
            bound: held.map(|held| held.bound),
            reads_back,
        }
    }

    /// The newest saved output that a string of `input` names.
    fn read_back(&self, input: &Value) -> Option<String> {
        let mut strings = Vec::new();
        strings_in(input, &mut strings);
        self.by_path
            .iter()
            .rev()
            .find(|(path, _)| strings.iter().any(|text| text.contains(path.as_str())))
            .map(|(_, item_id)| item_id.clone())
    }
}

struct Held {
    bound: OutputBound,
    path: Option<String>,
}

/// What the CLI kept from the model: Bash's `persistedOutputPath` and
/// `persistedOutputSize` (bytes), an MCP result saved for being too large
/// (characters), or a Read refused for the same reason (tokens).
fn held_back(tool: &str, text: &str, tool_use_result: &Value) -> Option<Held> {
    if let Some(held) = persisted(tool_use_result) {
        return Some(held);
    }
    if tool.starts_with("mcp__") {
        return mcp_saved(text);
    }
    if tool == "Read" {
        return read_refused(text);
    }
    None
}

fn persisted(tool_use_result: &Value) -> Option<Held> {
    let path = tool_use_result
        .get("persistedOutputPath")
        .and_then(Value::as_str)
        .filter(|path| !path.is_empty())?;
    let full = tool_use_result
        .get("persistedOutputSize")
        .and_then(Value::as_u64)?;
    Some(Held {
        bound: OutputBound {
            kind: OutputBoundKind::Saved,
            full,
            unit: SizeUnit::Bytes,
        },
        path: Some(path.to_owned()),
    })
}

/// `Error: result (77,637 characters across 1,970 lines) exceeds maximum
/// allowed tokens. Output has been saved to <path>.`
fn mcp_saved(text: &str) -> Option<Held> {
    let after = &text[text.find(MCP_TOO_LARGE)? + MCP_TOO_LARGE.len()..];
    let full = number(after.split(" characters").next()?)?;
    let saved = &after[after.find(MCP_SAVED_TO)? + MCP_SAVED_TO.len()..];
    let line = saved.lines().next().unwrap_or_default();
    let path = line.strip_suffix('.').unwrap_or(line);
    Some(Held {
        bound: OutputBound {
            kind: OutputBoundKind::Saved,
            full,
            unit: SizeUnit::Chars,
        },
        path: Some(path.to_owned()).filter(|path| !path.is_empty()),
    })
}

/// `File content (31234 tokens) exceeds maximum allowed tokens (25000). …`
fn read_refused(text: &str) -> Option<Held> {
    let after = &text[text.find(READ_TOO_LARGE)? + READ_TOO_LARGE.len()..];
    let full = number(&after[..after.find(READ_REFUSED)?])?;
    Some(Held {
        bound: OutputBound {
            kind: OutputBoundKind::Refused,
            full,
            unit: SizeUnit::Tokens,
        },
        path: None,
    })
}

/// `77,637` or `31234`.
fn number(text: &str) -> Option<u64> {
    let digits: String = text.trim().chars().filter(|c| *c != ',').collect();
    digits.parse().ok()
}

/// The text pieces of a `tool_result`'s content: a string, or the strings and
/// `text` blocks of a list. Images are not text and are left out.
fn texts(content: &Value) -> Vec<&str> {
    match content {
        Value::String(text) => vec![text],
        Value::Array(blocks) => blocks
            .iter()
            .filter_map(|block| match block {
                Value::String(text) => Some(text.as_str()),
                _ if block.get("type").and_then(Value::as_str) == Some("text") => {
                    block.get("text").and_then(Value::as_str)
                }
                _ => None,
            })
            .collect(),
        _ => Vec::new(),
    }
}

fn text_of(content: &Value) -> String {
    texts(content).concat()
}

fn text_bytes(content: &Value) -> u64 {
    texts(content).iter().map(|text| text.len() as u64).sum()
}

fn strings_in<'a>(value: &'a Value, out: &mut Vec<&'a str>) {
    match value {
        Value::String(text) => out.push(text),
        Value::Array(items) => items.iter().for_each(|item| strings_in(item, out)),
        Value::Object(fields) => fields.values().for_each(|field| strings_in(field, out)),
        _ => {}
    }
}

#[cfg(test)]
mod tests {
    use serde_json::json;

    use super::*;

    fn measured(tool: &str, content: Value, result: Value) -> EventBody {
        SavedOutputs::default().measure("t1", tool, &json!({}), &content, &result)
    }

    fn bound(body: &EventBody) -> Option<OutputBound> {
        match body {
            EventBody::ToolOutputMeasured { bound, .. } => bound.clone(),
            other => panic!("not a measure: {other:?}"),
        }
    }

    fn model_bytes(body: &EventBody) -> u64 {
        match body {
            EventBody::ToolOutputMeasured { model_bytes, .. } => *model_bytes,
            other => panic!("not a measure: {other:?}"),
        }
    }

    #[test]
    fn an_mcp_result_too_large_was_saved_and_its_size_is_in_characters() {
        let text = "Error: result (77,637 characters across 1,970 lines) exceeds maximum allowed \
                    tokens. Output has been saved to /h/.claude/projects/p/s/tool-results/mcp-x-1.txt.\n\
                    Format: Plain text\nUse offset and limit parameters to read specific portions.";
        let body = measured("mcp__gcp__list_log_entries", json!(text), json!(text));
        assert_eq!(
            bound(&body),
            Some(OutputBound {
                kind: OutputBoundKind::Saved,
                full: 77_637,
                unit: SizeUnit::Chars,
            })
        );
        // The same words from a shell are output, not a notice of the CLI.
        assert_eq!(bound(&measured("Bash", json!(text), json!({}))), None);
    }

    #[test]
    fn a_read_too_large_was_refused_and_its_size_is_in_tokens() {
        let text = "<tool_use_error>File content (31234 tokens) exceeds maximum allowed tokens \
                    (25000). Use offset and limit parameters to read specific portions of the \
                    file, or search for specific content instead of reading the whole file.\
                    </tool_use_error>";
        assert_eq!(
            bound(&measured("Read", json!(text), Value::Null)),
            Some(OutputBound {
                kind: OutputBoundKind::Refused,
                full: 31_234,
                unit: SizeUnit::Tokens,
            })
        );
    }

    #[test]
    fn malformed_notices_hold_nothing_back() {
        for (tool, text, result) in [
            (
                "Read",
                "File content (many tokens) exceeds maximum allowed tokens",
                Value::Null,
            ),
            ("Read", "File content (12", Value::Null),
            ("mcp__a__b", "Error: result (", Value::Null),
            (
                "mcp__a__b",
                "Error: result (12 characters) but nothing was saved",
                Value::Null,
            ),
            (
                "Bash",
                "x",
                json!({ "persistedOutputPath": "", "persistedOutputSize": 9 }),
            ),
            (
                "Bash",
                "x",
                json!({ "persistedOutputPath": "/p", "persistedOutputSize": "9" }),
            ),
            ("Bash", "x", json!({ "persistedOutputPath": "/p" })),
            ("Bash", "x", json!("a string")),
        ] {
            assert_eq!(bound(&measured(tool, json!(text), result)), None, "{text}");
        }
    }

    #[test]
    fn model_bytes_count_utf8_text_and_leave_images_out() {
        let content = json!([
            { "type": "text", "text": "été" },
            { "type": "image", "source": { "type": "base64", "data": "AAAA" } },
            "✓",
            { "type": "tool_reference", "tool_name": "x" },
        ]);
        assert_eq!(model_bytes(&measured("Read", content, Value::Null)), 5 + 3);
        assert_eq!(model_bytes(&measured("Read", Value::Null, Value::Null)), 0);
        assert_eq!(model_bytes(&measured("Read", json!(""), Value::Null)), 0);
    }

    #[test]
    fn a_read_back_names_the_newest_call_that_saved_that_file_and_old_ones_are_forgotten() {
        let mut saved = SavedOutputs::default();
        let save = |saved: &mut SavedOutputs, id: &str, path: &str| {
            let result = json!({ "persistedOutputPath": path, "persistedOutputSize": 40_000 });
            saved.measure(id, "Bash", &json!({}), &json!("preview"), &result);
        };
        let reads = |saved: &SavedOutputs, input: Value| saved.read_back(&input);
        let path = "/h/.claude/projects/-w-ü/s/tool-results/b 1.txt";
        save(&mut saved, "first", path);
        save(&mut saved, "second", path);
        assert_eq!(
            reads(&saved, json!({ "file_path": path })).as_deref(),
            Some("second")
        );
        let grep = json!({ "command": format!("rg -n error '{path}' | head") });
        assert_eq!(reads(&saved, grep).as_deref(), Some("second"));
        assert_eq!(reads(&saved, json!({ "file_path": "/h/other.txt" })), None);

        for n in 0..SAVED_KEPT {
            save(&mut saved, &format!("call-{n}"), &format!("/t/{n}.txt"));
        }
        assert_eq!(reads(&saved, json!({ "file_path": path })), None);
        assert_eq!(
            reads(&saved, json!({ "file_path": "/t/0.txt" })).as_deref(),
            Some("call-0")
        );
    }
}
