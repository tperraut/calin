//! The unified diff `gh pr diff` prints, split into one entry per file. Everything in it is
//! outside input: paths and lines are kept as text and never used to reach the disk.

use calin_proto::{ChangeStatus, PullRequestDiff, PullRequestFileDiff};

/// More changed files than this are not listed: the diff is cut and says so.
pub const MAX_DIFF_FILES: usize = 200;
/// More patch text than this (all files together) is not kept: the diff is cut and says so.
pub const MAX_DIFF_BYTES: usize = 1024 * 1024;

/// What is known of the file whose section is being read.
#[derive(Default)]
struct Section {
    header: String,
    old: Option<String>,
    new: Option<String>,
    renamed_from: Option<String>,
    renamed_to: Option<String>,
    added_file: bool,
    deleted_file: bool,
    binary: bool,
    patch: String,
    added: u32,
    removed: u32,
}

impl Section {
    fn into_file(self) -> PullRequestFileDiff {
        let status = if self.renamed_from.is_some() {
            ChangeStatus::Renamed
        } else if self.added_file {
            ChangeStatus::Added
        } else if self.deleted_file {
            ChangeStatus::Deleted
        } else {
            ChangeStatus::Modified
        };
        let path = self
            .renamed_to
            .or(self.new)
            .or(self.old)
            .or_else(|| header_path(&self.header))
            .unwrap_or_else(|| self.header.clone());
        PullRequestFileDiff {
            path,
            old_path: self.renamed_from,
            status,
            added: self.added,
            removed: self.removed,
            binary: self.binary,
            patch: self.patch,
        }
    }
}

/// The diff of `text`, a unified patch, within the default limits.
pub fn parse_pull_request_diff(text: &str) -> PullRequestDiff {
    parse_patch(text, MAX_DIFF_FILES, MAX_DIFF_BYTES)
}

/// Splits `text` into files. At most `max_files` files and `max_bytes` bytes of patch text are
/// kept; the first file that does not fit, and every one after it, is left out (`truncated`).
fn parse_patch(text: &str, max_files: usize, max_bytes: usize) -> PullRequestDiff {
    let mut diff = PullRequestDiff {
        files: Vec::new(),
        truncated: false,
    };
    let mut kept = 0;
    let mut section: Option<Section> = None;
    // Lines of the current hunk still to read, on the old and the new side. A line inside a hunk
    // is content whatever it starts with, so the counts tell a removed `-- x` from a header.
    let (mut old_left, mut new_left) = (0_u32, 0_u32);
    // Closes the section; false once a limit is reached.
    let mut close = |section: Option<Section>, diff: &mut PullRequestDiff| -> bool {
        let Some(section) = section else { return true };
        let file = section.into_file();
        if diff.files.len() >= max_files || kept + file.patch.len() > max_bytes {
            diff.truncated = true;
            return false;
        }
        kept += file.patch.len();
        diff.files.push(file);
        true
    };
    for line in text.lines() {
        // Content starts with a space, `+`, `-` or `\`; a hunk whose counts promise more than
        // the patch has ends at the first line that is none of them.
        if !matches!(line.chars().next(), None | Some(' ' | '+' | '-' | '\\')) {
            (old_left, new_left) = (0, 0);
        }
        if old_left > 0 || new_left > 0 {
            let Some(current) = section.as_mut() else {
                continue;
            };
            match line.chars().next() {
                Some('-') => {
                    old_left = old_left.saturating_sub(1);
                    current.removed += 1;
                }
                Some('+') => {
                    new_left = new_left.saturating_sub(1);
                    current.added += 1;
                }
                Some('\\') => {}
                // A space, or a blank line from a tool that trimmed it.
                _ => {
                    old_left = old_left.saturating_sub(1);
                    new_left = new_left.saturating_sub(1);
                }
            }
            current.patch.push_str(line);
            current.patch.push('\n');
            continue;
        }
        if let Some(header) = line.strip_prefix("diff --git ") {
            if !close(section.take(), &mut diff) {
                return diff;
            }
            section = Some(Section {
                header: header.to_owned(),
                ..Section::default()
            });
            continue;
        }
        let Some(current) = section.as_mut() else {
            continue;
        };
        if line.starts_with("@@ ") {
            if let Some((old, new)) = hunk_counts(line) {
                (old_left, new_left) = (old, new);
                current.patch.push_str(line);
                current.patch.push('\n');
            }
        } else if line.starts_with('\\') && !current.patch.is_empty() {
            // "\ No newline at end of file" after the last line of a hunk.
            current.patch.push_str(line);
            current.patch.push('\n');
        } else if line.starts_with("new file mode") {
            current.added_file = true;
        } else if line.starts_with("deleted file mode") {
            current.deleted_file = true;
        } else if let Some(from) = line.strip_prefix("rename from ") {
            current.renamed_from = Some(unquote(from));
        } else if let Some(to) = line.strip_prefix("rename to ") {
            current.renamed_to = Some(unquote(to));
        } else if let Some(old) = line.strip_prefix("--- ") {
            current.old = side_path(old, "a/");
        } else if let Some(new) = line.strip_prefix("+++ ") {
            current.new = side_path(new, "b/");
        } else if line.starts_with("Binary files ") || line.starts_with("GIT binary patch") {
            current.binary = true;
        }
    }
    close(section, &mut diff);
    diff
}

