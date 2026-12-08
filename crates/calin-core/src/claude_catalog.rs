//! The agents, skills and slash commands Claude Code finds in files: its own
//! folder (`~/.claude`), the home repo's `.claude` and installed plugins.
//!
//! Every file here is untrusted input. Only the `name` and `description` of
//! a file's front matter are read, from its first bytes; a file that is too
//! large or malformed, and a link that leaves the known folders, is left out
//! and never fails the listing.

use std::collections::HashSet;
use std::fs::File;
use std::io::Read;
use std::path::{Path, PathBuf};

use calin_proto::{CatalogEntry, CatalogFile, CatalogKind, CatalogSource};
use serde::Deserialize;

use crate::error::{Error, Result};

/// A file's front matter must close within this many bytes.
const MAX_HEAD_BYTES: u64 = 64 * 1024;
/// What `GET /catalog/file` reads of a file; the rest is cut.
const MAX_FILE_BYTES: u64 = 512 * 1024;
/// `installed_plugins.json` is a few lines; more is not one.
const MAX_PLUGINS_FILE_BYTES: u64 = 1024 * 1024;
/// Entries read per folder, plugins read, and entries listed in all.
const MAX_DIR_ENTRIES: usize = 1000;
const MAX_PLUGINS: usize = 64;
const MAX_ENTRIES: usize = 2000;
const MAX_NAME_CHARS: usize = 100;
const MAX_DESCRIPTION_CHARS: usize = 1024;
/// A front matter needs no aliases to speak of.
const MAX_REPLAYED_EVENTS: usize = 1_000;

/// Where to look. Either may be absent: the entries of a missing folder are
/// simply not there.
#[derive(Clone, Debug, Default)]
pub(crate) struct Roots {
    /// Claude Code's configuration folder.
    pub claude_dir: Option<PathBuf>,
    /// The home repo.
    pub home_repo: Option<PathBuf>,
}

/// The configuration folder Claude Code reads: `CLAUDE_CONFIG_DIR`, else
/// `~/.claude`.
pub fn claude_config_dir() -> Option<PathBuf> {
    claude_dir_from(std::env::var_os("CLAUDE_CONFIG_DIR"), std::env::home_dir())
}

fn claude_dir_from(
    config_dir: Option<std::ffi::OsString>,
    user_home: Option<PathBuf>,
) -> Option<PathBuf> {
    match config_dir.filter(|dir| !dir.is_empty()) {
        Some(dir) => Some(PathBuf::from(dir)),
        None => user_home.map(|home| home.join(".claude")),
    }
}

/// A name that reaches `claude --agent` and a slash: letters, digits and
/// `._-:`, never a leading `-`.
pub(crate) fn check_name(name: &str) -> Result<()> {
    let allowed = |c: char| c.is_ascii_alphanumeric() || "._-:".contains(c);
    if name.is_empty()
        || name.chars().count() > MAX_NAME_CHARS
        || name.starts_with(['-', '.'])
        || !name.chars().all(allowed)
    {
        return Err(Error::Invalid(format!("{name:?} is not an agent name")));
    }
    Ok(())
}

/// Every entry, agents first, then skills, then commands, each by name. The
/// disk is read here: call it from a blocking task.
pub(crate) fn read(roots: &Roots) -> Vec<CatalogEntry> {
    let canonical = |dir: &Option<PathBuf>| dir.as_deref().and_then(|dir| dir.canonicalize().ok());
    let claude = canonical(&roots.claude_dir);
    let home = canonical(&roots.home_repo);
    let mut found = Vec::new();
    // Earlier places win a name: the project's over the user's over a plugin's.
    if let Some(home) = &home {
        let places = [home.clone()];
        found.extend(scan(
            &home.join(".claude"),
            &places,
            None,
            CatalogSource::Project,
        ));
    }
    if let Some(claude) = &claude {
        // Links from `~/.claude` into the home repo are the home repo's own
        // setup (its `link-claude.sh`), so the home repo is a known folder.
        let places: Vec<PathBuf> = std::iter::once(claude.clone())
            .chain(home.clone())
            .collect();
        found.extend(scan(claude, &places, None, CatalogSource::User));
        for (name, install) in plugins(claude) {
            found.extend(scan(
                &install,
                std::slice::from_ref(&install),
                Some(&name),
                CatalogSource::Plugin,
            ));
        }
    }
    let mut seen = HashSet::new();
    found.retain(|entry| seen.insert((entry.kind, entry.name.clone())));
    found.sort_by(|a, b| (a.kind, &a.name).cmp(&(b.kind, &b.name)));
    found.truncate(MAX_ENTRIES);
    found
}

