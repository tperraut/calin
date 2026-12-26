//! Files the user attaches to a message: checked, staged, moved into the
//! session's folder when sent, served back and deleted (workspace spec,
//! section 1). Blocking: callers use `spawn_blocking`.

use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};
use std::time::{Duration, SystemTime};

use calin_proto::Attachment;
use ulid::Ulid;

use crate::error::{Error, Result};
use crate::home::Home;

/// The most one file may weigh.
pub const MAX_FILE_BYTES: u64 = 20 * 1024 * 1024;
/// The most the files of one message may weigh together.
pub const MAX_MESSAGE_BYTES: u64 = 50 * 1024 * 1024;
/// The most files one message may carry.
pub const MAX_MESSAGE_FILES: usize = 10;
/// The most the uploads not yet sent may weigh together: four full messages.
pub const MAX_STAGED_BYTES: u64 = 4 * MAX_MESSAGE_BYTES;
/// The most uploads that may wait to be sent at once.
pub const MAX_STAGED_FILES: usize = 4 * MAX_MESSAGE_FILES;
/// How long an upload that was never sent is kept.
const STAGED_FOR: Duration = Duration::from_secs(24 * 60 * 60);
/// The longest file name kept, in UTF-8 bytes: file systems count bytes
/// (255 on Linux), and a name of wide characters must fit too.
const NAME_LIMIT: usize = 120;
const TEXT_TYPE: &str = "text/plain; charset=utf-8";
/// Said whenever a file is refused for what it is.
const ACCEPTED: &str =
    "only images (PNG, JPEG, GIF, WebP), PDF files and text files can be attached";

/// "12 MB", rounded up so a few bytes never read as nothing.
fn megabytes(bytes: u64) -> String {
    format!("{} MB", bytes.div_ceil(1024 * 1024))
}

/// The file name as it is stored and shown: one path segment of safe
/// characters, its extension kept when it has to be cut.
pub fn sanitize_name(raw: &str) -> String {
    let last = raw.rsplit(['/', '\\']).next().unwrap_or_default();
    let safe: String = last
        .chars()
        .map(|c| {
            let kept = c.is_alphanumeric() || " ._-+(),@".contains(c);
            if kept { c } else { '_' }
        })
        .collect();
    let trimmed = safe.trim_start_matches(['.', ' ']).trim_end();
    let name = cut(trimmed);
    if name.is_empty() {
        "file".to_owned()
    } else {
        name
    }
}

/// `name` cut to [`NAME_LIMIT`] bytes on a character boundary, keeping a
/// short extension.
fn cut(name: &str) -> String {
    if name.len() <= NAME_LIMIT {
        return name.to_owned();
    }
    let extension = name
        .rfind('.')
        .map(|dot| &name[dot..])
        .filter(|ext| ext.len() <= 16)
        .unwrap_or("");
    let room = NAME_LIMIT - extension.len();
    let mut stem = String::new();
    for c in name.chars() {
        if stem.len() + c.len_utf8() > room {
            break;
        }
        stem.push(c);
    }
    format!("{}{extension}", stem.trim_end())
}

/// The type of a file from its leading bytes, for the kinds recognised by
/// signature. `None` for anything else.
pub(crate) fn signature_type(bytes: &[u8]) -> Option<&'static str> {
    let types: [(&[u8], &str); 5] = [
        (b"\x89PNG\r\n\x1a\n", "image/png"),
        (b"\xff\xd8\xff", "image/jpeg"),
        (b"GIF87a", "image/gif"),
        (b"GIF89a", "image/gif"),
        (b"%PDF-", "application/pdf"),
    ];
    if let Some((_, kind)) = types.iter().find(|(magic, _)| bytes.starts_with(magic)) {
        return Some(kind);
    }
    let webp = bytes.len() >= 12 && &bytes[..4] == b"RIFF" && &bytes[8..12] == b"WEBP";
    webp.then_some("image/webp")
}

