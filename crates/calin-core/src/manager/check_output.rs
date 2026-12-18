use std::io::{Read, Seek, SeekFrom, Write};
use std::path::Path;
use std::sync::atomic::AtomicBool;
use std::sync::{Arc, Mutex};
use std::time::Duration;

use calin_git::{CheckEnd, CheckRun, LiveOutput};
use tempfile::NamedTempFile;
use ulid::Ulid;

use super::{AgentRef, Result, SessionManager};

const PAGE: usize = 4096;
const TAIL: usize = PAGE - 512;
const MAX_CAPTURE: usize = 8 * 1024 * 1024;
const UNAVAILABLE: &str = "Check output unavailable in this session";

pub(super) fn check(
    dir: &Path,
    command: &str,
    limit: Duration,
    stop: &AtomicBool,
    session: Option<&Path>,
    id: &str,
) -> Result<(CheckRun, Option<String>)> {
    let Some(session) = session else {
        return Ok((calin_git::run_check(dir, command, limit, stop)?, None));
    };
    let capture = Arc::new(Mutex::new(Some(Vec::with_capacity(MAX_CAPTURE))));
    let live = listener(&capture);
    let run = calin_git::run_check_live(dir, command, limit, stop, Some(live))?;
    let bytes = Arc::into_inner(capture).and_then(|buffer| buffer.into_inner().ok()?);
    let preview = preview(&run, bytes, session, id);
    Ok((run, preview))
}

fn listener(capture: &Arc<Mutex<Option<Vec<u8>>>>) -> LiveOutput {
    let capture = Arc::downgrade(capture);
    Box::new(move |bytes| {
        if let Some(capture) = capture.upgrade()
            && let Ok(mut buffer) = capture.lock()
            && let Some(data) = buffer.as_mut()
        {
            if data.len() + bytes.len() > MAX_CAPTURE {
                *buffer = None;
            } else {
                data.extend_from_slice(bytes);
            }
        }
    })
}

fn publish(session: &Path, id: &str, bytes: &[u8]) -> std::io::Result<()> {
    let mut file = NamedTempFile::new_in(session)?;
    file.write_all(bytes)?;
    file.persist_noclobber(session.join(id))?;
    Ok(())
}

pub(super) fn exit_how(code: Option<i32>) -> String {
    match code {
        Some(code) => format!("exit status {code}"),
        None => "killed by a signal".to_owned(),
    }
}

fn warning(end: &CheckEnd) -> String {
    let status = match *end {
        CheckEnd::Exited(code) => exit_how(code),
        CheckEnd::TimedOut => "timed out".into(),
        CheckEnd::Cancelled => "cancelled".into(),
    };
    format!("Partial check output, {status}. A preview cannot prove absence.")
}

fn preview(run: &CheckRun, bytes: Option<Vec<u8>>, session: &Path, id: &str) -> Option<String> {
    if run.complete && run.bytes <= PAGE {
        return None;
    }
    let warning = warning(&run.end);
    let unavailable = if run.bytes > MAX_CAPTURE {
        "Output exceeded the 8 MiB limit. Full output unavailable. No file saved."
    } else {
        "Full output unavailable."
    };
    if !run.complete {
        return Some(format!(
            "[{warning} {unavailable} The stream ended early, total size unknown.]\n{}",
            run.output
        ));
    }
    let saved =
        bytes.is_some_and(|data| data.len() == run.bytes && publish(session, id, &data).is_ok());
    let (tail, recovery) = if saved {
        let start = run
            .output
            .ceil_char_boundary(run.output.len().saturating_sub(TAIL));
        let tail = &run.output[start..];
        (
            tail,
            format!("Use read_check_output id {id} offset 0 instead of rerunning."),
        )
    } else {
        (run.output.as_str(), unavailable.to_owned())
    };
    let amount = if tail.contains(char::REPLACEMENT_CHARACTER) {
        format!("{} bytes, omitted count unknown", run.bytes)
    } else {
        format!("{} of {} bytes omitted", run.bytes - tail.len(), run.bytes)
    };
    Some(format!("[{warning} {amount}. {recovery}]\n{tail}"))
}

impl super::Inner {
    pub(super) async fn capture_checks(&self, setup: &crate::store::SessionSetup) -> bool {
        self.settings
            .task_preferences(setup.task_preferences)
            .await
            .check_output
            .unwrap_or(self.config.check_output)
    }
}

impl SessionManager {
    pub const CHECK_OUTPUT_PAGE: usize = PAGE;

    pub async fn check_output_enabled(&self, agent: &AgentRef) -> bool {
        let Ok(setup) = self.inner.store.setup(&agent.session_id).await else {
            return false;
        };
        self.inner.capture_checks(&setup).await
    }