/// The text of one entry's file. The entry is found by the listing itself, so
/// the same folders, links and name rule apply and no path comes from the
/// caller; `Missing` when the listing has no such entry, `Invalid` for a bad
/// name or a file that is not text. A file over [`MAX_FILE_BYTES`] is cut.
/// Reads the disk: call it from a blocking task.
pub(crate) fn read_file(
    roots: &Roots,
    kind: CatalogKind,
    name: &str,
    source: CatalogSource,
) -> Result<CatalogFile> {
    check_name(name)?;
    let path = read(roots)
        .into_iter()
        .find(|entry| entry.kind == kind && entry.name == name && entry.source == source)
        .and_then(|entry| entry.path)
        .ok_or_else(|| Error::Missing(format!("Claude Code lists no {name} here")))?;
    let mut bytes = Vec::new();
    File::open(&path)?
        .take(MAX_FILE_BYTES + 1)
        .read_to_end(&mut bytes)?;
    let truncated = bytes.len() as u64 > MAX_FILE_BYTES;
    bytes.truncate(MAX_FILE_BYTES as usize);
    let text = match String::from_utf8(bytes) {
        Ok(text) => text,
        // The cut may fall inside a character: keep what came before it.
        Err(err) if truncated && err.utf8_error().error_len().is_none() => {
            let valid = err.utf8_error().valid_up_to();
            let mut bytes = err.into_bytes();
            bytes.truncate(valid);
            String::from_utf8(bytes).map_err(|_| not_text(name))?
        }
        Err(_) => return Err(not_text(name)),
    };
    Ok(CatalogFile { text, truncated })
}

fn not_text(name: &str) -> Error {
    Error::Invalid(format!("the file of {name} is not text"))
}

/// Each installed plugin: its name and its folder, which must lie inside
/// `<claude>/plugins`.
fn plugins(claude: &Path) -> Vec<(String, PathBuf)> {
    let Ok(plugins_dir) = claude.join("plugins").canonicalize() else {
        return Vec::new();
    };
    let Some(text) = read_head(
        &plugins_dir.join("installed_plugins.json"),
        MAX_PLUGINS_FILE_BYTES,
    ) else {
        return Vec::new();
    };
    let Ok(file) = serde_json::from_str::<serde_json::Value>(&text) else {
        return Vec::new();
    };
    let mut found = Vec::new();
    for (key, installs) in file
        .get("plugins")
        .and_then(|plugins| plugins.as_object())
        .into_iter()
        .flatten()
        .take(MAX_PLUGINS)
    {
        // `name@marketplace`.
        let name = key.split('@').next().unwrap_or_default();
        if check_name(name).is_err() || name.contains(':') {
            continue;
        }
        let paths = installs
            .as_array()
            .into_iter()
            .flatten()
            .filter_map(|install| install.get("installPath")?.as_str())
            .filter_map(|path| Path::new(path).canonicalize().ok())
            .filter(|path| path.starts_with(&plugins_dir));
        found.extend(paths.map(|path| (name.to_owned(), path)));
    }
    found
}

/// The agents, skills and commands under `base` (`agents/`, `skills/`,
/// `commands/`). `places` are the folders a path may lead to once its links
/// are resolved.
fn scan(
    base: &Path,
    places: &[PathBuf],
    plugin: Option<&str>,
    source: CatalogSource,
) -> Vec<CatalogEntry> {
    let mut found = Vec::new();
    for (kind, folder) in [
        (CatalogKind::Agent, "agents"),
        (CatalogKind::Skill, "skills"),
        (CatalogKind::Command, "commands"),
    ] {
        for (stem, path) in entries(&base.join(folder), kind, places) {
            let Some((name, description)) = describe(kind, &stem, &path) else {
                continue;
            };
            let name = match plugin {
                Some(plugin) => format!("{plugin}:{name}"),
                None => name,
            };
            found.push(CatalogEntry {
                kind,
                name,
                description,
                source,
                path: path.to_str().map(str::to_owned),
            });
        }
    }
    found
}

