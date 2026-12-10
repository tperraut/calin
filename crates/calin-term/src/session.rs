//! Killing what a terminal's program left behind.
//!
//! The program is the leader of its own session, so "everything it started" is
//! every process still in that session. A shell with job control puts each job
//! in its own process group, so signalling the leader's group is not enough.

use std::collections::HashSet;
use std::thread;
use std::time::{Duration, Instant};

use rustix::process::{Pid, Signal, kill_process_group};

/// How long to keep re-signalling a session whose processes will not die.
const SWEEP_LIMIT: Duration = Duration::from_secs(1);
const SWEEP_PAUSE: Duration = Duration::from_millis(2);

/// Kills every process in the session led by `leader` and waits, within
/// [`SWEEP_LIMIT`], until they are gone.
///
/// The caller must not have reaped `leader` yet: while it is a zombie its pid,
/// and so the session id, cannot be reused by an unrelated process.
pub(crate) fn kill_all(leader: Pid) {
    let deadline = Instant::now() + SWEEP_LIMIT;
    loop {
        let members = members(leader);
        for group in members.groups {
            // A group that vanished in the meantime is fine.
            let _ = kill_process_group(group, Signal::KILL);
        }
        // Scan again after signalling: a process may have forked into a new
        // group between the scan and the signal.
        if !members.alive || Instant::now() >= deadline {
            return;
        }
        thread::sleep(SWEEP_PAUSE);
    }
}

struct Members {
    groups: HashSet<Pid>,
    /// Whether any member has yet to exit.
    alive: bool,
}

#[cfg(target_os = "linux")]
fn members(leader: Pid) -> Members {
    let mut members = Members {
        groups: HashSet::new(),
        alive: false,
    };
    let Ok(entries) = std::fs::read_dir("/proc") else {
        members.groups.insert(leader);
        return members;
    };
    for entry in entries.flatten() {
        let name = entry.file_name();
        if !name.as_encoded_bytes().iter().all(u8::is_ascii_digit) {
            continue;
        }
        // The process can exit between the listing and the read.
        let Ok(stat) = std::fs::read(entry.path().join("stat")) else {
            continue;
        };
        let Some(stat) = parse_stat(&String::from_utf8_lossy(&stat)) else {
            continue;
        };
        if stat.session == leader.as_raw_nonzero().get() {
            if let Some(group) = Pid::from_raw(stat.group) {
                members.groups.insert(group);
            }
            members.alive |= !stat.zombie;
        }
    }
    members
}

/// Without `/proc` there is no cheap way to list a session, and once the
/// leader has exited its children belong to launchd: only the leader's own
/// group is left to signal. [`kill_tree`] reaches the rest beforehand.
#[cfg(not(target_os = "linux"))]
fn members(leader: Pid) -> Members {
    Members {
        groups: HashSet::from([leader]),
        alive: false,
    }
}

/// Kills every process group below the still running `leader`, then the
/// leader's own group, for systems where a session cannot be listed (macOS
/// shows no session ids). The walk follows parents, so a process that left
/// the tree (one whose parent exited, now launchd's) escapes. So do the jobs
/// in other groups of a program that exits by itself: macOS hands them to
/// launchd as the program exits, before [`kill_all`] runs.
///
/// The caller must keep `leader` from being reaped meanwhile, so that its
/// pid, and with it the tree, stays its own.
#[cfg(not(target_os = "linux"))]
pub(crate) fn kill_tree(leader: Pid) {
    let deadline = Instant::now() + SWEEP_LIMIT;
    // Stopped, the leader's group neither starts more nor reacts to its jobs'
    // deaths: a shell would otherwise exit on its own, with a code.
    let _ = kill_process_group(leader, Signal::STOP);
    // Without `ps` nothing below is reachable: the leader's group still dies.
    while let Ok(table) = ps_table() {
        let jobs = jobs_below(&table, leader.as_raw_nonzero().get());
        for group in jobs.groups {
            let _ = kill_process_group(group, Signal::KILL);
        }
        // Scan again after signalling, like `kill_all`; the leader dies last
        // so that what it started stays findable through it.
        if !jobs.alive || Instant::now() >= deadline {
            break;
        }
        thread::sleep(SWEEP_PAUSE);
    }
    let _ = kill_process_group(leader, Signal::KILL);
}

/// One line of `ps -A -o pid=,ppid=,pgid=,stat=`.
#[cfg_attr(target_os = "linux", allow(dead_code))]
#[derive(Debug, PartialEq)]
pub(crate) struct Row {
    pid: i32,
    parent: i32,
    group: i32,
    zombie: bool,
}

