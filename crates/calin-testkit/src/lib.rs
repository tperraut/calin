//! Helpers that tests of several crates share. A dev-dependency only: no
//! production code links it.

use std::process::Command;

/// Whether process `pid` is still running. A zombie, which has exited but
/// is not reaped yet, counts as gone.
///
/// Linux reads `/proc/<pid>/stat`. Other systems (macOS) have no `/proc` and
/// ask `ps`, as `calin-server`'s memory reading does.
pub fn alive(pid: u32) -> bool {
    if std::path::Path::new("/proc/self/stat").exists() {
        let Ok(stat) = std::fs::read_to_string(format!("/proc/{pid}/stat")) else {
            return false;
        };
        // "pid (name) state ...": the name may hold spaces and parentheses.
        let state = stat
            .rsplit(')')
            .next()
            .and_then(|rest| rest.trim().chars().next());
        return !matches!(state, Some('Z' | 'X') | None);
    }
    let Ok(output) = Command::new("ps")
        .args(["-o", "stat=", "-p", &pid.to_string()])
        .output()
    else {
        panic!("`ps` could not be run to check process {pid}");
    };
    // `ps` prints nothing, and fails, for a pid that does not exist.
    let state = String::from_utf8_lossy(&output.stdout);
    !matches!(state.trim().chars().next(), Some('Z') | None)
}

#[cfg(test)]
mod tests {
    use std::process::Command;

    use super::alive;

    #[test]
    fn a_running_process_is_alive_until_it_exits() {
        let mut child = Command::new("sleep").arg("30").spawn().unwrap();
        assert!(alive(child.id()));
        child.kill().unwrap();
        child.wait().unwrap();
        assert!(!alive(child.id()));
    }

    #[test]
    fn a_zombie_is_not_alive() {
        let mut child = Command::new("sh").args(["-c", "exit 0"]).spawn().unwrap();
        let pid = child.id();
        // Not reaped: it stays a zombie until `wait`.
        let deadline = std::time::Instant::now() + std::time::Duration::from_secs(5);
        while alive(pid) {
            assert!(std::time::Instant::now() < deadline, "{pid} never exited");
            std::thread::sleep(std::time::Duration::from_millis(10));
        }
        child.wait().unwrap();
    }

    #[test]
    fn this_process_is_alive() {
        assert!(alive(std::process::id()));
    }
}
