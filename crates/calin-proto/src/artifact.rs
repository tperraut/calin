use serde::{Deserialize, Serialize};
use ts_rs::TS;

/// What an artifact is, by its file name (design spec, "Artifacts").
#[derive(Serialize, Deserialize, TS, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
#[ts(export)]
pub enum ArtifactKind {
    /// `.md`, `.markdown`: a report, a plan.
    Markdown,
    /// `.html`, `.htm`: a page, such as an archify graph.
    Html,
    /// `.svg`.
    Svg,
    /// `.png`, `.jpg`, `.jpeg`, `.gif`, `.webp`.
    Image,
}

impl ArtifactKind {
    /// The kind and the `Content-Type` of the file called `name`, from its
    /// extension alone, in any letter case.
    fn lookup(name: &str) -> Option<(Self, &'static str)> {
        let (_, extension) = name.rsplit_once('.')?;
        Some(match extension.to_ascii_lowercase().as_str() {
            "md" | "markdown" => (Self::Markdown, "text/plain; charset=utf-8"),
            "html" | "htm" => (Self::Html, "text/html; charset=utf-8"),
            "svg" => (Self::Svg, "image/svg+xml"),
            "png" => (Self::Image, "image/png"),
            "jpg" | "jpeg" => (Self::Image, "image/jpeg"),
            "gif" => (Self::Image, "image/gif"),
            "webp" => (Self::Image, "image/webp"),
            _ => return None,
        })
    }

    /// The kind of the file called `name`, or `None` when it is not one the
    /// Artifacts view shows.
    pub fn of(name: &str) -> Option<Self> {
        Self::lookup(name).map(|(kind, _)| kind)
    }

    /// The `Content-Type` the file is served with: fixed by the extension,
    /// never taken from the file.
    pub fn content_type(name: &str) -> Option<&'static str> {
        Self::lookup(name).map(|(_, content_type)| content_type)
    }
}

/// A file a session produced that the Artifacts view shows. It names the
/// file by where it lives, never by an absolute path.
#[derive(Serialize, Deserialize, TS, Clone, Debug, PartialEq, Eq)]
#[ts(export)]
pub struct Artifact {
    /// The session whose files these are: the task's own, or one it dispatched.
    pub session_id: String,
    pub session_title: String,
    /// The repo of that session the file is in. Absent for the session's own
    /// work folder, where a session with no repo works.
    pub session_repo_id: Option<String>,
    /// The repo's name; absent with `session_repo_id`.
    pub repo: Option<String>,
    /// Relative to the repo root (or the work folder), with `/` separators.
    pub path: String,
    pub kind: ArtifactKind,
    /// Bytes.
    #[ts(type = "number")]
    pub size: u64,
    /// Last modification, in Unix milliseconds.
    #[ts(type = "number")]
    pub modified: i64,
    /// Meant for the user to open; `false` for any other file the agents left
    /// (workspace spec, section 7).
    #[serde(default)]
    pub for_user: bool,
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn the_extension_decides_the_kind_in_any_letter_case() {
        for (name, kind) in [
            ("plan.md", Some(ArtifactKind::Markdown)),
            ("graph.HTML", Some(ArtifactKind::Html)),
            ("a.b.svg", Some(ArtifactKind::Svg)),
            ("shot.JpEg", Some(ArtifactKind::Image)),
            ("shot.webp", Some(ArtifactKind::Image)),
            ("notes.txt", None),
            ("script.js", None),
            ("md", None),
            (".env", None),
        ] {
            assert_eq!(ArtifactKind::of(name), kind, "{name}");
        }
    }

    #[test]
    fn markdown_is_served_as_text_and_a_page_as_html() {
        assert_eq!(
            ArtifactKind::content_type("a.md"),
            Some("text/plain; charset=utf-8")
        );
        assert_eq!(
            ArtifactKind::content_type("a.htm"),
            Some("text/html; charset=utf-8")
        );
        assert_eq!(ArtifactKind::content_type("a.exe"), None);
    }
}