/// What a whole file is accepted as, or why it is not.
pub fn classify(bytes: &[u8]) -> Result<&'static str> {
    if bytes.is_empty() {
        return Err(Error::Invalid("the file is empty".to_owned()));
    }
    if let Some(kind) = signature_type(bytes) {
        return Ok(kind);
    }
    let text = !bytes.contains(&0) && std::str::from_utf8(bytes).is_ok();
    if text {
        Ok(TEXT_TYPE)
    } else {
        Err(Error::Invalid(format!(
            "this file cannot be attached: {ACCEPTED}"
        )))
    }
}

/// The type a stored file is served as. Only accepted files are ever
/// stored, so what is not recognised by signature is text.
fn served_type(head: &[u8]) -> &'static str {
    signature_type(head).unwrap_or(TEXT_TYPE)
}

/// True for an id this module could have made: the only ids that ever
/// reach the disk.
pub fn is_id(id: &str) -> bool {
    id.len() == 26 && Ulid::from_string(id).is_ok_and(|ulid| ulid.to_string() == id)
}

fn not_found(id: &str) -> Error {
    Error::Missing(format!("unknown attachment {id}"))
}

/// What the uploads not yet sent hold, all of them together.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Staged {
    pub files: usize,
    pub bytes: u64,
}

/// Where attachments are kept on disk.
#[derive(Clone, Debug)]
pub struct AttachmentStore {
    home: Home,
    /// Held while an upload is checked against the staging limits and written,
    /// so two at once cannot both pass the same room.
    staging: Arc<Mutex<()>>,
    /// The most the uploads not yet sent may hold.
    room: Staged,
}

impl AttachmentStore {
    pub fn new(home: Home) -> Self {
        Self {
            home,
            staging: Arc::new(Mutex::new(())),
            room: Staged {
                files: MAX_STAGED_FILES,
                bytes: MAX_STAGED_BYTES,
            },
        }
    }

    /// The uploads not yet sent, counted from the disk.
    pub fn staged_total(&self) -> Staged {
        let Ok(entries) = std::fs::read_dir(self.home.uploads_dir()) else {
            return Staged::default();
        };
        entries
            .flatten()
            .filter_map(|entry| {
                let id = entry.file_name().into_string().ok()?;
                let found = is_id(&id).then(|| read_one(&entry.path(), &id).ok());
                found.flatten()
            })
            .fold(Staged::default(), |total, (attachment, _)| Staged {
                files: total.files + 1,
                bytes: total.bytes.saturating_add(attachment.size),
            })
    }

    /// Refuses an upload of `size` bytes that would take the uploads not yet
    /// sent past their room ([`MAX_STAGED_FILES`], [`MAX_STAGED_BYTES`]).
    fn check_room(&self, size: u64) -> Result<()> {
        let now = self.staged_total();
        if now.files >= self.room.files || now.bytes.saturating_add(size) > self.room.bytes {
            return Err(Error::Conflict(format!(
                "{} uploads wait to be sent ({}), and at most {} files and {} wait at once: \
                 send them or remove some first",
                now.files,
                megabytes(now.bytes),
                self.room.files,
                megabytes(self.room.bytes)
            )));
        }
        Ok(())
    }

    fn staged_dir(&self, id: &str) -> PathBuf {
        self.home.uploads_dir().join(id)
    }

    fn session_dir(&self, session_id: &str, id: &str) -> PathBuf {
        self.home.attachments_dir(session_id).join(id)
    }

    /// Checks `bytes` and keeps them until they are sent or forgotten.
    /// Uploads left over for a day are removed on the way.
    pub fn stage(&self, raw_name: &str, bytes: &[u8], now: SystemTime) -> Result<Attachment> {
        let size = u64::try_from(bytes.len()).unwrap_or(u64::MAX);
        if size > MAX_FILE_BYTES {
            return Err(Error::Invalid(format!(
                "a file can be at most {} MB",
                MAX_FILE_BYTES / 1024 / 1024
            )));
        }
        let content_type = classify(bytes)?;
        // A lock poisoned by a panic elsewhere guards nothing broken: the disk is the state.
        let _room = self
            .staging
            .lock()
            .unwrap_or_else(std::sync::PoisonError::into_inner);
        self.sweep(now);
        self.check_room(size)?;
        let id = Ulid::generate().to_string();
        let name = sanitize_name(raw_name);
        let dir = self.staged_dir(&id);
        std::fs::create_dir_all(&dir)?;
        std::fs::write(dir.join(&name), bytes)?;
        Ok(Attachment {
            id,
            name,
            content_type: content_type.to_owned(),
            size,
        })
    }

