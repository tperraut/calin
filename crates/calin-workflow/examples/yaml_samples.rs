use std::io::{self, BufRead};

use calin_workflow::{Context, parse, start};
use serde_json::json;

fn main() -> Result<(), Box<dyn std::error::Error>> {
    for line in io::stdin().lock().lines() {
        let yaml: String = serde_json::from_str(&line?)?;
        let answer = match parse("test", &yaml) {
            Ok(w) => {
                let graph = w.graph();
                let (state, actions) = start(w, Context::default());
                json!({"state": state, "graph": graph, "actions": actions, "snapshot": state.snapshot()})
            }
            Err(p) => json!({"problems": p, "text": p.to_string()}),
        };
        println!("{answer}");
    }
    Ok(())
}
