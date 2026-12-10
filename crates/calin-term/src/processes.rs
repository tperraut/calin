//! The process table: listing it with `ps` where there is no `/proc` (macOS),
//! and walking it by parent links. Shared by the terminal's kill and the
//! server's memory reading; each caller parses its own columns.

use std::collections::{HashMap, HashSet};
use std::hash::Hash;
use std::io;
use std::process::Command;

/// What `ps -A -o <columns>` prints: one line per process. `columns` ends
/// each name with `=` so that no header is printed, as in `pid=,ppid=`.
pub fn ps(columns: &str) -> io::Result<String> {
    let output = Command::new("ps").args(["-A", "-o", columns]).output()?;
    if !output.status.success() {
        return Err(io::Error::other(format!(
            "ps exited with {}",
            output.status
        )));
    }
    Ok(String::from_utf8_lossy(&output.stdout).into_owned())
}

/// Every row below `root` through parent links (children, grandchildren and
/// so on), `root` itself excluded. `ids` gives a row's pid and its parent's.
/// A pid is visited once, so a table that loops still ends.
pub fn descendants<R, P>(table: &[R], root: P, ids: impl Fn(&R) -> (P, P)) -> Vec<&R>
where
    P: Copy + Eq + Hash,
{
    let mut children: HashMap<P, Vec<(P, &R)>> = HashMap::new();
    for row in table {
        let (pid, parent) = ids(row);
        children.entry(parent).or_default().push((pid, row));
    }
    let mut found = Vec::new();
    let mut seen = HashSet::from([root]);
    let mut queue = vec![root];
    while let Some(parent) = queue.pop() {
        for &(pid, row) in children.get(&parent).into_iter().flatten() {
            if seen.insert(pid) {
                found.push(row);
                queue.push(pid);
            }
        }
    }
    found
}

#[cfg(test)]
mod tests {
    use super::*;

    fn below(table: &[(u32, u32)], root: u32) -> Vec<u32> {
        let mut pids: Vec<u32> = descendants(table, root, |&(pid, parent)| (pid, parent))
            .into_iter()
            .map(|&(pid, _)| pid)
            .collect();
        pids.sort_unstable();
        pids
    }

    #[test]
    fn children_and_grandchildren_are_found_but_not_the_root() {
        // (pid, parent): 1 is init, 10 the root, 11 and 12 its children, 13 a
        // grandchild, 20 unrelated.
        let table = [(1, 0), (10, 1), (11, 10), (12, 10), (13, 11), (20, 1)];
        assert_eq!(below(&table, 10), [11, 12, 13]);
        assert_eq!(below(&table, 11), [13]);
        assert!(below(&table, 13).is_empty());
        assert!(below(&table, 99).is_empty());
    }

    #[test]
    fn a_table_that_loops_ends() {
        assert_eq!(below(&[(2, 3), (3, 2)], 2), [3]);
        assert!(below(&[(5, 5)], 5).is_empty());
    }

    #[test]
    fn a_pid_listed_twice_is_visited_once() {
        let table = [(10, 1), (11, 10), (11, 10), (12, 11)];
        assert_eq!(below(&table, 10), [11, 12]);
    }

    #[test]
    fn ps_lists_this_very_process() {
        let own = std::process::id();
        let text = ps("pid=,ppid=").expect("ps runs");
        assert!(text.lines().any(|line| {
            line.split_whitespace()
                .next()
                .and_then(|pid| pid.parse().ok())
                == Some(own)
        }));
    }
}