    pub async fn read_check_output(
        &self,
        agent: &AgentRef,
        id: &str,
        offset: u64,
        limit: usize,
    ) -> std::result::Result<String, &'static str> {
        if !self.check_output_enabled(agent).await {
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

    fn capture(dir: &Path, command: &str, session: &Path) -> (CheckRun, Option<String>) {
        check(
            dir,
            command,
            Duration::from_secs(10),
            &AtomicBool::new(false),
            Some(session),
            "check-test",
        )
        .unwrap()
    }

    #[test]
    fn exactly_eight_mib_can_be_recovered() {
        let dir = tempfile::tempdir().unwrap();
        let (run, message) = capture(dir.path(), "yes x | head -4194304", dir.path());
        assert!(run.passed());
        assert!(message.unwrap().contains("read_check_output"));
        let path = dir.path().join("check-test");
        let size = path.metadata().unwrap().len();
        assert_eq!(size, 8 * 1024 * 1024);
        assert!(
            read_range(&path, size - 2, PAGE)
                .unwrap()
                .ends_with("\nx\n")
        );
    }

    #[test]
    fn a_publication_failure_at_the_limit_leaves_only_the_original_file() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("check-test");
        std::fs::write(&path, "original").unwrap();
        let (run, message) = capture(dir.path(), "yes x | head -4194304", dir.path());
        let message = message.unwrap();
        assert!(message.ends_with(&run.output) && message.contains("unavailable"));
        assert!(!message.contains("8 MiB") && !message.contains("read_check_output"));
        assert_eq!(std::fs::read_to_string(path).unwrap(), "original");
        assert_eq!(dir.path().read_dir().unwrap().count(), 1);
    }

    #[test]
    fn one_extra_byte_discards_the_capture_and_keeps_the_failure_tail() {
        let dir = tempfile::tempdir().unwrap();
        let (run, message) = capture(
            dir.path(),
            "yes x | head -4194304; printf '!' >&2; exit 7",
            dir.path(),
        );
        assert_eq!(run.end, CheckEnd::Exited(Some(7)));
        assert_eq!(run.bytes, 8 * 1024 * 1024 + 1);
        assert_eq!(run.output.len(), calin_git::CHECK_OUTPUT_CAP);
        let message = message.unwrap();
        assert!(message.ends_with(&run.output) && message.ends_with('!'));
        assert!(message.contains("exit status 7"));
        assert!(message.contains("8 MiB") && message.contains("unavailable"));
        assert!(message.contains("No file saved"));
        assert!(!message.contains("read_check_output"));
        assert_eq!(dir.path().read_dir().unwrap().count(), 0);
    }

    #[cfg(unix)]
    #[test]
    fn a_lingering_drain_never_gets_a_file_to_write() {
        let dir = tempfile::tempdir().unwrap();
        let session = dir.path().join("session");
        std::fs::create_dir(&session).unwrap();
        let (run, message) = capture(
            dir.path(),
            r#"yes x | head -3000
               perl -MPOSIX -e 'POSIX::setsid(); mkdir "ready"; sleep 2; print "late"' &
               while [ ! -d ready ]; do sleep 0.01; done
               ls -A session
               printf done"#,
            &session,
        );
        assert!(run.passed() && !run.complete);
        assert_eq!(run.bytes, 6004, "a file was visible while draining");
        let message = message.unwrap();
        assert!(message.contains("unavailable") && message.ends_with(&run.output));
        assert!(!message.contains("read_check_output"));
        assert_eq!(session.read_dir().unwrap().count(), 0);
    }

    #[test]
    fn short_outputs_are_not_saved_and_partial_files_are_never_advertised() {
        let dir = tempfile::tempdir().unwrap();
        let (run, message) = capture(dir.path(), "yes x | head -2048", dir.path());
        assert_eq!(run.output.len(), 4096);
        assert!(message.is_none());
        assert_eq!(dir.path().read_dir().unwrap().count(), 0);
        let short = vec![b'x'; 4096];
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
        let (_, message) = capture(dir.path(), "yes x | head -2048; printf '\\377'", dir.path());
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
        let (run, preview) = capture(
            dir.path(),
            "yes a | head -10000; printf broken >&2; exit 6",
            &dir.path().join("missing"),
        );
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
        let run = CheckRun {
            output: String::new(),
            bytes: 0,
            end: CheckEnd::TimedOut,
            complete: false,
        };
        let message = preview(&run, Some(Vec::new()), dir.path(), "check-test").unwrap();
        assert!(message.contains("timed out") && message.contains("unavailable"));
        assert_eq!(dir.path().read_dir().unwrap().count(), 0);
    }
}