/// The file of each entry of a folder: its name without extension and the
/// path to read. Links are followed only to a place in `places`.
fn entries(dir: &Path, kind: CatalogKind, places: &[PathBuf]) -> Vec<(String, PathBuf)> {
    let Ok(listing) = std::fs::read_dir(dir) else {
        return Vec::new();
    };
    let mut names: Vec<String> = listing
        .take(MAX_DIR_ENTRIES)
        .filter_map(|entry| entry.ok()?.file_name().into_string().ok())
        .collect();
    names.sort();
    let mut found = Vec::new();
    for name in names {
        let (stem, candidate) = match kind {
            CatalogKind::Skill => (name.clone(), dir.join(&name).join("SKILL.md")),
            _ => match name.strip_suffix(".md") {
                Some(stem) => (stem.to_owned(), dir.join(&name)),
                None => continue,
            },
        };
        let inside = candidate
            .canonicalize()
            .ok()
            .filter(|path| places.iter().any(|place| path.starts_with(place)))
            .filter(|path| path.is_file());
        if let Some(path) = inside {
            found.push((stem, path));
        }
    }
    found
}

/// What the front matter of one file gives: the entry's name and
/// description, or `None` when the file does not make an entry.
fn describe(kind: CatalogKind, stem: &str, path: &Path) -> Option<(String, String)> {
    let head = read_head(path, MAX_HEAD_BYTES)?;
    let front = front_matter(&head).and_then(parse_front_matter);
    // A command is just a prompt in a file: it needs no front matter. An
    // agent or a skill without a readable one is not something Claude loads.
    if front.is_none() && kind != CatalogKind::Command {
        return None;
    }
    let front = front.unwrap_or_default();
    let name = match kind {
        CatalogKind::Agent => front.name?,
        _ => front.name.unwrap_or_else(|| stem.to_owned()),
    };
    check_name(&name).ok()?;
    Some((name, tidy(&front.description.unwrap_or_default())))
}

/// The first bytes of a file, at most `limit`, as text.
fn read_head(path: &Path, limit: u64) -> Option<String> {
    let mut bytes = Vec::new();
    File::open(path)
        .ok()?
        .take(limit)
        .read_to_end(&mut bytes)
        .ok()?;
    Some(String::from_utf8_lossy(&bytes).into_owned())
}

/// The text between the `---` lines that open a file; `None` when the file
/// does not open with one or the closing line is not there.
fn front_matter(text: &str) -> Option<&str> {
    let text = text.strip_prefix('\u{feff}').unwrap_or(text);
    let mut lines = text.split_inclusive('\n');
    let first = lines.next()?;
    if first.trim_end() != "---" {
        return None;
    }
    let mut end = first.len();
    for line in lines {
        if line.trim_end() == "---" {
            return text.get(first.len()..end);
        }
        end += line.len();
    }
    None
}

#[derive(Default, Deserialize)]
struct FrontMatter {
    #[serde(default)]
    name: Option<String>,
    #[serde(default)]
    description: Option<String>,
}

fn parse_front_matter(yaml: &str) -> Option<FrontMatter> {
    let mut options = serde_saphyr::Options::default();
    options.alias_limits.max_total_replayed_events = MAX_REPLAYED_EVENTS;
    serde_saphyr::from_str_with_options(yaml, options).ok()
}

/// One line of at most [`MAX_DESCRIPTION_CHARS`] characters.
fn tidy(text: &str) -> String {
    let one_line = text.split_whitespace().collect::<Vec<_>>().join(" ");
    one_line.chars().take(MAX_DESCRIPTION_CHARS).collect()
}

#[cfg(test)]
mod tests;