/// The line counts of `@@ -12,5 +12,7 @@ context`; a count left out is one line.
fn hunk_counts(line: &str) -> Option<(u32, u32)> {
    let mut parts = line.strip_prefix("@@ -")?.split(' ');
    let old = parts.next()?;
    let new = parts.next()?.strip_prefix('+')?;
    let count = |range: &str| match range.split_once(',') {
        Some((_, count)) => count.parse().ok(),
        None => Some(1),
    };
    Some((count(old)?, count(new)?))
}

/// The path of a `---` or `+++` line, without its `a/` or `b/`; `None` for `/dev/null`.
fn side_path(text: &str, prefix: &str) -> Option<String> {
    let text = unquote(text);
    if text == "/dev/null" {
        return None;
    }
    Some(text.strip_prefix(prefix).unwrap_or(&text).to_owned())
}

/// The path of `a/P b/P`, the header of a file that was not renamed: the two halves are alike, so
/// the middle is found by length. Falls back to the last ` b/` for any other shape.
fn header_path(header: &str) -> Option<String> {
    if let Some(body) = header.strip_prefix("a/") {
        let length = body.len().checked_sub(3)?;
        if length % 2 == 0 {
            let (path, rest) = (body.get(..length / 2)?, body.get(length / 2..)?);
            if rest.strip_prefix(" b/") == Some(path) {
                return Some(path.to_owned());
            }
        }
    }
    if let Some(at) = header.rfind(" \"b/") {
        return Some(unquote(&header[at + 1..]).strip_prefix("b/")?.to_owned());
    }
    header.rsplit_once(" b/").map(|(_, path)| path.to_owned())
}

