use std::io::{Read, Seek, SeekFrom, Write};
use std::path::Path;
use std::sync::atomic::AtomicBool;
use std::time::Duration;

use calin_git::{CheckEnd, CheckRun, LiveOutput};
use tempfile::NamedTempFile;
use ulid::Ulid;

use super::{AgentRef, Result, SessionManager};

const PAGE: usize = 4096;
const TAIL: usize = PAGE - 512;
const UNAVAILABLE: &str = "Check output unavailable in this session";

pub(super) fn check(
    dir: &Path,
    command: &str,
    limit: Duration,
    stop: &AtomicBool,
    session: Option<&Path>,
    id: &str,
) -> Result<(CheckRun, Option<String>)> {
    let file = session.and_then(|path| NamedTempFile::new_in(path).ok());
    let live = file.as_ref().and_then(listener);
    let run = calin_git::run_check_live(dir, command, limit, stop, live)?;
    let preview = session.and_then(|path| preview(&run, file, path, id));
    Ok((run, preview))
}

fn listener(file: &NamedTempFile) -> Option<LiveOutput> {
    let mut writer = file.as_file().try_clone().ok()?;
    Some(Box::new(move |bytes| {
        let _ = writer.write_all(bytes);
    }))
}

pub(super) fn exit_how(code: Option<i32>) -> String {
    match code {
        Some(code) => format!("exit status {code}"),
        None => "killed by a signal".to_owned(),
    }
}

fn preview(
    run: &CheckRun,
    file: Option<NamedTempFile>,
    session: &Path,
    id: &str,
) -> Option<String> {
    if run.complete && run.bytes <= PAGE {
        return None;
    }
    let status = match run.end {
        CheckEnd::Exited(code) => exit_how(code),
        CheckEnd::TimedOut => "timed out".into(),
        CheckEnd::Cancelled => "cancelled".into(),
    };
    let warning = format!("Partial check output, {status}. A preview cannot prove absence.");
    if !run.complete {
        return Some(format!(
            "[{warning} Full output unavailable. The stream ended early, total size unknown.]\n{}",
            run.output
        ));
    }
    let saved = file
        .filter(|file| {
            file.as_file()
                .metadata()
                .is_ok_and(|m| m.len() == run.bytes as u64)
        })
        .and_then(|file| file.persist_noclobber(session.join(id)).ok());
    let (tail, recovery) = if saved.is_some() {
        let start = run
            .output
            .ceil_char_boundary(run.output.len().saturating_sub(TAIL));
        let tail = &run.output[start..];
        (
            tail,
            format!("Use read_check_output id {id} offset 0 instead of rerunning."),
        )
    } else {
        (run.output.as_str(), "Full output unavailable.".to_owned())
    };
    let amount = if tail.contains(char::REPLACEMENT_CHARACTER) {
        format!("{} bytes, omitted count unknown", run.bytes)
    } else {
        format!("{} of {} bytes omitted", run.bytes - tail.len(), run.bytes)
    };
    Some(format!("[{warning} {amount}. {recovery}]\n{tail}"))
}

impl SessionManager {
    pub const CHECK_OUTPUT_PAGE: usize = PAGE;

    pub fn check_output_enabled(&self) -> bool {
        self.inner.config.check_output
    }

    pub async fn read_check_output(
        &self,
        agent: &AgentRef,
        id: &str,
        offset: u64,
        limit: usize,
    ) -> std::result::Result<String, &'static str> {
        if !self.check_output_enabled() {
            return Err(UNAVAILABLE);
        }
        let key = id
            .strip_prefix("check-")
            .and_then(|s| s.parse::<Ulid>().ok())
            .ok_or(UNAVAILABLE)?;
        let path = self
            .inner
            .store
            .home()
            .session_dir(&agent.session_id)
            .join(format!("check-{key}"));
        tokio::task::spawn_blocking(move || read_range(&path, offset, limit))
            .await
            .map_err(|_| UNAVAILABLE)?
    }
}

fn read_range(path: &Path, offset: u64, limit: usize) -> std::result::Result<String, &'static str> {
    if !(1..=PAGE).contains(&limit) {
        return Err("Expected a limit between 1 and 4096 bytes");
    }
    let mut file = calin_git::open_no_follow(path).map_err(|_| UNAVAILABLE)?;
    let metadata = file.metadata().map_err(|_| UNAVAILABLE)?;
    if !metadata.is_file() {
        return Err(UNAVAILABLE);
    }
    let total = metadata.len();
    if offset >= total {
        return Err("Offset past the end of the check output");
    }
    let start = offset.saturating_sub(3);
    let mut bytes = vec![0; (total - start).min((limit + 6) as u64) as usize];
    file.seek(SeekFrom::Start(start)).map_err(|_| UNAVAILABLE)?;
    file.read_exact(&mut bytes).map_err(|_| UNAVAILABLE)?;
    let slice = text_range(&bytes, (offset - start) as usize, limit)?;
    let next = offset + slice.len() as u64;
    let text = String::from_utf8_lossy(slice);
    Ok(format!(
        "[Partial check output, next offset {next} of {total} bytes. A range cannot prove absence.]\n{text}"
    ))
}

