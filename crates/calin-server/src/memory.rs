//! `GET /system/memory`: the resident memory of this process and of the
//! processes it started, as the operating system counts it.
//!
//! Linux reads `/proc/<pid>/status`. Every other system (macOS) runs
//! `ps -A -o pid=,ppid=,rss=` once: no `unsafe`, no dependency. A read is
//! kept [`CACHE`] long, so a process spawn happens at most once in that time
//! however many browsers ask.

use std::collections::{HashMap, HashSet};
use std::io;
use std::process::Command;
use std::sync::Mutex;
use std::time::{Duration, Instant};

use axum::Json;
use axum::http::StatusCode;
use calin_proto::SystemMemory;

use crate::api::{ApiFailure, ApiResult};

/// How long a read is reused.
const CACHE: Duration = Duration::from_secs(5);

/// One process: its id, its parent's id and its resident memory in bytes.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
struct Proc {
    pid: u32,
    ppid: u32,
    rss_bytes: u64,
}

/// `/proc/<pid>/status`: the parent id and the resident memory in bytes.
/// A kernel thread has no `VmRSS` line: it counts 0.
fn parse_status(text: &str) -> Option<(u32, u64)> {
    let field = |name: &str| {
        text.lines()
            .find_map(|line| line.strip_prefix(name)?.strip_prefix(':'))
    };
    let ppid = field("PPid")?.trim().parse().ok()?;
    let rss_kb: u64 = match field("VmRSS") {
        Some(value) => value.trim().strip_suffix("kB")?.trim().parse().ok()?,
        None => 0,
    };
    Some((ppid, rss_kb * 1024))
}

/// What `ps -A -o pid=,ppid=,rss=` prints: three numbers a line, the memory
/// in KiB. A line that is not three numbers is skipped.
fn parse_ps(text: &str) -> Vec<Proc> {
    text.lines()
        .filter_map(|line| {
            let mut numbers = line.split_whitespace().map(str::parse::<u64>);
            let (pid, ppid, rss_kb) = (
                numbers.next()?.ok()?,
                numbers.next()?.ok()?,
                numbers.next()?.ok()?,
            );
            if numbers.next().is_some() {
                return None;
            }
            Some(Proc {
                pid: u32::try_from(pid).ok()?,
                ppid: u32::try_from(ppid).ok()?,
                rss_bytes: rss_kb * 1024,
            })
        })
        .collect()
}

/// The memory and the count of everything below `root`: children,
/// grandchildren and so on, `root` itself not included.
fn descendants(table: &[Proc], root: u32) -> (u64, u32) {
    let mut children: HashMap<u32, Vec<&Proc>> = HashMap::new();
    for proc in table {
        children.entry(proc.ppid).or_default().push(proc);
    }
    let (mut bytes, mut count) = (0u64, 0u32);
    // A pid is visited once, so a table that loops cannot loop this.
    let mut seen = HashSet::from([root]);
    let mut queue = vec![root];
    while let Some(pid) = queue.pop() {
        for child in children.get(&pid).into_iter().flatten() {
            if seen.insert(child.pid) {
                bytes += child.rss_bytes;
                count += 1;
                queue.push(child.pid);
            }
        }
    }
    (bytes, count)
}

/// Every process of a Linux machine, from `/proc`. One that exits during
/// the walk is skipped.
fn linux_table() -> io::Result<Vec<Proc>> {
    let mut table = Vec::new();
    for entry in std::fs::read_dir("/proc")? {
        let entry = entry?;
        let Some(pid) = entry
            .file_name()
            .to_str()
            .and_then(|name| name.parse().ok())
        else {
            continue;
        };
        let Ok(text) = std::fs::read_to_string(entry.path().join("status")) else {
            continue;
        };
        if let Some((ppid, rss_bytes)) = parse_status(&text) {
            table.push(Proc {
                pid,
                ppid,
                rss_bytes,
            });
        }
    }
    Ok(table)
}

fn ps_table() -> io::Result<Vec<Proc>> {
    let output = Command::new("ps")
        .args(["-A", "-o", "pid=,ppid=,rss="])
        .output()?;
    if !output.status.success() {
        return Err(io::Error::other(format!(
            "ps exited with {}",
            output.status
        )));
    }
    Ok(parse_ps(&String::from_utf8_lossy(&output.stdout)))
}

/// This process and what it started, from a table of every process.
fn memory_from(table: &[Proc], own: u32) -> io::Result<SystemMemory> {
    let server = table
        .iter()
        .find(|proc| proc.pid == own)
        .ok_or_else(|| io::Error::other("this process is not in the process list"))?;
    let (bytes, count) = descendants(table, own);
    Ok(SystemMemory {
        server_bytes: server.rss_bytes,
        children_bytes: Some(bytes),
        children_count: Some(count),
    })
}

