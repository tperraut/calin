//! The use of the whole machine: its processor and its memory, whoever uses
//! them. Linux reads `/proc/stat` and `/proc/meminfo`; every other system
//! (macOS) runs `ps`, `sysctl` and `vm_stat`. All of it is blocking.

use std::io;
use std::process::Command;
use std::time::{Duration, Instant};

use calin_term::processes;

use crate::memory::{field, kb_bytes};

/// How long the first processor measure lasts.
const FIRST_SAMPLE: Duration = Duration::from_millis(250);
/// An older sample would give the average of a time nobody watched.
const SAMPLE_MAX_AGE: Duration = Duration::from_secs(30);

/// The memory of the machine, in bytes.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) struct MachineMemory {
    pub(crate) used_bytes: u64,
    pub(crate) total_bytes: u64,
}

/// `/proc/meminfo`. What the kernel can take back at once (caches) is not
/// counted as used, as `free` does.
fn parse_meminfo(text: &str) -> Option<MachineMemory> {
    let total_bytes = kb_bytes(field(text, "MemTotal")?)?;
    let available = kb_bytes(field(text, "MemAvailable")?)?;
    Some(MachineMemory {
        used_bytes: total_bytes.saturating_sub(available),
        total_bytes,
    })
}

/// `vm_stat`, added up as "Memory Used" of Activity Monitor: application
/// memory, wired memory and what the compressor holds.
/// <https://support.apple.com/guide/activity-monitor/view-memory-usage-actmntr1004/mac>
fn parse_vm_stat(text: &str) -> Option<u64> {
    let page_bytes: u64 = text
        .split_once("page size of ")?
        .1
        .split_whitespace()
        .next()?
        .parse()
        .ok()?;
    let pages =
        |name: &str| -> Option<u64> { field(text, name)?.trim_end_matches('.').parse().ok() };
    let application = pages("Anonymous pages")?.saturating_sub(pages("Pages purgeable")?);
    let used = application + pages("Pages wired down")? + pages("Pages occupied by compressor")?;
    Some(used * page_bytes)
}

fn output_of(program: &str, args: &[&str]) -> io::Result<String> {
    let output = Command::new(program).args(args).output()?;
    if !output.status.success() {
        return Err(io::Error::other(format!(
            "{program} exited with {}",
            output.status
        )));
    }
    Ok(String::from_utf8_lossy(&output.stdout).into_owned())
}

fn unreadable(what: &str) -> io::Error {
    io::Error::other(format!("{what} is not in the expected form"))
}

pub(crate) fn memory() -> io::Result<MachineMemory> {
    if cfg!(target_os = "linux") {
        return parse_meminfo(&std::fs::read_to_string("/proc/meminfo")?)
            .ok_or_else(|| unreadable("/proc/meminfo"));
    }
    let total_bytes = output_of("sysctl", &["-n", "hw.memsize"])?
        .trim()
        .parse()
        .map_err(|_| unreadable("hw.memsize"))?;
    let used_bytes =
        parse_vm_stat(&output_of("vm_stat", &[])?).ok_or_else(|| unreadable("vm_stat"))?;
    Ok(MachineMemory {
        used_bytes,
        total_bytes,
    })
}

/// The time all cores spent since the start of the machine, in ticks.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) struct CpuTimes {
    busy: u64,
    total: u64,
}

/// The `cpu` line of `/proc/stat`: user, nice, system, idle, iowait, irq,
/// softirq, steal. The two guest times after them are already in user and
/// nice. <https://man7.org/linux/man-pages/man5/proc_stat.5.html>
fn parse_stat(text: &str) -> Option<CpuTimes> {
    let times: Vec<u64> = text
        .lines()
        .find_map(|line| line.strip_prefix("cpu "))?
        .split_whitespace()
        .take(8)
        .map(|ticks| ticks.parse().ok())
        .collect::<Option<_>>()?;
    let total = times.iter().sum();
    let waiting = times.get(3)? + times.get(4)?;
    Some(CpuTimes {
        busy: total - waiting,
        total,
    })
}

/// The share of the time between two samples that the cores were busy.
/// `None` when no time passed.
fn percent_between(before: CpuTimes, after: CpuTimes) -> Option<u8> {
    let total = after
        .total
        .checked_sub(before.total)
        .filter(|&ticks| ticks > 0)?;
    let busy = after.busy.saturating_sub(before.busy).min(total);
    u8::try_from((busy * 100 + total / 2) / total).ok()
}