    /// Removes the uploads staged longer than [`STAGED_FOR`]. Best effort; run
    /// on every upload and when the server starts.
    pub fn sweep(&self, now: SystemTime) {
        let Ok(entries) = std::fs::read_dir(self.home.uploads_dir()) else {
            return;
        };
        for entry in entries.flatten() {
            let modified = entry.metadata().and_then(|meta| meta.modified());
            let old = modified
                .ok()
                .and_then(|at| now.duration_since(at).ok())
                .is_some_and(|age| age > STAGED_FOR);
            if old {
                let _ = std::fs::remove_dir_all(entry.path());
            }
        }
    }

    /// Forgets a staged upload.
    pub fn unstage(&self, id: &str) -> Result<()> {
        if !is_id(id) {
            return Err(not_found(id));
        }
        match std::fs::remove_dir_all(self.staged_dir(id)) {
            Ok(()) => Ok(()),
            Err(err) if err.kind() == std::io::ErrorKind::NotFound => Err(not_found(id)),
            Err(err) => Err(err.into()),
        }
    }

    /// The staged uploads `ids` names, checked against the limits of one
    /// message, without moving them yet.
    pub fn staged(&self, ids: &[String]) -> Result<Vec<Attachment>> {
        if ids.len() > MAX_MESSAGE_FILES {
            return Err(Error::Invalid(format!(
                "a message can carry at most {MAX_MESSAGE_FILES} files"
            )));
        }
        let mut found: Vec<Attachment> = Vec::with_capacity(ids.len());
        for id in ids {
            if found.iter().any(|seen| &seen.id == id) {
                return Err(Error::Invalid(format!("attachment {id} is named twice")));
            }
            let missing = || Error::Invalid(format!("unknown attachment {id}: upload it again"));
            if !is_id(id) {
                return Err(missing());
            }
            let (attachment, _) = read_one(&self.staged_dir(id), id).map_err(|_| missing())?;
            found.push(attachment);
        }
        let total: u64 = found.iter().map(|attachment| attachment.size).sum();
        if total > MAX_MESSAGE_BYTES {
            return Err(Error::Invalid(format!(
                "the files of one message can weigh at most {} MB together",
                MAX_MESSAGE_BYTES / 1024 / 1024
            )));
        }
        Ok(found)
    }

    /// Moves staged uploads into the session's folder. One that is no
    /// longer staged (sent meanwhile by another message) is `Invalid`.
    pub fn take(&self, session_id: &str, attachments: &[Attachment]) -> Result<()> {
        for attachment in attachments {
            let to = self.session_dir(session_id, &attachment.id);
            make_parent(&to)?;
            std::fs::rename(self.staged_dir(&attachment.id), to).map_err(|_| {
                Error::Invalid(format!(
                    "unknown attachment {}: upload it again",
                    attachment.id
                ))
            })?;
        }
        Ok(())
    }

    /// Stages again the files of a message the user took back, so that the
    /// next message can carry them. Returns those still there: one deleted
    /// since is left out.
    pub fn give_back(&self, session_id: &str, attachments: &[Attachment]) -> Vec<Attachment> {
        attachments
            .iter()
            .filter(|attachment| {
                let to = self.staged_dir(&attachment.id);
                is_id(&attachment.id)
                    && make_parent(&to).is_ok()
                    && std::fs::rename(self.session_dir(session_id, &attachment.id), to).is_ok()
            })
            .cloned()
            .collect()
    }

    /// The absolute path of a file of the session, as the agent is told it.
    pub fn path(&self, session_id: &str, attachment: &Attachment) -> PathBuf {
        self.session_dir(session_id, &attachment.id)
            .join(&attachment.name)
    }