/// One fresh read.
fn read() -> io::Result<SystemMemory> {
    let table = if cfg!(target_os = "linux") {
        linux_table()?
    } else {
        ps_table()?
    };
    memory_from(&table, std::process::id())
}

static LAST: Mutex<Option<(Instant, SystemMemory)>> = Mutex::new(None);

/// The last read when it is younger than [`CACHE`], else a new one. Blocking.
fn read_cached() -> io::Result<SystemMemory> {
    // A poisoned lock only means a read panicked: the next one starts over.
    let mut last = LAST.lock().unwrap_or_else(|poisoned| poisoned.into_inner());
    if let Some((at, memory)) = last.as_ref()
        && at.elapsed() < CACHE
    {
        return Ok(memory.clone());
    }
    let memory = read()?;
    *last = Some((Instant::now(), memory.clone()));
    Ok(memory)
}

/// `GET /system/memory`.
pub(crate) async fn memory() -> ApiResult<Json<SystemMemory>> {
    let read = tokio::task::spawn_blocking(read_cached)
        .await
        .map_err(|_| ApiFailure::new(StatusCode::INTERNAL_SERVER_ERROR, "internal error"))?;
    match read {
        Ok(memory) => Ok(Json(memory)),
        Err(err) => {
            tracing::warn!(%err, "reading the memory use failed");
            Err(ApiFailure::new(
                StatusCode::SERVICE_UNAVAILABLE,
                "the memory use cannot be read on this system",
            ))
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const PROC_STATUS: &str = "Name:\tcalin\nState:\tS (sleeping)\nPid:\t4242\nPPid:\t17\nVmPeak:\t  900000 kB\nVmRSS:\t  145408 kB\nThreads:\t12\n";

    #[test]
    fn status_gives_the_parent_and_the_resident_bytes() {
        assert_eq!(parse_status(PROC_STATUS), Some((17, 145_408 * 1024)));
    }

    #[test]
    fn a_kernel_thread_counts_zero_and_junk_is_refused() {
        assert_eq!(parse_status("Name:\tkthreadd\nPPid:\t0\n"), Some((0, 0)));
        assert_eq!(parse_status("Name:\tx\n"), None);
        assert_eq!(parse_status("PPid:\t1\nVmRSS:\tlots kB\n"), None);
    }

    // What macOS prints: right-aligned columns, header suppressed by the `=`.
    const PS_OUTPUT: &str = "    1     0   9120\n  400     1  31000\n  812   400 145408\n  900   812   2048\n  901   812   4096\n 1000     1   5000\nnot a line\n  7 8\n  1 2 3 4\n";

    #[test]
    fn ps_output_is_read_line_by_line() {
        let table = parse_ps(PS_OUTPUT);
        assert_eq!(table.len(), 6);
        assert_eq!(
            table[2],
            Proc {
                pid: 812,
                ppid: 400,
                rss_bytes: 145_408 * 1024
            }
        );
    }

    #[test]
    fn descendants_add_children_and_grandchildren_but_not_the_root() {
        let table = parse_ps(PS_OUTPUT);
        assert_eq!(descendants(&table, 812), ((2048 + 4096) * 1024, 2));
        assert_eq!(
            descendants(&table, 400),
            ((145_408 + 2048 + 4096) * 1024, 3)
        );
        assert_eq!(descendants(&table, 900), (0, 0));
    }

    #[test]
    fn a_table_that_loops_ends() {
        let table = [
            Proc {
                pid: 2,
                ppid: 3,
                rss_bytes: 10,
            },
            Proc {
                pid: 3,
                ppid: 2,
                rss_bytes: 20,
            },
        ];
        assert_eq!(descendants(&table, 2), (20, 1));
    }

    #[test]
    fn the_server_is_read_from_the_table_by_its_pid() {
        let table = parse_ps(PS_OUTPUT);
        let memory = memory_from(&table, 812).unwrap();
        assert_eq!(memory.server_bytes, 145_408 * 1024);
        assert_eq!(memory.children_bytes, Some(6144 * 1024));
        assert_eq!(memory.children_count, Some(2));
        assert!(memory_from(&table, 5).is_err());
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn linux_reads_this_very_process_and_the_child_it_started() {
        let mut child = Command::new("sleep").arg("30").spawn().unwrap();
        let memory = read().unwrap();
        child.kill().unwrap();
        child.wait().unwrap();
        // A test binary is far above 1 MB and far below 1 TB.
        assert!((1 << 20..1 << 40).contains(&memory.server_bytes));
        assert!(memory.children_count.unwrap() >= 1);
        assert!(memory.children_bytes.unwrap() > 0);
    }

    #[test]
    fn a_read_is_reused_for_a_few_seconds() {
        let first = read_cached().unwrap();
        assert_eq!(read_cached().unwrap(), first);
    }
}
