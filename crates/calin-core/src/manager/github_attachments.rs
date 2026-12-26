use std::collections::HashMap;
use std::sync::{Arc, Mutex, PoisonError, Weak};

use calin_git::AttachmentId;
use tokio::sync::OnceCell;

use super::{SessionManager, samples};
use crate::attachments::signature_type;
use crate::error::{Error, Result};

type Image = (&'static str, Arc<[u8]>);
type Download = OnceCell<Option<Image>>;
pub(super) type Downloads = Mutex<HashMap<AttachmentId, Weak<Download>>>;

impl SessionManager {
    pub async fn github_attachment(&self, id: &str) -> Result<Image> {
        let id = AttachmentId::parse(id)
            .ok_or_else(|| Error::Invalid("expected a GitHub attachment UUID".into()))?;
        if self.inner.registry.dry_run() {
            return Ok(("image/svg+xml", samples::ATTACHMENT.into()));
        }
        let download = {
            let mut active = self
                .inner
                .github_attachments
                .lock()
                .unwrap_or_else(PoisonError::into_inner);
            active.retain(|_, entry| entry.strong_count() > 0);
            let entry = active.entry(id.clone()).or_default();
            entry.upgrade().unwrap_or_else(|| {
                let download = Arc::new(Download::new());
                *entry = Arc::downgrade(&download);
                download
            })
        };
        download
            .get_or_init(|| self.download_image(id))
            .await
            .clone()
            .ok_or_else(|| Error::Missing("GitHub image unavailable".into()))
    }

    async fn download_image(&self, id: AttachmentId) -> Option<Image> {
        let slot = self
            .inner
            .attachment_slots
            .clone()
            .acquire_owned()
            .await
            .ok()?;
        if self.inner.board.paused() {
            return None;
        }
        let github = self.inner.github.clone();
        tokio::task::spawn_blocking(move || {
            let _slot = slot;
            let bytes = github.attachment(&id)?;
            Some((image_type(&bytes)?, bytes.into()))
        })
        .await
        .ok()?
    }
}

fn image_type(bytes: &[u8]) -> Option<&'static str> {
    if let Some(kind) = signature_type(bytes) {
        return kind.starts_with("image/").then_some(kind);
    }
    let text = std::str::from_utf8(bytes)
        .ok()?
        .trim_start_matches('\u{feff}')
        .trim_start();
    let xml = if text.starts_with("<?xml ") {
        text.split_once("?>")?.1.trim_start()
    } else {
        text
    };
    let mut root = skip_comments(xml)?;
    if let Some(declaration) = root.strip_prefix("<!DOCTYPE svg") {
        let (doctype, after) = declaration.split_once('>')?;
        if (!doctype.is_empty() && !doctype.starts_with(char::is_whitespace))
            || doctype.contains(['[', '<'])
        {
            return None;
        }
        root = skip_comments(after.trim_start())?;
    }
    let rest = root.strip_prefix("<svg")?;
    (rest.starts_with(char::is_whitespace) || rest.starts_with('>') || rest.starts_with("/>"))
        .then_some("image/svg+xml")
}

fn skip_comments(mut text: &str) -> Option<&str> {
    while let Some(comment) = text.strip_prefix("<!--") {
        text = comment.split_once("-->")?.1.trim_start();
    }
    Some(text)
}
