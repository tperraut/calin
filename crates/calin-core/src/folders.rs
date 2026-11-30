//! The folder picker's listing: the sub-folders of one folder on this
//! machine (workspace spec, section 6). Names only: no file is listed, and
//! nothing is read from one.

use std::fs;
use std::io::ErrorKind;
use std::path::{Path, PathBuf};

use calin_proto::{FolderEntry, FolderListing};

use crate::error::{Error, Result};
use crate::home_init::{absolute, io_sentence};

/// The most folders one answer lists; a folder with more says it was cut.
pub const MAX_FOLDERS: usize = 1000;
/// The most entries read from one folder, files included.
const MAX_READ: usize = 10 * MAX_FOLDERS;

/// Blocking. The sub-folders of `path` (the user's home when absent), by
/// name. `path` must be absolute; it is resolved, links and `..` included,
/// before anything is read, and the answer names the resolved folder. A link
/// to a folder is listed as a folder; hidden folders only with `hidden`.
pub fn list_folders(path: Option<&Path>, hidden: bool) -> Result<FolderListing> {
    let home = user_home();
    let folder = resolved(path.map_or_else(|| Ok(home.clone()), absolute)?)?;
    let (folders, truncated) = sub_folders(&folder, hidden)?;
    Ok(FolderListing {
        path: text(&folder),
        parent: folder.parent().map(text),
        home: text(&home),
        git: holds_git(&folder),
        folders,
        truncated,
    })
}

/// `wanted`, links and `..` resolved, when it is a folder.
fn resolved(wanted: PathBuf) -> Result<PathBuf> {
    let folder = fs::canonicalize(&wanted).map_err(|err| match err.kind() {
        ErrorKind::NotFound => Error::Missing(format!("{} does not exist.", wanted.display())),
        _ => io_sentence(&err, "read", &wanted),
    })?;
    if folder.is_dir() {
        Ok(folder)
    } else {
        Err(Error::Invalid(format!(
            "{} is a file, not a folder.",
            folder.display()
        )))
    }
}

/// The sub-folders by name, at most [`MAX_FOLDERS`], and whether there were more.
fn sub_folders(folder: &Path, hidden: bool) -> Result<(Vec<FolderEntry>, bool)> {
    let entries = fs::read_dir(folder).map_err(|err| io_sentence(&err, "read", folder))?;
    // A folder with millions of entries, or a slow mount, is read only so far.
    let mut read = 0;
    let mut folders: Vec<FolderEntry> = entries
        .take(MAX_READ)
        .inspect(|_| read += 1)
        .filter_map(|entry| folder_entry(&entry.ok()?, hidden))
        .collect();
    folders.sort_by(|a, b| {
        a.name
            .to_lowercase()
            .cmp(&b.name.to_lowercase())
            .then_with(|| a.name.cmp(&b.name))
    });
    let truncated = folders.len() > MAX_FOLDERS || read == MAX_READ;
    folders.truncate(MAX_FOLDERS);
    Ok((folders, truncated))
}

/// The entry, when it is a folder to show.
fn folder_entry(entry: &fs::DirEntry, hidden: bool) -> Option<FolderEntry> {
    let name = entry.file_name().to_str()?.to_owned();
    let shown = hidden || !name.starts_with('.');
    // `metadata` follows a link: a link to a folder is a folder.
    let is_folder = shown && fs::metadata(entry.path()).is_ok_and(|meta| meta.is_dir());
    is_folder.then(|| FolderEntry {
        git: holds_git(&entry.path()),
        name,
    })
}

/// `.git` is there: a directory in a clone, a file in a linked worktree.
fn holds_git(folder: &Path) -> bool {
    fs::symlink_metadata(folder.join(".git")).is_ok()
}

/// Where the picker starts: the user's home, else the root.
fn user_home() -> PathBuf {
    std::env::home_dir()
        .filter(|home| home.is_absolute())
        .and_then(|home| fs::canonicalize(home).ok())
        .unwrap_or_else(|| PathBuf::from("/"))
}

fn text(path: &Path) -> String {
    path.to_string_lossy().into_owned()
}

#[cfg(test)]
mod tests {
    use std::os::unix::fs::symlink;

    use tempfile::TempDir;

    use super::*;

    fn names(listing: &FolderListing) -> Vec<(&str, bool)> {
        listing
            .folders
            .iter()
            .map(|entry| (entry.name.as_str(), entry.git))
            .collect()
    }

    #[test]
    fn lists_folders_only_by_name_marks_clones_and_hides_hidden_ones() {
        let dir = TempDir::new().unwrap();
        let root = fs::canonicalize(dir.path()).unwrap();
        fs::create_dir_all(root.join("b-clone/.git")).unwrap();
        fs::create_dir(root.join("A-plain")).unwrap();
        fs::create_dir(root.join(".hidden")).unwrap();
        fs::write(root.join("secret.txt"), "never listed").unwrap();
        fs::create_dir(root.join("elsewhere")).unwrap();
        symlink(root.join("elsewhere"), root.join("link")).unwrap();
        symlink(root.join("secret.txt"), root.join("file-link")).unwrap();

        let listing = list_folders(Some(&root), false).unwrap();
        assert_eq!(
            names(&listing),
            [
                ("A-plain", false),
                ("b-clone", true),
                ("elsewhere", false),
                ("link", false)
            ]
        );
        assert_eq!(listing.path, text(&root));
        assert_eq!(listing.parent, root.parent().map(text));
        assert!(!listing.git && !listing.truncated);
        let all = list_folders(Some(&root), true).unwrap();
        assert_eq!(all.folders[0].name, ".hidden");
    }

    #[test]
    fn a_path_is_resolved_before_it_is_read_and_must_be_absolute() {
        let dir = TempDir::new().unwrap();
        let root = fs::canonicalize(dir.path()).unwrap();
        fs::create_dir_all(root.join("a/b")).unwrap();
        symlink(root.join("a"), root.join("to-a")).unwrap();
        let listing = list_folders(Some(&root.join("to-a/b/..")), false).unwrap();
        assert_eq!(listing.path, text(&root.join("a")));
        assert_eq!(names(&listing), [("b", false)]);

        let refused = |path: &Path| list_folders(Some(path), false).unwrap_err();
        assert!(matches!(
            refused(Path::new("relative/x")),
            Error::Invalid(_)
        ));
        assert!(matches!(refused(&root.join("none")), Error::Missing(_)));
        fs::write(root.join("f"), "x").unwrap();
        assert!(matches!(refused(&root.join("f")), Error::Invalid(_)));
    }

    #[test]
    fn the_root_has_no_parent_and_no_path_starts_at_the_home() {
        let listing = list_folders(Some(Path::new("/")), false).unwrap();
        assert_eq!((listing.path.as_str(), listing.parent), ("/", None));
        let home = list_folders(None, false).unwrap();
        assert_eq!(home.path, home.home);
    }
}