    /// One attachment of the session, with its path.
    pub fn find(&self, session_id: &str, id: &str) -> Result<(Attachment, PathBuf)> {
        if !is_id(id) {
            return Err(not_found(id));
        }
        read_one(&self.session_dir(session_id, id), id)
    }

    /// Removes one attachment of the session.
    pub fn delete(&self, session_id: &str, id: &str) -> Result<()> {
        self.find(session_id, id)?;
        std::fs::remove_dir_all(self.session_dir(session_id, id))?;
        Ok(())
    }

    /// Every attachment the session still has, by id (by time, to the millisecond).
    pub fn list(&self, session_id: &str) -> Vec<Attachment> {
        let Ok(entries) = std::fs::read_dir(self.home.attachments_dir(session_id)) else {
            return Vec::new();
        };
        let mut found: Vec<Attachment> = entries
            .flatten()
            .filter_map(|entry| {
                let id = entry.file_name().into_string().ok()?;
                let found = is_id(&id).then(|| read_one(&entry.path(), &id).ok());
                found.flatten().map(|(attachment, _)| attachment)
            })
            .collect();
        // ULIDs sort by time.
        found.sort_by(|a, b| a.id.cmp(&b.id));
        found
    }
}

/// Creates the folder an attachment's folder is moved into.
fn make_parent(to: &Path) -> std::io::Result<()> {
    match to.parent() {
        Some(parent) => std::fs::create_dir_all(parent),
        None => Ok(()),
    }
}

/// The one file in an attachment's folder.
fn read_one(dir: &Path, id: &str) -> Result<(Attachment, PathBuf)> {
    let entry = std::fs::read_dir(dir)
        .map_err(|_| not_found(id))?
        .flatten()
        .find(|entry| entry.file_type().is_ok_and(|kind| kind.is_file()))
        .ok_or_else(|| not_found(id))?;
    let path = entry.path();
    let size = entry.metadata()?.len();
    let mut head = [0_u8; 16];
    let read = {
        use std::io::Read;
        std::fs::File::open(&path)?.read(&mut head)?
    };
    let attachment = Attachment {
        id: id.to_owned(),
        name: entry.file_name().to_string_lossy().into_owned(),
        content_type: served_type(&head[..read]).to_owned(),
        size,
    };
    Ok((attachment, path))
}

#[cfg(test)]
mod tests {
    use tempfile::TempDir;

    use super::*;

    const PNG: &[u8] = b"\x89PNG\r\n\x1a\n\0\0\0\rIHDR";

    fn store() -> (TempDir, AttachmentStore) {
        let dir = TempDir::new().unwrap();
        let store = AttachmentStore::new(Home::new(dir.path()));
        (dir, store)
    }

    #[test]
    fn names_are_one_safe_segment() {
        for (raw, expected) in [
            ("report.pdf", "report.pdf"),
            ("../../etc/passwd", "passwd"),
            ("C:\\Users\\me\\shot 1.png", "shot 1.png"),
            (".bashrc", "bashrc"),
            ("..", "file"),
            ("", "file"),
            ("  .hidden ", "hidden"),
            ("a<b>c|d?.txt", "a_b_c_d_.txt"),
            ("naïve résumé.md", "naïve résumé.md"),
            ("line\nbreak\0.txt", "line_break_.txt"),
            ("dir/", "file"),
        ] {
            assert_eq!(sanitize_name(raw), expected, "{raw:?}");
        }
        let long = format!("{}.tar.gz", "x".repeat(300));
        let cut = sanitize_name(&long);
        assert_eq!(cut.len(), NAME_LIMIT);
        assert!(cut.ends_with(".gz"), "{cut}");
        let no_extension = "y".repeat(300);
        assert_eq!(sanitize_name(&no_extension).len(), NAME_LIMIT);
        // Wide characters are cut by bytes, on a character boundary.
        let wide = format!("{}.png", "字".repeat(200));
        let cut = sanitize_name(&wide);
        assert!(cut.len() <= NAME_LIMIT && cut.ends_with("字.png"), "{cut}");
    }

