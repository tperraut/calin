use serde::{Deserialize, Serialize};
use ts_rs::TS;

/// A file the user gave the agent with a message (workspace spec, section 1).
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct Attachment {
    /// ULID.
    pub id: String,
    /// The file name, sanitised: one path segment, safe characters only.
    pub name: String,
    /// What the server recognised the bytes as, never what the browser
    /// claimed: `image/png`, `image/jpeg`, `image/gif`, `image/webp`,
    /// `application/pdf` or `text/plain; charset=utf-8`.
    pub content_type: String,
    /// In bytes.
    #[ts(type = "number")]
    pub size: u64,
}

impl Attachment {
    /// True for the types the transcript shows as a picture.
    pub fn is_image(&self) -> bool {
        self.content_type.starts_with("image/")
    }
}
