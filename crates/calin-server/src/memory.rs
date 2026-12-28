//! `GET /system/memory`: the memory of this process and of the processes it
//! started, as the operating system counts it, beside the machine's use.
//!
//! Linux reads `/proc/<pid>/status`, then `/proc/<pid>/smaps_rollup` of
//! Calin's own processes. Every other system (macOS) runs
//! `ps -A -o pid=,ppid=,rss=`: no `unsafe`, no dependency. A read is kept
//! [`CACHE`] long, so this happens at most once in that time however many
//! browsers ask.

use std::io;
use std::sync::Mutex;
use std::time::{Duration, Instant};

use axum::Json;
use axum::http::StatusCode;
use calin_proto::SystemMemory;
use calin_term::processes;

use crate::api::{ApiFailure, ApiResult};
use crate::machine::{self, CpuSample};

/// How long a read is reused.
const CACHE: Duration = Duration::from_secs(5);

/// One process: its id, its parent's id and its resident memory in bytes.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
struct Proc {
    pid: u32,
    ppid: u32,
    rss_bytes: u64,
}

/// The value of the `<name>:` line of a `/proc` file or of `vm_stat`.
pub(crate) fn field<'a>(text: &'a str, name: &str) -> Option<&'a str> {
    text.lines()
        .find_map(|line| line.strip_prefix(name)?.strip_prefix(':'))
        .map(str::trim)
}

/// The bytes of a `145408 kB` value.
pub(crate) fn kb_bytes(value: &str) -> Option<u64> {
    let kb: u64 = value.strip_suffix("kB")?.trim().parse().ok()?;
    Some(kb * 1024)
}

/// `/proc/<pid>/status`: the parent id and the resident memory in bytes.
/// A kernel thread has no `VmRSS` line: it counts 0.
fn parse_status(text: &str) -> Option<(u32, u64)> {
    let ppid = field(text, "PPid")?.parse().ok()?;
    Some((ppid, field(text, "VmRSS").map_or(Some(0), kb_bytes)?))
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

/// The memory, as `bytes_of` counts it, and the count of everything below
/// `root`: children, grandchildren and so on, `root` itself not included.
fn descendants(table: &[Proc], root: u32, bytes_of: impl Fn(&Proc) -> u64) -> (u64, u32) {
    processes::descendants(table, root, |proc| (proc.pid, proc.ppid))
        .into_iter()
        .fold((0, 0), |(bytes, count), proc| {
            (bytes + bytes_of(proc), count + 1)
        })
}

/// `/proc/<pid>/smaps_rollup`: the proportional memory in bytes.
fn parse_smaps_rollup(text: &str) -> Option<u64> {
    kb_bytes(field(text, "Pss")?)
}

/// The proportional memory of a process, so that a sum counts a shared page
/// once; its resident memory where the system does not say (macOS, or a
/// process of another user).
fn proportional_bytes(proc: &Proc) -> u64 {
    std::fs::read_to_string(format!("/proc/{}/smaps_rollup", proc.pid))
        .ok()
        .and_then(|text| parse_smaps_rollup(&text))
        .unwrap_or(proc.rss_bytes)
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
    Ok(parse_ps(&processes::ps("pid=,ppid=,rss=")?))
}

/// This process and what it started, from a table of every process. The
/// machine's figures are left out.
fn memory_from(
    table: &[Proc],
    own: u32,
    bytes_of: impl Fn(&Proc) -> u64,
) -> io::Result<SystemMemory> {
    let server = table
        .iter()
        .find(|proc| proc.pid == own)
        .ok_or_else(|| io::Error::other("this process is not in the process list"))?;
    let server_bytes = bytes_of(server);
    let (bytes, count) = descendants(table, own, bytes_of);
    Ok(SystemMemory {
        server_bytes,
        children_bytes: Some(bytes),
        children_count: Some(count),
        machine_used_bytes: None,
        machine_total_bytes: None,
        cpu_percent: None,
    })
}

/// A machine figure that cannot be read is left out: Calin's own still show.
fn known<T>(read: io::Result<T>) -> Option<T> {
    read.inspect_err(|err| tracing::warn!(%err, "reading the use of the machine failed"))
        .ok()
}

/// One fresh read. The processor comes first, before this read's own work.
fn read(last_sample: &mut CpuSample) -> io::Result<SystemMemory> {
    let cpu_percent = known(machine::cpu_percent(last_sample)).flatten();
    let table = if cfg!(target_os = "linux") {
        linux_table()?
    } else {
        ps_table()?
    };
    let calin = memory_from(&table, std::process::id(), proportional_bytes)?;
    let machine = known(machine::memory());
    Ok(SystemMemory {
        machine_used_bytes: machine.map(|memory| memory.used_bytes),
        machine_total_bytes: machine.map(|memory| memory.total_bytes),
        cpu_percent,
        ..calin
    })
}

/// The last read, and the processor sample the next one measures from.
struct Last {
    read: Option<(Instant, SystemMemory)>,
    sample: CpuSample,
}

static LAST: Mutex<Last> = Mutex::new(Last {
    read: None,
    sample: None,
});

/// The last read when it is younger than [`CACHE`], else a new one. Blocking.
fn read_cached() -> io::Result<SystemMemory> {
    // A poisoned lock only means a read panicked: the next one starts over.
    let mut last = LAST.lock().unwrap_or_else(|poisoned| poisoned.into_inner());
    if let Some((at, memory)) = last.read.as_ref()
        && at.elapsed() < CACHE
    {
        return Ok(memory.clone());
    }
    let memory = read(&mut last.sample)?;
    last.read = Some((Instant::now(), memory.clone()));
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
        let below = |root| descendants(&table, root, |proc| proc.rss_bytes);
        assert_eq!(below(812), ((2048 + 4096) * 1024, 2));
        assert_eq!(below(400), ((145_408 + 2048 + 4096) * 1024, 3));
        assert_eq!(below(900), (0, 0));
    }

    #[test]
    fn a_process_counts_its_share_of_shared_pages_or_else_its_resident_memory() {
        let rollup = "Rss:  900 kB\nPss:  300 kB\nPss_Dirty:  5 kB\n";
        assert_eq!(parse_smaps_rollup(rollup), Some(300 * 1024));
        let gone = Proc {
            pid: u32::MAX,
            ppid: 1,
            rss_bytes: 4096,
        };
        assert_eq!(proportional_bytes(&gone), 4096);
    }

    #[test]
    fn the_server_is_read_from_the_table_by_its_pid() {
        let table = parse_ps(PS_OUTPUT);
        let resident = |proc: &Proc| proc.rss_bytes;
        let memory = memory_from(&table, 812, resident).unwrap();
        assert_eq!(memory.server_bytes, 145_408 * 1024);
        assert_eq!(memory.children_bytes, Some(6144 * 1024));
        assert_eq!(memory.children_count, Some(2));
        assert!(memory_from(&table, 5, resident).is_err());
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn linux_reads_this_very_process_and_the_child_it_started() {
        let mut child = std::process::Command::new("sleep")
            .arg("30")
            .spawn()
            .unwrap();
        let memory = read(&mut None).unwrap();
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
