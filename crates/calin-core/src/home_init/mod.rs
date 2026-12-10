//! Scaffolding a home repo (design spec, sections 3 and 13), for `calin home
//! init` and for the web app's set-up (workspace spec, section 6).
//!
//! It writes files and never overwrites one: what already exists is kept,
//! byte for byte, so running it twice is safe. It runs `git init` (through
//! `calin-git`) only in a folder that is not a repository yet, and never commits.

mod repos_yaml;

use std::fs;
use std::io::{ErrorKind, Write as _};
use std::os::unix::fs::OpenOptionsExt as _;
use std::path::{Path, PathBuf};

pub use repos_yaml::{Found, Guess, scan};

pub(crate) use repos_yaml::{add_to_file, check_commands, is_declared, set_commands};

use crate::error::{Error, Result};
pub use crate::repos::HOME_FILE as REPOS_FILE;

/// The script that links the home repo's skills into `~/.claude`.
pub const LINK_SCRIPT: &str = "scripts/link-claude.sh";

/// What to scaffold.
pub struct Options {
    /// Where the home repo is, or will be. Absolute.
    pub dir: PathBuf,
    /// Directories whose direct subfolders are looked at for clones.
    pub scan: Vec<PathBuf>,
}

/// What the scaffold did.
#[derive(Debug, Default)]
pub struct Report {
    /// The home repo, canonical.
    pub root: PathBuf,
    /// True when `git init` ran.
    pub initialized: bool,
    /// Paths relative to `root`, in the order they were written.
    pub created: Vec<String>,
    pub kept: Vec<String>,
    /// The scan directories, canonical.
    pub scan_roots: Vec<PathBuf>,
    /// The repos written to a new `repos.yaml`.
    pub repos: Vec<Found>,
    /// Things worth saying that are not errors.
    pub notes: Vec<String>,
}

/// What [`init`] would do to a folder, without a scan: nothing is written.
#[derive(Debug, Default, PartialEq, Eq)]
pub struct Plan {
    /// As given, or canonical when it exists.
    pub dir: PathBuf,
    pub exists: bool,
    /// `git init` would run: the folder is not a repository yet.
    pub git_init: bool,
    /// Paths relative to `dir`, in the order they would be written.
    pub create: Vec<String>,
    /// What is there already and would be kept, byte for byte.
    pub keep: Vec<String>,
}

/// One file of the scaffold.
struct File {
    path: String,
    content: String,
    executable: bool,
}

impl File {
    fn new(path: &str, content: &str) -> Self {
        Self {
            path: path.to_owned(),
            content: content.to_owned(),
            executable: false,
        }
    }
}

/// One thing the scaffold puts in place, in the order it does.
enum Item {
    File(File),
    /// An empty folder, with a `.gitkeep` so git keeps it.
    Folder(&'static str),
    /// A README, unless the folder has one in any case or extension.
    Readme,
}

impl Item {
    /// What is in its place already, as the report names it.
    fn present(&self, root: &Path) -> Result<Option<String>> {
        Ok(match self {
            Self::File(file) => there(&root.join(&file.path)).then(|| file.path.clone()),
            Self::Folder(folder) => there(&root.join(folder)).then(|| format!("{folder}/")),
            Self::Readme => existing_readme(root)?,
        })
    }

    /// Refuses a path that a link takes out of `root`: nothing is ever
    /// written outside the folder chosen (calin-git's path rule).
    fn check_inside(&self, root: &Path) -> Result<()> {
        calin_git::resolve_path(root, &self.created())?;
        Ok(())
    }