fn text_range(bytes: &[u8], from: usize, limit: usize) -> std::result::Result<&[u8], &'static str> {
    if floor_boundary(bytes, from) != from {
        return Err("Offset inside a UTF-8 character");
    }
    let end = floor_boundary(bytes, (from + limit).min(bytes.len()));
    if end == from {
        return Err("Increase the limit to fit the first UTF-8 character");
    }
    Ok(&bytes[from..end])
}

fn floor_boundary(bytes: &[u8], at: usize) -> usize {
    (at.saturating_sub(3)..at)
        .find(|&start| {
            bytes[start..]
                .utf8_chunks()
                .next()
                .and_then(|chunk| chunk.valid().chars().next())
                .is_some_and(|ch| start + ch.len_utf8() > at)
        })
        .unwrap_or(at)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn short_outputs_are_not_saved_and_partial_files_are_never_advertised() {
        let dir = tempfile::tempdir().unwrap();
        let (run, message) = check(
            dir.path(),
            "yes x | head -2048",
            Duration::from_secs(10),
            &AtomicBool::new(false),
            Some(dir.path()),
            "check-test",
        )
        .unwrap();
        assert_eq!(run.output.len(), 4096);
        assert!(message.is_none());
        assert_eq!(dir.path().read_dir().unwrap().count(), 0);
        let short = NamedTempFile::new_in(dir.path()).unwrap();
        let large = CheckRun {
            bytes: 4097,
            output: format!("{}x", run.output),
            ..run
        };
        let message = preview(&large, Some(short), dir.path(), "check-test").unwrap();
        assert!(message.contains("unavailable"));
        assert_eq!(dir.path().read_dir().unwrap().count(), 0);
    }

    #[test]
    fn lossy_text_does_not_count_replacement_bytes_as_source_bytes() {
        let dir = tempfile::tempdir().unwrap();
        let (_, message) = check(
            dir.path(),
            "yes x | head -2048; printf '\\377'",
            Duration::from_secs(10),
            &AtomicBool::new(false),
            Some(dir.path()),
            "check-test",
        )
        .unwrap();
        let message = message.unwrap();
        assert!(message.ends_with('�'));
        assert!(message.contains("4097 bytes, omitted count unknown"));
    }

    #[test]
    fn ranges_advance_by_raw_bytes_even_with_invalid_input() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("output");
        let mut bytes = vec![b'x'; 4095];
        bytes[0] = 0xff;
        bytes.extend_from_slice("🦦".as_bytes());
        std::fs::write(&path, bytes).unwrap();
        let first = read_range(&path, 0, PAGE).unwrap();
        assert!(first.contains("next offset 4095"));
        assert!(read_range(&path, 4095, PAGE).unwrap().ends_with("🦦"));
        assert!(read_range(&path, 4099, PAGE).is_err());
        assert!(read_range(dir.path(), 0, PAGE).is_err());
    }

    #[cfg(unix)]
    #[test]
    fn a_replaced_output_cannot_redirect_the_tool() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("output");
        let private = dir.path().join("private");
        std::fs::write(&private, "secret").unwrap();
        std::os::unix::fs::symlink(&private, &path).unwrap();
        assert_eq!(read_range(&path, 0, PAGE), Err(UNAVAILABLE));
    }

    #[test]
    fn unavailable_storage_keeps_the_failure_and_the_existing_tail() {
        let dir = tempfile::tempdir().unwrap();
        let (run, preview) = check(
            dir.path(),
            "yes a | head -10000; printf broken >&2; exit 6",
            Duration::from_secs(10),
            &AtomicBool::new(false),
            Some(&dir.path().join("missing")),
            "check-test",
        )
        .unwrap();
        assert_eq!(run.end, CheckEnd::Exited(Some(6)));
        let preview = preview.unwrap();
        assert!(preview.contains("unavailable"));
        assert!(preview.contains("exit status 6"));
        assert!(preview.contains("3622 of 20006 bytes omitted"));
        assert!(preview.contains("cannot prove absence"));
        assert!(!preview.contains("read_check_output"));
        assert!(preview.ends_with(&run.output));
        assert!(preview.ends_with("broken"));
    }

    #[test]
    fn incomplete_drains_never_publish_the_file() {
        let dir = tempfile::tempdir().unwrap();
        let file = NamedTempFile::new_in(dir.path()).unwrap();
        let run = CheckRun {
            output: String::new(),
            bytes: 0,
            end: CheckEnd::TimedOut,
            complete: false,
        };
        let message = preview(&run, Some(file), dir.path(), "check-test").unwrap();
        assert!(message.contains("timed out") && message.contains("unavailable"));
        assert_eq!(dir.path().read_dir().unwrap().count(), 0);
    }
}