    #[test]
    fn files_are_recognised_by_their_bytes_not_their_name() {
        assert_eq!(classify(PNG).unwrap(), "image/png");
        assert_eq!(classify(b"\xff\xd8\xff\xe0rest").unwrap(), "image/jpeg");
        assert_eq!(classify(b"GIF89a....").unwrap(), "image/gif");
        assert_eq!(classify(b"GIF87a....").unwrap(), "image/gif");
        assert_eq!(classify(b"RIFF\0\0\0\0WEBPVP8 ").unwrap(), "image/webp");
        assert_eq!(classify(b"%PDF-1.7\n").unwrap(), "application/pdf");
        assert_eq!(classify(b"fn main() {}\n").unwrap(), TEXT_TYPE);
        // An SVG or a page is text: it is never served as something that runs.
        assert_eq!(classify(b"<svg onload=alert(1)>").unwrap(), TEXT_TYPE);
        assert_eq!(classify(b"<html><script>x</script>").unwrap(), TEXT_TYPE);
        for refused in [
            &b""[..],
            b"\x7fELF\x02\x01\x01\0",
            b"text\0with nul",
            b"\xc3\x28",
        ] {
            assert!(
                matches!(classify(refused), Err(Error::Invalid(_))),
                "{refused:?}"
            );
        }
        // RIFF without WEBP is not an image.
        assert!(classify(b"RIFF\0\0\0\0WAVEfmt\xff").is_err());
    }

    #[test]
    fn ids_are_ulids_and_nothing_else() {
        let id = Ulid::generate().to_string();
        assert!(is_id(&id));
        for bad in [
            "",
            "..",
            "../x",
            "01ARZ3NDEKTSV4RRFFQ69G5FA",
            "01arz3ndektsv4rrffq69g5fav",
            "01ARZ3NDEKTSV4RRFFQ69G5FA/",
        ] {
            assert!(!is_id(bad), "{bad}");
        }
    }

    #[test]
    fn the_files_of_a_message_taken_back_are_staged_again_but_a_deleted_one() {
        let (_dir, store) = store();
        let now = SystemTime::now();
        let kept = store.stage("shot.png", PNG, now).unwrap();
        let deleted = store.stage("notes.md", b"# hi\n", now).unwrap();
        let sent = vec![kept.clone(), deleted.clone()];
        store.take("s1", &sent).unwrap();
        store.delete("s1", &deleted.id).unwrap();

        assert_eq!(store.give_back("s1", &sent), vec![kept.clone()]);
        // Out of the session, staged as before: a message can carry it again.
        assert!(store.list("s1").is_empty());
        assert_eq!(
            store.staged(std::slice::from_ref(&kept.id)).unwrap(),
            vec![kept]
        );
    }

    #[test]
    fn a_staged_file_is_sent_found_listed_and_deleted() {
        let (_dir, store) = store();
        let now = SystemTime::now();
        let staged = store.stage("../shot.png", PNG, now).unwrap();
        assert_eq!(staged.name, "shot.png");
        assert_eq!(staged.content_type, "image/png");
        assert_eq!(staged.size, PNG.len() as u64);
        let text = store.stage("notes.md", b"# hi\n", now).unwrap();

        let ids = vec![staged.id.clone(), text.id.clone()];
        let found = store.staged(&ids).unwrap();
        assert_eq!(found, vec![staged.clone(), text.clone()]);
        store.take("s1", &found).unwrap();
        // Gone from staging, in the session.
        assert!(store.staged(&ids).is_err());
        let (back, path) = store.find("s1", &staged.id).unwrap();
        assert_eq!(back, staged);
        assert_eq!(path, store.path("s1", &staged));
        assert_eq!(std::fs::read(&path).unwrap(), PNG);
        let mut both = vec![staged.clone(), text.clone()];
        both.sort_by(|a, b| a.id.cmp(&b.id));
        assert_eq!(store.list("s1"), both);
        assert!(matches!(
            store.find("s2", &staged.id),
            Err(Error::Missing(_))
        ));

        store.delete("s1", &staged.id).unwrap();
        assert!(matches!(
            store.find("s1", &staged.id),
            Err(Error::Missing(_))
        ));
        assert!(matches!(
            store.delete("s1", &staged.id),
            Err(Error::Missing(_))
        ));
        assert_eq!(store.list("s1"), vec![text]);
        assert!(store.find("s1", "../../calin.db").is_err());
    }