/// A path as git prints it: plain (git ends one with a space in it by a tab), or in double
/// quotes with C escapes, bytes in octal.
fn unquote(text: &str) -> String {
    let Some(inner) = text
        .strip_prefix('"')
        .and_then(|rest| rest.strip_suffix('"'))
    else {
        return text.trim_end_matches('\t').to_owned();
    };
    let mut bytes = Vec::with_capacity(inner.len());
    let mut chars = inner.bytes().peekable();
    while let Some(byte) = chars.next() {
        if byte != b'\\' {
            bytes.push(byte);
            continue;
        }
        match chars.next() {
            Some(b'n') => bytes.push(b'\n'),
            Some(b't') => bytes.push(b'\t'),
            Some(digit @ b'0'..=b'7') => {
                let mut value = u32::from(digit - b'0');
                for _ in 0..2 {
                    match chars.next_if(|next| (b'0'..=b'7').contains(next)) {
                        Some(next) => value = value * 8 + u32::from(next - b'0'),
                        None => break,
                    }
                }
                bytes.push(u8::try_from(value & 0xff).unwrap_or(b'?'));
            }
            Some(other) => bytes.push(other),
            None => {}
        }
    }
    String::from_utf8_lossy(&bytes).into_owned()
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The shape `gh pr diff` printed for a real pull request on 2026-12-11: a modified file, a
    /// new file, then a deleted one, a rename with edits and a binary file written by hand after
    /// the same pattern (`git diff` headers).
    const PATCH: &str = "\
diff --git a/src/a.rs b/src/a.rs
index cbdf07e2..3116254b 100644
--- a/src/a.rs
+++ b/src/a.rs
@@ -1,3 +1,3 @@
 keep
-old
+new
 end
diff --git a/src/new.rs b/src/new.rs
new file mode 100644
index 00000000..acd19bcc
--- /dev/null
+++ b/src/new.rs
@@ -0,0 +1,2 @@
+one
+two
\\ No newline at end of file
diff --git a/gone.txt b/gone.txt
deleted file mode 100644
index acd19bcc..00000000
--- a/gone.txt
+++ /dev/null
@@ -1 +0,0 @@
-bye
diff --git a/before.rs b/after.rs
similarity index 80%
rename from before.rs
rename to after.rs
index 1111111..2222222 100644
--- a/before.rs
+++ b/after.rs
@@ -1,2 +1,2 @@
-- a removed line that looks like a header
+kept
 same
diff --git a/logo.png b/logo.png
index 1111111..2222222 100644
Binary files a/logo.png and b/logo.png differ
";

    fn parsed() -> PullRequestDiff {
        parse_patch(PATCH, MAX_DIFF_FILES, MAX_DIFF_BYTES)
    }

    #[test]
    fn each_file_has_its_path_status_counts_and_patch() {
        let diff = parsed();
        assert!(!diff.truncated);
        let rows: Vec<_> = diff
            .files
            .iter()
            .map(|file| {
                (
                    file.path.as_str(),
                    file.status,
                    file.added,
                    file.removed,
                    file.binary,
                )
            })
            .collect();
        assert_eq!(
            rows,
            [
                ("src/a.rs", ChangeStatus::Modified, 1, 1, false),
                ("src/new.rs", ChangeStatus::Added, 2, 0, false),
                ("gone.txt", ChangeStatus::Deleted, 0, 1, false),
                ("after.rs", ChangeStatus::Renamed, 1, 1, false),
                ("logo.png", ChangeStatus::Modified, 0, 0, true),
            ]
        );
        assert_eq!(diff.files[3].old_path.as_deref(), Some("before.rs"));
        assert_eq!(
            diff.files[0].patch,
            "@@ -1,3 +1,3 @@\n keep\n-old\n+new\n end\n"
        );
        // The marker after the last line is part of the file's patch.
        assert!(
            diff.files[1]
                .patch
                .ends_with("+two\n\\ No newline at end of file\n")
        );
        // Binary files list without content.
        assert_eq!(diff.files[4].patch, "");
    }

    #[test]
    fn a_line_inside_a_hunk_is_content_whatever_it_starts_with() {
        let diff = parsed();
        // `-- a removed line…` is a removed line, not a `---` header; the next file is not lost.
        assert!(diff.files[3].patch.contains("\n-- a removed line"));
        assert_eq!(diff.files.len(), 5);
        let sneaky = "\
diff --git a/x b/x
--- a/x
+++ b/x
@@ -1 +1,2 @@
 diff --git a/evil b/evil
+more
";
        let diff = parse_patch(sneaky, MAX_DIFF_FILES, MAX_DIFF_BYTES);
        assert_eq!(diff.files.len(), 1);
        assert_eq!(diff.files[0].path, "x");
        assert_eq!((diff.files[0].added, diff.files[0].removed), (1, 0));
    }

    #[test]
    fn paths_with_spaces_quotes_and_non_ascii_letters_read_back() {
        let patch = "\
diff --git a/my file.txt b/my file.txt
index 1..2 100644
Binary files a/my file.txt and b/my file.txt differ
diff --git \"a/caf\\303\\251.txt\" \"b/caf\\303\\251.txt\"
index 1..2 100644
Binary files \"a/caf\\303\\251.txt\" and \"b/caf\\303\\251.txt\" differ
diff --git a/sp ace.txt b/sp ace.txt
index 1..2 100644
--- a/sp ace.txt\t
+++ b/sp ace.txt\t
@@ -1 +1 @@
-a
+b
";
        let paths: Vec<_> = parse_patch(patch, 10, 1000)
            .files
            .into_iter()
            .map(|file| file.path)
            .collect();
        assert_eq!(paths, ["my file.txt", "café.txt", "sp ace.txt"]);
    }

    #[test]
    fn a_hunk_that_promises_more_lines_than_it_has_does_not_swallow_the_next_file() {
        let patch = "\
diff --git a/x b/x
--- a/x
+++ b/x
@@ -1,9 +1,9 @@
-a
+b
diff --git a/y b/y
--- a/y
+++ b/y
@@ -1 +1 @@
-c
+d
";
        let diff = parse_patch(patch, 10, 1000);
        let paths: Vec<_> = diff.files.iter().map(|file| file.path.as_str()).collect();
        assert_eq!(paths, ["x", "y"]);
        assert_eq!((diff.files[1].added, diff.files[1].removed), (1, 1));
    }

    #[test]
    fn a_change_of_mode_alone_is_a_modified_file_without_lines() {
        let patch = "diff --git a/run.sh b/run.sh\nold mode 100644\nnew mode 100755\n";
        let diff = parse_patch(patch, 10, 1000);
        assert_eq!(diff.files.len(), 1);
        assert_eq!(diff.files[0].path, "run.sh");
        assert_eq!(diff.files[0].patch, "");
        assert!(!diff.files[0].binary);
    }

    #[test]
    fn more_files_than_the_cap_are_left_out_and_the_diff_says_so() {
        let diff = parse_patch(PATCH, 2, MAX_DIFF_BYTES);
        let paths: Vec<_> = diff.files.iter().map(|file| file.path.as_str()).collect();
        assert_eq!(paths, ["src/a.rs", "src/new.rs"]);
        assert!(diff.truncated);
        // Exactly as many as the cap is not a cut.
        assert!(!parse_patch(PATCH, 5, MAX_DIFF_BYTES).truncated);
    }

    #[test]
    fn more_patch_text_than_the_cap_is_left_out_from_the_first_file_that_does_not_fit() {
        let first = parsed().files[0].patch.len();
        let diff = parse_patch(PATCH, MAX_DIFF_FILES, first + 10);
        assert_eq!(diff.files.len(), 1);
        assert!(diff.truncated);
        // A first file that is over the cap alone leaves nothing, and says so.
        let none = parse_patch(PATCH, MAX_DIFF_FILES, first - 1);
        assert!(none.files.is_empty() && none.truncated);
        // At the cap exactly is no cut.
        let total: usize = parsed().files.iter().map(|file| file.patch.len()).sum();
        assert!(!parse_patch(PATCH, MAX_DIFF_FILES, total).truncated);
    }

    #[test]
    fn an_empty_diff_has_no_files() {
        let diff = parse_patch("", 10, 10);
        assert!(diff.files.is_empty() && !diff.truncated);
    }
}