#[cfg(not(target_os = "linux"))]
fn ps_table() -> std::io::Result<Vec<Row>> {
    let output = std::process::Command::new("ps")
        .args(["-A", "-o", "pid=,ppid=,pgid=,stat="])
        .output()?;
    if !output.status.success() {
        return Err(std::io::Error::other(format!(
            "ps exited with {}",
            output.status
        )));
    }
    Ok(parse_ps(&String::from_utf8_lossy(&output.stdout)))
}

/// What `ps -A -o pid=,ppid=,pgid=,stat=` prints. A line that does not
/// parse is skipped.
#[cfg_attr(target_os = "linux", allow(dead_code))]
fn parse_ps(text: &str) -> Vec<Row> {
    text.lines()
        .filter_map(|line| {
            let mut fields = line.split_whitespace();
            Some(Row {
                pid: fields.next()?.parse().ok()?,
                parent: fields.next()?.parse().ok()?,
                group: fields.next()?.parse().ok()?,
                zombie: fields.next()?.starts_with('Z'),
            })
        })
        .collect()
}

/// The process groups of every descendant of `leader` other than its own
/// group, and whether one of those descendants has yet to exit.
#[cfg_attr(target_os = "linux", allow(dead_code))]
fn jobs_below(table: &[Row], leader: i32) -> Members {
    let mut jobs = Members {
        groups: HashSet::new(),
        alive: false,
    };
    // A pid is visited once, so a table that loops cannot loop this.
    let mut seen = HashSet::from([leader]);
    let mut queue = vec![leader];
    while let Some(parent) = queue.pop() {
        for row in table.iter().filter(|row| row.parent == parent) {
            if !seen.insert(row.pid) {
                continue;
            }
            queue.push(row.pid);
            if row.group != leader
                && let Some(group) = Pid::from_raw(row.group)
            {
                jobs.groups.insert(group);
                jobs.alive |= !row.zombie;
            }
        }
    }
    jobs
}

#[cfg_attr(not(target_os = "linux"), allow(dead_code))]
#[derive(Debug, PartialEq)]
pub(crate) struct Stat {
    pub(crate) zombie: bool,
    pub(crate) group: i32,
    pub(crate) session: i32,
}

/// Parses `/proc/<pid>/stat`: `pid (comm) state ppid pgrp session ...`.
#[cfg_attr(not(target_os = "linux"), allow(dead_code))]
pub(crate) fn parse_stat(stat: &str) -> Option<Stat> {
    // `comm` can itself contain spaces and parentheses; the fields start after
    // the last closing one.
    let mut fields = stat[stat.rfind(')')? + 1..].split_ascii_whitespace();
    let state = fields.next()?;
    let _parent = fields.next()?;
    let group = fields.next()?.parse().ok()?;
    let session = fields.next()?.parse().ok()?;
    Some(Stat {
        // `X` is the instant between zombie and gone.
        zombie: matches!(state, "Z" | "X"),
        group,
        session,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_a_stat_line_with_an_awkward_command_name() {
        let stat = parse_stat("4242 (a b) c)) S 1 4200 4100 34816 4242 0 0").expect("parses");
        assert_eq!(
            stat,
            Stat {
                zombie: false,
                group: 4200,
                session: 4100
            }
        );
        let stat = parse_stat("7 (sh) Z 1 7 7 0 -1").expect("parses");
        assert!(stat.zombie);
        assert_eq!(parse_stat("garbage"), None);
    }

    #[test]
    fn jobs_below_the_leader_are_found_through_parents() {
        // 100 leads; 101 is in its group, 102 and 103 are jobs, 104 is a
        // job's child, 105 is a zombie job, 200 is unrelated and 300 loops.
        let table = parse_ps(
            "  100     1   100 Ss\n\
             101   100   100 S+\n\
             102   100   102 S\n\
             103   101   103 R\n\
             104   102   102 S\n\
             105   100   105 Z\n\
             200     1   200 S\n\
             garbage line\n\
             300   300   300 S\n",
        );
        assert_eq!(table.len(), 8);
        let jobs = jobs_below(&table, 100);
        let groups = |raw: &[i32]| -> HashSet<Pid> {
            raw.iter()
                .filter_map(|&group| Pid::from_raw(group))
                .collect()
        };
        assert_eq!(jobs.groups, groups(&[102, 103, 105]));
        assert!(jobs.alive);

        let only_zombies = parse_ps("100 1 100 Ss\n105 100 105 Z\n");
        assert!(!jobs_below(&only_zombies, 100).alive);
        assert!(jobs_below(&table, 300).groups.is_empty());
    }
}