    /// The path it creates.
    fn created(&self) -> String {
        match self {
            Self::File(file) => file.path.clone(),
            Self::Folder(folder) => format!("{folder}/.gitkeep"),
            Self::Readme => "README.md".to_owned(),
        }
    }
}

/// The existing folder `dir`, canonical, once no link takes a scaffold path out of it.
fn checked(dir: &Path) -> Result<PathBuf> {
    let dir = fs::canonicalize(dir).map_err(|err| io_sentence(&err, "read", dir))?;
    check_inside(&dir)?;
    Ok(dir)
}

/// Refuses the folder when a link would take one of the scaffold's paths out of it.
fn check_inside(dir: &Path) -> Result<()> {
    items("").iter().try_for_each(|item| item.check_inside(dir))
}

/// Something is at `path`, a link included.
fn there(path: &Path) -> bool {
    fs::symlink_metadata(path).is_ok()
}

/// The scaffold, with `repos_text` as the repo list.
fn items(repos_text: &str) -> Vec<Item> {
    vec![
        Item::File(File::new(REPOS_FILE, repos_text)),
        Item::File(File::new(
            ".calin/workflows/implement-and-check.yaml",
            IMPLEMENT_AND_CHECK,
        )),
        Item::File(File::new(
            ".calin/workflows/implement-review-ship.yaml",
            IMPLEMENT_REVIEW_SHIP,
        )),
        Item::File(File::new(
            ".calin/workflows/cross-review.yaml",
            CROSS_REVIEW,
        )),
        Item::File(File {
            executable: true,
            ..File::new(LINK_SCRIPT, LINK_CLAUDE)
        }),
        Item::Readme,
        Item::Folder("skills"),
        Item::Folder("agents"),
        Item::Folder("commands"),
    ]
}

/// The items with the README first when the folder has one, so that it is
/// reported kept before anything else; a new README is written in its place.
fn readme_first(items: Vec<Item>, root: &Path) -> Result<Vec<Item>> {
    if existing_readme(root)?.is_none() {
        return Ok(items);
    }
    let (readme, rest): (Vec<Item>, Vec<Item>) = items
        .into_iter()
        .partition(|item| matches!(item, Item::Readme));
    Ok(readme.into_iter().chain(rest).collect())
}

/// Blocking. What [`init`] would write in `dir` with no scan. `dir` must be absolute.
pub fn plan(dir: &Path) -> Result<Plan> {
    let dir = absolute(dir)?;
    let before = Before::look(&dir)?;
    let dir = if before.exists { checked(&dir)? } else { dir };
    let (create, keep) = create_and_keep(&dir)?;
    Ok(Plan {
        dir,
        exists: before.exists,
        git_init: !before.is_repo,
        create,
        keep,
    })
}

/// What the scaffold would create in `dir`, and what is there already.
fn create_and_keep(dir: &Path) -> Result<(Vec<String>, Vec<String>)> {
    let (mut create, mut keep) = (Vec::new(), Vec::new());
    // A README the folder has is said first, as it is looked for first.
    for item in readme_first(items(""), dir)? {
        match item.present(dir)? {
            Some(kept) => keep.push(kept),
            None => create.push(item.created()),
        }
    }
    Ok((create, keep))
}

/// Blocking. Scaffolds the home repo `options.dir`, which must be absolute.
pub fn init(options: &Options) -> Result<Report> {
    let dir = absolute(&options.dir)?;
    let before = Before::look(&dir)?;
    let scan_roots = scan_roots(&options.scan)?;
    // Checked before anything is written: `git init` included.
    if before.exists {
        check_inside(&dir)?;
    }
    let (root, initialized) = prepare(&dir, before)?;
    let mut report = Report {
        root,
        initialized,
        scan_roots,
        ..Report::default()
    };
    let repos_text = repos_text(&mut report, before.has_repos_file)?;
    write_scaffold(&repos_text, &mut report)?;
    Ok(report)
}

/// A path from outside must be absolute: there is no current directory to
/// read it against (the CLI makes its argument absolute first).
pub(crate) fn absolute(path: &Path) -> Result<PathBuf> {
    if path.is_absolute() {
        Ok(path.to_path_buf())
    } else {
        Err(Error::Invalid(format!(
            "{} is not an absolute path.",
            path.display()
        )))
    }
}

/// What is at the home repo's path before anything is written.
#[derive(Clone, Copy)]
struct Before {
    exists: bool,
    is_repo: bool,
    has_repos_file: bool,
}

impl Before {
    fn look(dir: &Path) -> Result<Self> {
        let exists = folder_exists(dir)?;
        let has = |path: &str| exists && there(&dir.join(path));
        Ok(Self {
            exists,
            is_repo: has(".git"),
            has_repos_file: has(REPOS_FILE),
        })
    }
}

/// False when nothing is at `dir`; an error when a file is.
fn folder_exists(dir: &Path) -> Result<bool> {
    match fs::metadata(dir) {
        Ok(meta) if !meta.is_dir() => Err(Error::Invalid(format!(
            "{} is a file, not a directory.",
            dir.display()
        ))),
        Ok(_) => Ok(true),
        Err(err) if err.kind() == ErrorKind::NotFound => Ok(false),
        Err(err) => Err(io_sentence(&err, "read", dir)),
    }
}

/// The scan directories, canonical and each once.
fn scan_roots(scan: &[PathBuf]) -> Result<Vec<PathBuf>> {
    let mut scan_roots = Vec::new();
    for path in scan {
        let path = absolute(path)?;
        let real = fs::canonicalize(&path)
            .ok()
            .filter(|real| real.is_dir())
            .ok_or_else(|| {
                Error::Invalid(format!(
                    "The scan directory {} does not exist or is not a directory.",
                    path.display()
                ))
            })?;
        if !scan_roots.contains(&real) {
            scan_roots.push(real);
        }
    }
    Ok(scan_roots)
}

/// Makes `dir` a git repo if it is not one. Returns it canonical, and
/// whether `git init` ran.
fn prepare(dir: &Path, before: Before) -> Result<(PathBuf, bool)> {
    // Everything that can be refused is checked before anything is written:
    // git reads the clones a scan finds as well as making the repo.
    check_git()?;
    if !before.exists {
        fs::create_dir_all(dir).map_err(|err| io_sentence(&err, "create", dir))?;
    }
    let root = fs::canonicalize(dir).map_err(|err| io_sentence(&err, "read", dir))?;
    if !before.is_repo {
        calin_git::init_repository(&root)?;
    }
    Ok((root, !before.is_repo))
}

/// The text of a new `repos.yaml`, from the scan. An existing one is kept,
/// so the scan is not used.
fn repos_text(report: &mut Report, has_repos_file: bool) -> Result<String> {
    if has_repos_file {
        if !report.scan_roots.is_empty() {
            report.notes.push(format!(
                "{REPOS_FILE} already exists, so the scan was not used; nothing in it changed."
            ));
        }
        return Ok(String::new());
    }
    report.repos = repos_yaml::scan(&report.scan_roots, &report.root, &mut report.notes)?;
    Ok(repos_yaml::render(&report.repos, &report.scan_roots))
}

/// Writes every file and folder of the scaffold that is not there yet.
fn write_scaffold(repos_text: &str, report: &mut Report) -> Result<()> {
    let root = report.root.clone();
    for item in readme_first(items(repos_text), &root)? {
        if let Some(kept) = item.present(&root)? {
            report.kept.push(kept);
            continue;
        }
        write_item(&root, item, report)?;
    }
    Ok(())
}

/// Writes one item that is not there yet.
fn write_item(root: &Path, item: Item, report: &mut Report) -> Result<()> {
    match item {
        Item::File(file) => write_new(root, &file, report),
        Item::Readme => write_new(root, &File::new("README.md", README), report),
        Item::Folder(folder) => {
            let path = root.join(folder);
            fs::create_dir(&path).map_err(|err| io_sentence(&err, "create", &path))?;
            write_new(root, &File::new(&format!("{folder}/.gitkeep"), ""), report)
        }
    }
}

/// Writes the file unless something is already at its path, which is then
/// reported as kept. `create_new` makes the check and the write one step.
fn write_new(root: &Path, file: &File, report: &mut Report) -> Result<()> {
    let path = root.join(&file.path);
    if let Some(parent) = path.parent() {
        fs::create_dir_all(parent).map_err(|err| io_sentence(&err, "create", parent))?;
    }
    let mode = if file.executable { 0o755 } else { 0o644 };
    let mut out = match fs::OpenOptions::new()
        .write(true)
        .create_new(true)
        .mode(mode)
        .open(&path)
    {
        Ok(out) => out,
        Err(err) if err.kind() == ErrorKind::AlreadyExists => {
            report.kept.push(file.path.clone());
            return Ok(());
        }
        Err(err) => return Err(io_sentence(&err, "write", &path)),
    };
    out.write_all(file.content.as_bytes())
        .map_err(|err| io_sentence(&err, "write", &path))?;
    report.created.push(file.path.clone());
    Ok(())
}

/// The name of a README the folder already has, in any case or extension;
/// none when the folder is not there.
fn existing_readme(root: &Path) -> Result<Option<String>> {
    let entries = match fs::read_dir(root) {
        Ok(entries) => entries,
        Err(err) if err.kind() == ErrorKind::NotFound => return Ok(None),
        Err(err) => return Err(io_sentence(&err, "read", root)),
    };
    let mut names: Vec<String> = entries
        .filter_map(|entry| entry.ok())
        .filter_map(|entry| entry.file_name().to_str().map(str::to_owned))
        .filter(|name| name.to_ascii_lowercase().starts_with("readme"))
        .collect();
    names.sort();
    Ok(names.into_iter().next())
}

fn check_git() -> Result<()> {
    match calin_git::git_version() {
        Ok(_) => Ok(()),
        Err(calin_git::Error::Io { source, .. }) if source.kind() == ErrorKind::NotFound => {
            Err(Error::Conflict(
                "git was not found. Install git, or put it on PATH, and run this again.".to_owned(),
            ))
        }
        Err(err) => Err(Error::Conflict(format!("git cannot be run: {err}."))),
    }
}

/// An I/O error as a plain sentence: "Cannot create /x: permission denied."
pub(crate) fn io_sentence(err: &std::io::Error, verb: &str, path: &Path) -> Error {
    let reason = match err.kind() {
        ErrorKind::PermissionDenied => "permission denied".to_owned(),
        ErrorKind::NotADirectory => "a part of the path is a file, not a directory".to_owned(),
        ErrorKind::ReadOnlyFilesystem => "the file system is read-only".to_owned(),
        _ => err.to_string(),
    };
    Error::Conflict(format!("Cannot {verb} {}: {reason}.", path.display()))
}

/// The text printed after a run: what was written and what to do next.
pub fn summary(report: &Report, server: &str) -> String {
    let mut out = String::new();
    let root = report.root.display();
    if report.initialized {
        out.push_str(&format!("Initialized a git repository in {root}.\n"));
    }
    out.push_str(&format!("Home repo: {root}\n"));
    out.push_str(&changes(report));
    out.push_str(&next_steps(report, server));
    out
}

/// What was created and kept, and the notes.
fn changes(report: &Report) -> String {
    let mut out = String::new();
    if !report.created.is_empty() {
        out.push_str("\nCreated:\n");
        for path in &report.created {
            out.push_str(&format!("  {path}"));
            if path == REPOS_FILE {
                out.push_str(&repos_count(report));
            }
            out.push('\n');
        }
    }
    if !report.kept.is_empty() {
        out.push_str("\nKept as they were:\n");
        for path in &report.kept {
            out.push_str(&format!("  {path}\n"));
        }
    }
    for note in &report.notes {
        out.push_str(&format!("\nNote: {note}\n"));
    }
    out
}

/// What a new `repos.yaml` holds, said after its path.
fn repos_count(report: &Report) -> String {
    match report.repos.len() {
        0 if report.scan_roots.is_empty() => " (a commented example)".to_owned(),
        0 => " (no clone found; a commented example)".to_owned(),
        1 => " (1 repo)".to_owned(),
        n => format!(" ({n} repos)"),
    }
}

fn next_steps(report: &Report, server: &str) -> String {
    let mut out = String::new();
    let root = report.root.display();
    let quoted_root = shell_quote(&report.root.to_string_lossy());
    let mut tops: Vec<&str> = report
        .created
        .iter()
        .map(|path| path.split('/').next().unwrap_or(path))
        .collect();
    tops.dedup();
    out.push_str("\nNext steps:\n");
    out.push_str(&format!(
        "  1. Review {REPOS_FILE}: names, URLs, and the commented setup and checks lines.\n"
    ));
    if tops.is_empty() {
        out.push_str("  2. Commit any changes you made.\n");
    } else {
        out.push_str(&format!(
            "  2. Commit:\n       cd {quoted_root}\n       git add {}\n       git commit -m \"Calin home repo\"\n",
            tops.join(" ")
        ));
    }
    let scan_text: Vec<String> = report
        .scan_roots
        .iter()
        .map(|root| root.display().to_string())
        .collect();
    out.push_str(&format!(
        "  3. Start Calin (`calin serve`), open Settings, set these and save:\n       \
         Home repo:  {root}\n       \
         Scan roots: {}\n",
        if scan_text.is_empty() {
            "the folders that hold your clones".to_owned()
        } else {
            scan_text.join(", ")
        }
    ));
    // A placeholder rather than an empty list: the request replaces every
    // setting, and the server refuses a folder that does not exist.
    let scan_body = if scan_text.is_empty() {
        vec!["/path/to/your/clones".to_owned()]
    } else {
        scan_text
    };
    let body = serde_json::json!({
        "home_repo": report.root.to_string_lossy(),
        "scan_roots": scan_body,
    });
    out.push_str(&format!(
        "     Or, from this machine (this replaces all of Calin's settings):\n       \
         curl -X PUT {server}/api/v1/settings -H 'Content-Type: application/json' \\\n         \
         -d {}\n",
        shell_quote(&body.to_string())
    ));
    out.push_str(&format!(
        "  4. Optionally, see how {LINK_SCRIPT} would link skills/, agents/, commands/ and\n     \
         CLAUDE.md into ~/.claude:\n       {}/{LINK_SCRIPT} --dry-run\n",
        quoted_root
    ));
    out
}

/// `text` in single quotes for a POSIX shell.
fn shell_quote(text: &str) -> String {
    let safe = !text.is_empty()
        && text
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, '/' | '.' | '_' | '-' | '+' | ':'));
    if safe {
        text.to_owned()
    } else {
        format!("'{}'", text.replace('\'', r"'\''"))
    }
}

const IMPLEMENT_AND_CHECK: &str = include_str!("files/implement-and-check.yaml");
const IMPLEMENT_REVIEW_SHIP: &str = include_str!("files/implement-review-ship.yaml");
const CROSS_REVIEW: &str = include_str!("files/cross-review.yaml");
const LINK_CLAUDE: &str = include_str!("files/link-claude.sh");
const README: &str = include_str!("files/README.md");

#[cfg(test)]
mod tests;