    #[test]
    fn the_limits_of_a_file_and_of_a_message() {
        let (_dir, store) = store();
        let now = SystemTime::now();
        let big = vec![b'a'; usize::try_from(MAX_FILE_BYTES).unwrap() + 1];
        assert!(matches!(
            store.stage("big.txt", &big, now),
            Err(Error::Invalid(_))
        ));
        let ids: Vec<String> = (0..=MAX_MESSAGE_FILES)
            .map(|i| store.stage(&format!("{i}.txt"), b"x", now).unwrap().id)
            .collect();
        let Err(Error::Invalid(message)) = store.staged(&ids) else {
            panic!("eleven files must be refused");
        };
        assert!(message.contains("at most 10"), "{message}");
        assert!(store.staged(&ids[..2]).is_ok());
        let twice = vec![ids[0].clone(), ids[0].clone()];
        assert!(matches!(store.staged(&twice), Err(Error::Invalid(_))));
        let unknown = vec!["nope".to_owned()];
        assert!(matches!(store.staged(&unknown), Err(Error::Invalid(_))));

        // Three files of 20 MB weigh more than 50 MB together.
        let heavy = vec![b'a'; usize::try_from(MAX_FILE_BYTES).unwrap()];
        let heavy_ids: Vec<String> = (0..3)
            .map(|i| store.stage(&format!("h{i}.txt"), &heavy, now).unwrap().id)
            .collect();
        let Err(Error::Invalid(message)) = store.staged(&heavy_ids) else {
            panic!("60 MB must be refused");
        };
        assert!(message.contains("50 MB"), "{message}");
    }

    #[test]
    fn uploads_not_sent_have_a_room_of_their_own() {
        let (_dir, mut store) = store();
        store.room = Staged {
            files: 3,
            bytes: 10,
        };
        let now = SystemTime::now();
        let a = store.stage("a.txt", b"aaaa", now).unwrap();
        store.stage("b.txt", b"bbbb", now).unwrap();
        assert_eq!(store.staged_total(), Staged { files: 2, bytes: 8 });
        // Three bytes more would make 11: refused, and nothing is written.
        let Err(Error::Conflict(message)) = store.stage("c.txt", b"ccc", now) else {
            panic!("past the room in bytes must be refused");
        };
        assert!(
            message.contains("2 uploads wait") && message.contains("send them"),
            "{message}"
        );
        store.stage("c.txt", b"c", now).unwrap();
        // Nine bytes of ten: room for one more byte, but not for a fourth file.
        assert!(matches!(
            store.stage("d.txt", b"d", now),
            Err(Error::Conflict(_))
        ));
        assert_eq!(store.staged_total().files, 3);
        // Forgetting one, or sending it, makes room again.
        store.unstage(&a.id).unwrap();
        store.stage("d.txt", b"d", now).unwrap();
        // Uploads a day old are swept first, so they never hold the room.
        let later = now + STAGED_FOR + Duration::from_secs(60);
        store.stage("e.txt", b"eeeeeeeee", later).unwrap();
        assert_eq!(store.staged_total(), Staged { files: 1, bytes: 9 });
        assert_eq!(megabytes(1), "1 MB");
    }

    #[test]
    fn uploads_never_sent_are_swept_after_a_day_and_can_be_forgotten() {
        let (_dir, store) = store();
        let then = SystemTime::now();
        let old = store.stage("old.txt", b"old", then).unwrap();
        let kept = store.stage("kept.txt", b"kept", then).unwrap();
        store.unstage(&kept.id).unwrap();
        assert!(matches!(store.unstage(&kept.id), Err(Error::Missing(_))));
        assert!(matches!(store.unstage(".."), Err(Error::Missing(_))));
        let later = then + STAGED_FOR + Duration::from_secs(60);
        store.stage("new.txt", b"new", later).unwrap();
        assert!(store.staged(std::slice::from_ref(&old.id)).is_err());
    }
}