/// What `ps -A -o %cpu=` prints: the share of one core each process takes,
/// with the decimal sign of the locale.
fn parse_ps_cpu(text: &str, cores: usize) -> u8 {
    let of_one_core: f64 = text
        .lines()
        .filter_map(|line| line.trim().replace(',', ".").parse::<f64>().ok())
        .sum();
    #[allow(
        clippy::cast_possible_truncation,
        clippy::cast_sign_loss,
        clippy::cast_precision_loss
    )]
    let percent = (of_one_core / cores.max(1) as f64)
        .round()
        .clamp(0.0, 100.0) as u8;
    percent
}

fn cpu_times() -> io::Result<CpuTimes> {
    parse_stat(&std::fs::read_to_string("/proc/stat")?).ok_or_else(|| unreadable("/proc/stat"))
}

/// The processor times of an earlier read, which the next one measures from.
pub(crate) type CpuSample = Option<(Instant, CpuTimes)>;

/// How busy the cores are, all together, from 0 to 100: since `last` when it
/// is recent, else over [`FIRST_SAMPLE`]. Leaves its own sample in `last`.
pub(crate) fn cpu_percent(last: &mut CpuSample) -> io::Result<Option<u8>> {
    if !cfg!(target_os = "linux") {
        let cores = std::thread::available_parallelism()?.get();
        return Ok(Some(parse_ps_cpu(&processes::ps("%cpu=")?, cores)));
    }
    let before = match *last {
        Some((at, times)) if at.elapsed() < SAMPLE_MAX_AGE => times,
        _ => {
            let times = cpu_times()?;
            std::thread::sleep(FIRST_SAMPLE);
            times
        }
    };
    let after = cpu_times()?;
    *last = Some((Instant::now(), after));
    Ok(percent_between(before, after))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn meminfo_counts_what_is_not_available_as_used() {
        let text = "MemTotal:       49034424 kB\nMemFree:          433764 kB\nMemAvailable:   13599944 kB\n";
        assert_eq!(
            parse_meminfo(text),
            Some(MachineMemory {
                used_bytes: (49_034_424 - 13_599_944) * 1024,
                total_bytes: 49_034_424 * 1024,
            })
        );
        assert_eq!(parse_meminfo("MemTotal: 5 kB\n"), None);
        assert_eq!(
            parse_meminfo("MemTotal: 5 kB\nMemAvailable: lots kB\n"),
            None
        );
    }

    #[test]
    fn vm_stat_adds_application_wired_and_compressed_pages() {
        let text = "Mach Virtual Memory Statistics: (page size of 16384 bytes)\n\
            Pages free:                               10000.\n\
            Pages active:                            400000.\n\
            Pages wired down:                        100000.\n\
            Pages purgeable:                           5000.\n\
            Anonymous pages:                         305000.\n\
            Pages stored in compressor:              900000.\n\
            Pages occupied by compressor:             50000.\n";
        assert_eq!(parse_vm_stat(text), Some(450_000 * 16_384));
        assert_eq!(parse_vm_stat("page size of 4096 bytes)\n"), None);
        assert_eq!(parse_vm_stat(""), None);
    }

    #[test]
    fn stat_leaves_idle_and_waiting_out_of_the_busy_time() {
        let text = "cpu  100 10 50 800 20 5 15 0 40 0\ncpu0 1 1 1 1 1 1 1 1 1 1\n";
        assert_eq!(
            parse_stat(text),
            Some(CpuTimes {
                busy: 180,
                total: 1000
            })
        );
        assert_eq!(parse_stat("cpu  1 2 3\n"), None);
        assert_eq!(parse_stat("cpu0 1 2 3 4 5 6 7 8\n"), None);
    }

    #[test]
    fn the_percent_is_the_busy_share_between_two_samples() {
        let at = |busy, total| CpuTimes { busy, total };
        assert_eq!(percent_between(at(100, 1000), at(146, 1200)), Some(23));
        assert_eq!(percent_between(at(0, 0), at(200, 200)), Some(100));
        assert_eq!(percent_between(at(5, 10), at(5, 10)), None);
        assert_eq!(percent_between(at(5, 10), at(4, 9)), None);
    }

    #[test]
    fn ps_shares_of_one_core_become_a_share_of_the_machine() {
        assert_eq!(parse_ps_cpu("  0.0\n 150.5\n  49.5\njunk\n", 8), 25);
        assert_eq!(parse_ps_cpu("  50,0\n", 2), 25);
        assert_eq!(parse_ps_cpu(" 300.0\n", 2), 100);
    }

    #[test]
    fn this_machine_can_be_read() {
        let memory = memory().unwrap();
        assert!(memory.used_bytes > 0 && memory.used_bytes < memory.total_bytes);
        assert!(
            cpu_percent(&mut None)
                .unwrap()
                .is_some_and(|percent| percent <= 100)
        );
    }
}
