//! `.calin/repos.yaml` for a new home repo: the clones found under the scan
//! directories, with commented guesses at their `setup` and `checks`. The
//! shape is the one `calin-core`'s `repos/declared.rs` reads (design spec,
//! section 3).

use std::fmt::Write as _;
use std::fs;
use std::path::{Path, PathBuf};

use calin_proto::RepoCommandKey;

use crate::error::{Error, Result};
use crate::repos::declared::{self, Declared};
use crate::repos::url;

use super::{REPOS_FILE, io_sentence};

/// A clone found directly under a scan directory.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Found {
    /// Its name in the file: the folder name, made unique.
    pub name: String,
    /// The folder, canonical.
    pub path: PathBuf,
    pub url: Option<String>,
    /// Why the name is not the folder's, when it is not.
    pub renamed_from: Option<String>,
    pub guess: Guess,
}

/// What the files at a repo's root suggest for `setup` and `checks`.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Guess {
    /// The files the guess was made from, for the comment.
    pub from: Vec<String>,
    pub setup: Option<String>,
    pub checks: Vec<String>,
}

/// Blocking. The git clones directly under each of `roots`, by folder name
/// within a root, leaving out hidden folders and `home` itself. Folders that
/// cannot be described are left out and said why in `notes`.
pub fn scan(roots: &[PathBuf], home: &Path, notes: &mut Vec<String>) -> Result<Vec<Found>> {
    let mut found: Vec<Found> = Vec::new();
    for root in roots {
        for (folder, path) in folders(root, notes)? {
            if let Some(path) = new_clone(&path, home, &found) {
                add_clone(&folder, path, &mut found, notes);
            }
        }
    }
    Ok(found)
}

/// The folders directly under `root`, by name, leaving out hidden ones.
fn folders(root: &Path, notes: &mut Vec<String>) -> Result<Vec<(String, PathBuf)>> {
    let entries = fs::read_dir(root).map_err(|err| io_sentence(&err, "read", root))?;
    let mut folders: Vec<(String, PathBuf)> = Vec::new();
    for entry in entries.filter_map(|entry| entry.ok()) {
        // The entry's own type: a link to a folder is not followed.
        if !entry.file_type().is_ok_and(|kind| kind.is_dir()) {
            continue;
        }
        let Some(name) = entry.file_name().to_str().map(str::to_owned) else {
            notes.push(format!(
                "skipped {}: its name is not valid UTF-8",
                entry.path().display()
            ));
            continue;
        };
        if !name.starts_with('.') {
            folders.push((name, entry.path()));
        }
    }
    folders.sort();
    Ok(folders)
}

/// The folder, canonical, when it looks like a clone that is neither the
/// home repo nor one found already.
fn new_clone(path: &Path, home: &Path, found: &[Found]) -> Option<PathBuf> {
    // `.git` is a directory in a clone and a file in a linked worktree.
    fs::symlink_metadata(path.join(".git")).ok()?;
    let path = fs::canonicalize(path).ok()?;
    let known = path == home || found.iter().any(|known| known.path == path);
    (!known).then_some(path)
}

/// Describes the clone at `path` under a unique name, or says in `notes`
/// why it cannot.
fn add_clone(folder: &str, path: PathBuf, found: &mut Vec<Found>, notes: &mut Vec<String>) {
    let clone = match calin_git::inspect_clone(&path) {
        Ok(clone) => clone,
        Err(err) => {
            notes.push(format!("skipped {}: {err}", path.display()));
            return;
        }
    };
    let (name, renamed_from) =
        unique_name(folder, |name| found.iter().any(|known| known.name == name));
    found.push(Found {
        guess: guess(&path),
        url: clone.remote_url.as_deref().map(without_secret),
        name,
        renamed_from,
        path,
    });
}

/// The folder name, or `<folder>-2`, `-3`... when an earlier repo has it.
fn unique_name(folder: &str, taken: impl Fn(&str) -> bool) -> (String, Option<String>) {
    if !taken(folder) {
        return (folder.to_owned(), None);
    }
    let mut count = 2;
    while taken(&format!("{folder}-{count}")) {
        count += 1;
    }
    (format!("{folder}-{count}"), Some(folder.to_owned()))
}

/// The URL as it can be committed: a password or token in an `http(s)` URL
/// (`https://user:token@host/...`) is dropped with its user. Calin matches
/// URLs without their user, so nothing is lost.
pub fn without_secret(url: &str) -> String {
    let url = url.trim();
    let Some((scheme, rest)) = url.split_once("://") else {
        return url.to_owned();
    };
    let authority_end = rest.find('/').unwrap_or(rest.len());
    let (authority, path) = rest.split_at(authority_end);
    match authority.rsplit_once('@') {
        Some((user, host))
            if scheme.eq_ignore_ascii_case("http")
                || scheme.eq_ignore_ascii_case("https")
                || user.contains(':') =>
        {
            format!("{scheme}://{host}{path}")
        }
        _ => url.to_owned(),
    }
}

/// Blocking. Reads the files at the root of the repo at `dir`.
pub fn guess(dir: &Path) -> Guess {
    let mut guess = Guess::default();
    // A Makefile target usually wraps the language's own commands, so it
    // stands alone when there is one.
    let make = make_target(dir);
    if let Some((makefile, target)) = make {
        guess.from.push(makefile.to_owned());
        guess.checks.push(format!("make {target}"));
    }
    let mut add = |from: &str, setup: Option<&str>, check: String| {
        guess.from.push(from.to_owned());
        if guess.setup.is_none() {
            guess.setup = setup.map(str::to_owned);
        }
        if make.is_none() {
            guess.checks.push(check);
        }
    };
    if dir.join("Cargo.toml").is_file() {
        add("Cargo.toml", Some("cargo fetch"), "cargo test".to_owned());
    }
    if let Some((setup, test)) = node_commands(dir) {
        add("package.json", Some(setup), test.to_owned());
    }
    if dir.join("go.mod").is_file() {
        add(
            "go.mod",
            Some("go mod download"),
            "go test ./...".to_owned(),
        );
    }
    for python in ["pyproject.toml", "pytest.ini"] {
        if dir.join(python).is_file() {
            add(python, None, "pytest".to_owned());
            break;
        }
    }
    guess
}

/// The first Makefile at `dir` with a `check` (else `test`) target, and
/// that target.
fn make_target(dir: &Path) -> Option<(&'static str, &'static str)> {
    ["Makefile", "makefile", "GNUmakefile"]
        .into_iter()
        .find_map(|makefile| {
            let text = read_small(&dir.join(makefile))?;
            ["check", "test"]
                .into_iter()
                .find(|target| has_make_target(&text, target))
                .map(|target| (makefile, target))
        })
}

/// True when a line of the Makefile starts a rule for `target`
/// (`check:` or `lint check: deps`), not a variable (`check := 1`).
fn has_make_target(text: &str, target: &str) -> bool {
    text.lines().any(|line| {
        if line.starts_with(['\t', ' ', '#']) {
            return false;
        }
        let Some((names, rest)) = line.split_once(':') else {
            return false;
        };
        !rest.starts_with('=') && names.split_whitespace().any(|name| name == target)
    })
}

/// The install and test commands of a Node project whose `package.json` has
/// a real `test` script, for the package manager its lockfile names.
fn node_commands(dir: &Path) -> Option<(&'static str, &'static str)> {
    let text = read_small(&dir.join("package.json"))?;
    let manifest: serde_json::Value = serde_json::from_str(&text).ok()?;
    let test = manifest.get("scripts")?.get("test")?.as_str()?;
    // What `npm init` writes: a script that only fails.
    if test.trim().is_empty() || test.contains("no test specified") {
        return None;
    }
    let has = |file: &&str| dir.join(file).is_file();
    let manager = NODE_MANAGERS
        .iter()
        .find(|(lockfiles, _)| lockfiles.iter().any(has));
    Some(manager.map_or(NPM_WITHOUT_LOCKFILE, |&(_, commands)| commands))
}

/// Each package manager's lockfiles and its install and test commands,
/// in the order they are looked for.
const NODE_MANAGERS: [(&[&str], (&str, &str)); 4] = [
    // `bun test` is Bun's own runner, not the script.
    (&["bun.lock", "bun.lockb"], ("bun install", "bun run test")),
    (&["pnpm-lock.yaml"], ("pnpm install", "pnpm test")),
    (&["yarn.lock"], ("yarn install", "yarn test")),
    (&["package-lock.json"], ("npm ci", "npm test")),
];
const NPM_WITHOUT_LOCKFILE: (&str, &str) = ("npm install", "npm test");

/// The most of a file a guess reads: far more than any Makefile or `package.json`.
const MAX_GUESS_FILE: u64 = 256 * 1024;

/// The text of a small regular file. A link, a pipe or a device (`/dev/zero`
/// planted in a scanned folder) is never opened, and a large file is not read.
fn read_small(path: &Path) -> Option<String> {
    let meta = fs::symlink_metadata(path).ok()?;
    if !meta.is_file() || meta.len() > MAX_GUESS_FILE {
        return None;
    }
    fs::read_to_string(path).ok()
}

/// Disk text (a path, a folder name) as it may stand in a comment: a line
/// break would end the comment and start a key, such as a `setup:` command.
fn in_comment(text: &str) -> String {
    text.chars()
        .map(|c| {
            if c.is_control() || matches!(c, '\u{85}' | '\u{2028}' | '\u{2029}') {
                '?'
            } else {
                c
            }
        })
        .collect()
}

/// A scalar as YAML: plain when that cannot be misread, double-quoted
/// otherwise. A JSON string is a valid YAML double-quoted scalar.
pub fn scalar(text: &str) -> String {
    let plain = text.chars().next().is_some_and(|c| c.is_ascii_alphabetic())
        && text
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || matches!(c, '-' | '_' | '.'))
        && !matches!(
            text.to_ascii_lowercase().as_str(),
            "true" | "false" | "null" | "yes" | "no" | "on" | "off" | "y" | "n"
        );
    if plain { text.to_owned() } else { quoted(text) }
}

fn quoted(text: &str) -> String {
    // Serializing a string cannot fail.
    serde_json::to_string(text).unwrap_or_else(|_| format!("{text:?}"))
}

const HEADER: &str = "\
# The repos you work in, for Calin. Each is named once here: sessions, sets
# and workflows refer to it by that name, and the name is also its folder
# inside a session, so it must be unique and contain no `/`.
#
# On each machine Calin finds a repo's clone by its `url`: a clone whose
# `origin` remote is that URL, under the scan roots set in Calin's Settings.
# A repo with no `url` is found by its name instead: a folder of that name
# directly under a scan root. A repo that has a `url` but no clone yet can be
# cloned from Settings.
#
# Every field is optional:
#   url:    the repo's git URL
#   setup:  a shell command run in each new worktree before the agent starts,
#           for example \"cargo fetch\" or \"bun install\"
#   checks: shell commands that validate a change, run in order by a
#           workflow's `check` step, for example [\"cargo test\", \"cargo clippy\"]
#   clean:  a shell command run in a task's worktree when the task is
#           archived, before Calin frees its build folders, for example
#           \"rm -rf node_modules .next\". It must delete only what a build or
#           an install makes again, never a tracked file: no `rm yarn.lock`,
#           no `flutter clean`, nothing that drops a database. Calin never
#           guesses it.
";

/// Whether the file declares the clone already: by its URL, or, for a
/// declared repo with no URL, by the folder name it is found by.
pub fn is_declared(found: &Found, declared: &[Declared]) -> bool {
    let key = found.url.as_deref().map(url::key);
    let folder = found.path.file_name().and_then(|name| name.to_str());
    declared.iter().any(|repo| match &repo.url {
        Some(declared_url) => key.as_deref() == Some(url::key(declared_url).as_str()),
        None => folder == Some(repo.name.as_str()),
    })
}

/// The longest file read: far beyond any list of repos.
const MAX_FILE: u64 = 1024 * 1024;

/// Blocking. Adds `repos` to the home repo's `repos.yaml` after the repos it
/// declares, under names no other repo has, and returns those names. The
/// file's text is kept as it is, comments included: the entries are
/// inserted, nothing else changes, and the result must declare every repo
/// it declared before or nothing is written. A missing file is created as
/// `calin home init` writes it. Written through `calin-git`'s path rules,
/// so never through a link and never outside the home repo.
pub(crate) fn add_to_file(home: &Path, repos: &[Found], roots: &[PathBuf]) -> Result<Vec<String>> {
    let existing = match calin_git::read_file(home, REPOS_FILE, MAX_FILE) {
        Ok(file) => Some(file),
        Err(calin_git::Error::NotFound(_)) => None,
        Err(err) => return Err(err.into()),
    };
    let Some(existing) = existing else {
        let named = renamed(repos, &[]);
        calin_git::write_file(home, REPOS_FILE, &render(&named, roots), None)?;
        return Ok(named.into_iter().map(|repo| repo.name).collect());
    };
    let (after_text, named) = added_text(existing.text, repos)?;
    calin_git::write_file(home, REPOS_FILE, &after_text, Some(&existing.hash))?;
    Ok(named.into_iter().map(|repo| repo.name).collect())
}

/// Blocking. Sets the commands of the repo `name` in the home repo's
/// `repos.yaml` as [`with_commands`] does, and writes the file only if it
/// did not change since it was read, through `calin-git`'s path rules.
pub(crate) fn set_commands(
    home: &Path,
    name: &str,
    edits: &[(RepoCommandKey, Vec<String>)],
) -> Result<()> {
    let existing = match calin_git::read_file(home, REPOS_FILE, MAX_FILE) {
        Ok(file) => file,
        Err(calin_git::Error::NotFound(_)) => {
            return Err(Error::Conflict(format!(
                "the home repo has no {REPOS_FILE}"
            )));
        }
        Err(err) => return Err(err.into()),
    };
    let after = with_commands(&editable(existing.text)?, name, edits)?;
    calin_git::write_file(home, REPOS_FILE, &after, Some(&existing.hash))?;
    Ok(())
}

/// The file's text, when Calin can change it.
fn editable(text: Option<String>) -> Result<String> {
    text.ok_or_else(|| Error::Conflict(format!("{REPOS_FILE} is not a text file Calin can edit.")))
}

fn parsed(text: &str) -> Result<declared::HomeFile> {
    declared::parse(text).map_err(|err| {
        Error::Conflict(format!("{REPOS_FILE} does not parse: {err}. Fix it first."))
    })
}

/// The file's new text with `repos` added, and the names they took.
fn added_text(text: Option<String>, repos: &[Found]) -> Result<(String, Vec<Found>)> {
    let text = editable(text)?;
    let before = parsed(&text)?;
    let named = renamed(repos, &before.repos);
    let after_text = with_entries(&text, &named)?;
    check_kept(&before.repos, &after_text, &named)?;
    Ok((after_text, named))
}

/// `repos`, each under a name neither `declared` nor an earlier one has.
fn renamed(repos: &[Found], declared: &[Declared]) -> Vec<Found> {
    let mut named: Vec<Found> = Vec::new();
    for repo in repos {
        let folder = repo.name.clone();
        let (name, renamed_from) = unique_name(&folder, |name| {
            declared.iter().any(|known| known.name == name)
                || named.iter().any(|known| known.name == name)
        });
        named.push(Found {
            name,
            renamed_from: renamed_from.or_else(|| repo.renamed_from.clone()),
            ..repo.clone()
        });
    }
    named
}

/// `text` with the entries of `repos` after the last line of its `repos:`
/// block, at the indentation the block uses; a `repos:` block at the end
/// when it has none.
fn with_entries(text: &str, repos: &[Found]) -> Result<String> {
    let lines: Vec<&str> = text.lines().collect();
    let Some(start) = lines.iter().position(|line| is_repos_key(line)) else {
        let mut out = text.to_owned();
        if !out.is_empty() && !out.ends_with('\n') {
            out.push('\n');
        }
        out.push_str("\nrepos:\n");
        out.push_str(&entries(repos, "  "));
        return Ok(out);
    };
    let value = lines[start]["repos:".len()..].trim();
    if !(value.is_empty() || value.starts_with('#')) {
        return Err(Error::Conflict(format!(
            "{REPOS_FILE} lists its repos on the `repos:` line itself ({value}); Calin adds \
             one entry per line only. Rewrite it as one entry per line, then add again."
        )));
    }
    let (last, indent) = block_end(&lines, start);
    let mut out = String::new();
    for line in &lines[..=last] {
        out.push_str(line);
        out.push('\n');
    }
    out.push_str(&entries(repos, indent));
    for line in &lines[last + 1..] {
        out.push_str(line);
        out.push('\n');
    }
    if !text.ends_with('\n') && last + 1 < lines.len() {
        out.pop();
    }
    Ok(out)
}

/// The last line of the `repos:` block that starts at `start`, and the
/// indentation of its entries. The block runs until the next line that
/// starts at the left margin with something other than a comment; its
/// entries end at its last indented line.
fn block_end<'a>(lines: &[&'a str], start: usize) -> (usize, &'a str) {
    let end = lines[start + 1..]
        .iter()
        .position(|line| line.starts_with(|c: char| !c.is_whitespace() && c != '#'))
        .map_or(lines.len(), |at| start + 1 + at);
    let last = (start + 1..end)
        .rev()
        .find(|&at| lines[at].starts_with([' ', '\t']) && !lines[at].trim().is_empty())
        .unwrap_or(start);
    let indent = (start + 1..end)
        .map(|at| lines[at])
        .find(|line| !line.trim().is_empty() && !line.trim_start().starts_with('#'))
        .map_or("  ", |line| &line[..line.len() - line.trim_start().len()]);
    (last, indent)
}

/// The longest command Calin writes, and the most checks.
const MAX_COMMAND: usize = 2000;
const MAX_CHECKS: usize = 50;

/// `text` with the commands of the repo `name` set as `edits` say: for
/// `setup` and `clean` one command or none, for `checks` a list; none
/// removes the key. Only the lines of those keys change, comments included.
/// The entry must be in block form (one key per line) or empty (`api:`,
/// `api: {}`); any other shape is refused. The result must declare every
/// other repo and set unchanged and this repo exactly as edited, or nothing
/// is returned: a value can never add a key or a repo.
pub(crate) fn with_commands(
    text: &str,
    name: &str,
    edits: &[(RepoCommandKey, Vec<String>)],
) -> Result<String> {
    let edits = edits
        .iter()
        .map(|(key, values)| Ok((*key, check_commands(*key, values)?)))
        .collect::<Result<Vec<_>>>()?;
    let before = parsed(text)?;
    let Some(old) = before.repos.iter().find(|repo| repo.name == name) else {
        return Err(Error::Conflict(format!(
            "{REPOS_FILE} does not declare {name}."
        )));
    };
    let mut lines: Vec<String> = text.lines().map(str::to_owned).collect();
    let (entry, indent) = entry_line(&mut lines, name)?;
    for (key, values) in &edits {
        set_key(&mut lines, entry, indent, *key, values);
    }
    let mut after = lines.join("\n");
    if text.ends_with('\n') || text.is_empty() {
        after.push('\n');
    }
    let mut expected = old.clone();
    for (key, values) in edits {
        match key {
            RepoCommandKey::Setup => expected.setup = values.into_iter().next(),
            RepoCommandKey::Checks => expected.checks = values,
            RepoCommandKey::Clean => expected.clean = values.into_iter().next(),
        }
    }
    let refused = || {
        Error::Conflict(format!(
            "Calin could not edit {name} in {REPOS_FILE} without changing something else; \
             nothing was written. Edit it by hand."
        ))
    };
    let file = declared::parse(&after).map_err(|_| refused())?;
    let others_kept = before
        .repos
        .iter()
        .filter(|repo| repo.name != name)
        .all(|repo| file.repos.contains(repo));
    let edited = file
        .repos
        .iter()
        .filter(|repo| repo.name == name)
        .eq([&expected]);
    if !others_kept || !edited || file.repos.len() != before.repos.len() || file.sets != before.sets
    {
        return Err(refused());
    }
    Ok(after)
}

/// The commands as they will be written: trimmed, blank ones left out. A
/// command is one line of printable text, so it can only ever be a scalar.
pub(crate) fn check_commands(key: RepoCommandKey, values: &[String]) -> Result<Vec<String>> {
    let mut kept = Vec::new();
    for value in values {
        let value = value.trim();
        if value.is_empty() {
            continue;
        }
        // Line breaks YAML may read, and the invisible characters that would make the command
        // the user reviews differ from the one that runs.
        let hidden = |c: char| {
            c.is_control()
                || matches!(c, '\u{200b}'..='\u{200f}' | '\u{2028}'..='\u{202e}' | '\u{2066}'..='\u{2069}' | '\u{feff}')
        };
        if value.chars().any(hidden) {
            return Err(Error::Invalid(
                "a command is one line of visible text, without tabs or control characters"
                    .to_owned(),
            ));
        }
        if value.chars().count() > MAX_COMMAND {
            return Err(Error::Invalid(format!(
                "a command is at most {MAX_COMMAND} characters"
            )));
        }
        kept.push(value.to_owned());
    }
    let most = if key == RepoCommandKey::Checks {
        MAX_CHECKS
    } else {
        1
    };
    if kept.len() > most {
        return Err(Error::Invalid(format!(
            "{} holds at most {most} command(s)",
            key_name(key)
        )));
    }
    Ok(kept)
}

fn key_name(key: RepoCommandKey) -> &'static str {
    match key {
        RepoCommandKey::Setup => "setup",
        RepoCommandKey::Checks => "checks",
        RepoCommandKey::Clean => "clean",
    }
}

/// The line of the repo's entry in the `repos:` block, and how far the
/// block's entries are indented. `api: {}` becomes `api:` on the way.
fn entry_line(lines: &mut [String], name: &str) -> Result<(usize, usize)> {
    let refused = |why: String| {
        Error::Conflict(format!(
            "{REPOS_FILE} {why}; Calin edits an entry written one key per line only. \
             Rewrite it that way, or edit it by hand."
        ))
    };
    let borrowed: Vec<&str> = lines.iter().map(String::as_str).collect();
    let Some(start) = borrowed.iter().position(|line| is_repos_key(line)) else {
        return Err(refused(
            "has no `repos:` block on a line of its own".to_owned(),
        ));
    };
    let value = borrowed[start]["repos:".len()..].trim();
    if !(value.is_empty() || value.starts_with('#')) {
        return Err(refused(format!(
            "lists its repos on the `repos:` line ({value})"
        )));
    }
    let (last, indent) = block_end(&borrowed, start);
    let indent = indent.len();
    let head = format!("{name}:");
    let found = (start + 1..=last).find(|&at| {
        let line = borrowed[at];
        indentation(line) == indent
            && line[indent..]
                .strip_prefix(&head)
                .is_some_and(|rest| rest.is_empty() || rest.starts_with([' ', '\t']))
    });
    let Some(at) = found else {
        return Err(refused(format!(
            "names {name} in a form Calin does not read line by line"
        )));
    };
    let rest = lines[at][indent + head.len()..].trim_start().to_owned();
    if !(rest.is_empty() || rest.starts_with('#')) {
        let Some(comment) = rest.strip_prefix("{}").map(str::to_owned) else {
            return Err(refused(format!("declares {name} on one line")));
        };
        if !(comment.trim().is_empty() || comment.trim_start().starts_with('#')) {
            return Err(refused(format!("declares {name} on one line")));
        }
        lines[at] = format!("{}{head}  {}", &lines[at][..indent], comment.trim_start());
        if comment.trim().is_empty() {
            lines[at] = format!("{}{head}", &lines[at][..indent]);
        }
    }
    Ok((at, indent))
}

/// Replaces, adds or removes one key of the entry at `entry`.
fn set_key(
    lines: &mut Vec<String>,
    entry: usize,
    indent: usize,
    key: RepoCommandKey,
    values: &[String],
) {
    let end = (entry + 1..lines.len())
        .find(|&at| !lines[at].trim().is_empty() && indentation(&lines[at]) <= indent)
        .unwrap_or(lines.len());
    let body_last = (entry + 1..end)
        .rev()
        .find(|&at| !lines[at].trim().is_empty())
        .unwrap_or(entry);
    let child = (entry + 1..end)
        .map(|at| &lines[at])
        .find(|line| !line.trim().is_empty() && !line.trim_start().starts_with('#'))
        .map_or(indent * 2, |line| indentation(line))
        .max(indent + 1);
    let prefix = " ".repeat(child);
    let head = format!("{}:", key_name(key));
    let at_key = (entry + 1..=body_last).find(|&at| {
        let line = &lines[at];
        indentation(line) == child
            && line[child..]
                .strip_prefix(&head)
                .is_some_and(|rest| rest.is_empty() || rest.starts_with([' ', '\t']))
    });
    let new_line = match (key, values) {
        (_, []) => None,
        (RepoCommandKey::Checks, checks) => {
            let checks: Vec<String> = checks.iter().map(|check| scalar(check)).collect();
            Some(format!("{prefix}{head} [{}]", checks.join(", ")))
        }
        (_, [command, ..]) => Some(format!("{prefix}{head} {}", scalar(command))),
    };
    match at_key {
        Some(at) => {
            // The key's value runs on while lines are deeper, or are a list at its level.
            let span_end = (at + 1..=body_last)
                .find(|&next| {
                    let line = &lines[next];
                    let deeper = indentation(line) > child;
                    let item = indentation(line) == child && line[child..].starts_with('-');
                    !(line.trim().is_empty() || deeper || item)
                })
                .unwrap_or(body_last + 1);
            lines.splice(at..span_end, new_line);
        }
        None => {
            if let Some(line) = new_line {
                lines.insert(body_last + 1, line);
            }
        }
    }
}

/// How many spaces or tabs start the line.
fn indentation(line: &str) -> usize {
    line.len() - line.trim_start_matches([' ', '\t']).len()
}

/// A top-level `repos:` key.
fn is_repos_key(line: &str) -> bool {
    line.strip_prefix("repos:")
        .is_some_and(|rest| rest.is_empty() || rest.starts_with([' ', '\t', '#']))
}

/// The entries as [`render`] writes them, one level in at `indent`.
fn entries(repos: &[Found], indent: &str) -> String {
    let mut text = String::new();
    for repo in repos {
        render_repo(&mut text, repo);
    }
    text.lines()
        .map(|line| {
            let spaces = line.len() - line.trim_start().len();
            format!("{}{}\n", indent.repeat(spaces / 2), line.trim_start())
        })
        .collect()
}

/// Refuses a new text that does not declare, unchanged, every repo the old
/// one did, and each added one.
fn check_kept(before: &[Declared], after_text: &str, added: &[Found]) -> Result<()> {
    let refused = |why: &str| {
        Error::Conflict(format!(
            "Calin could not add to {REPOS_FILE} without changing it ({why}); nothing was \
             written. Add the repos by hand."
        ))
    };
    let after = declared::parse(after_text).map_err(|err| refused(&err))?;
    if !before.iter().all(|repo| after.repos.contains(repo)) {
        return Err(refused("a repo it declares would change"));
    }
    if !added
        .iter()
        .all(|repo| after.repos.iter().any(|known| known.name == repo.name))
    {
        return Err(refused("an added repo would not be read"));
    }
    Ok(())
}

/// The file's text.
pub fn render(found: &[Found], roots: &[PathBuf]) -> String {
    if found.is_empty() {
        return render_example(roots);
    }
    let mut out = String::from(HEADER);
    let _ = writeln!(
        out,
        "#\n# Written by `calin home init` from the clones under {}.\n\
         # The setup and checks lines are guesses from the files at each repo's\n\
         # root, left commented out: check them, then uncomment what you want.",
        list(roots)
    );
    out.push_str("\nrepos:\n");
    for repo in found {
        render_repo(&mut out, repo);
    }
    let example: Vec<String> = found.iter().take(3).map(|r| scalar(&r.name)).collect();
    let _ = write!(
        out,
        "\n# Named sets attach several repos in one step:\n\
         # sets:\n\
         #   main: [{}]\n",
        example.join(", ")
    );
    out
}

/// The file when no clone was found: commented examples only.
fn render_example(roots: &[PathBuf]) -> String {
    let mut out = String::from(HEADER);
    if !roots.is_empty() {
        let _ = writeln!(
            out,
            "#\n# No git clone was found directly under {}.",
            list(roots)
        );
    }
    out.push_str(
        "\nrepos:\n  \
         # api:\n  \
         #   url: \"git@github.com:you/api.git\"\n  \
         #   setup: \"cargo fetch\"\n  \
         #   checks: [\"cargo test\"]\n  \
         # web: { url: \"git@github.com:you/web.git\", checks: [\"bun run check\"] }\n",
    );
    out.push_str(
        "\n# Named sets attach several repos in one step:\n\
         # sets:\n\
         #   storefront: [api, web]\n",
    );
    out
}

/// One repo's entry: its name, its URL or why it has none, and the
/// commented guess.
fn render_repo(out: &mut String, repo: &Found) {
    let _ = writeln!(out, "  {}:", scalar(&repo.name));
    if let Some(folder) = &repo.renamed_from {
        let _ = writeln!(
            out,
            "    # {}: renamed because an earlier repo is named {}.",
            in_comment(&repo.path.display().to_string()),
            in_comment(folder)
        );
    }
    match (&repo.url, &repo.renamed_from) {
        (Some(url), _) => {
            let _ = writeln!(out, "    url: {}", quoted(url));
        }
        (None, None) => {
            out.push_str(
                "    # No origin remote: found by its folder name under a scan root.\n    \
                 # Add `url:` to find it by its remote instead.\n",
            );
        }
        (None, Some(_)) => {
            let _ = writeln!(
                out,
                "    # It has no origin remote either, and a repo without `url:` is found\n    \
                 # by a folder of its own name: add a `url:` or rename the folder."
            );
        }
    }
    render_guess(out, &repo.guess);
}

fn render_guess(out: &mut String, guess: &Guess) {
    if guess.from.is_empty() {
        return;
    }
    let _ = writeln!(out, "    # Guessed from {}:", guess.from.join(", "));
    if let Some(setup) = &guess.setup {
        let _ = writeln!(out, "    # setup: {}", quoted(setup));
    }
    if !guess.checks.is_empty() {
        let checks: Vec<String> = guess.checks.iter().map(|check| quoted(check)).collect();
        let _ = writeln!(out, "    # checks: [{}]", checks.join(", "));
    }
}

/// The roots, for a comment.
fn list(roots: &[PathBuf]) -> String {
    let roots: Vec<String> = roots
        .iter()
        .map(|r| in_comment(&r.display().to_string()))
        .collect();
    roots.join(", ")
}

#[cfg(test)]
mod tests {
    use super::*;

    fn edit(text: &str, name: &str, edits: &[(RepoCommandKey, &[&str])]) -> Result<String> {
        let edits: Vec<(RepoCommandKey, Vec<String>)> = edits
            .iter()
            .map(|(key, value)| (*key, value.iter().map(|v| (*v).to_owned()).collect()))
            .collect();
        with_commands(text, name, &edits)
    }

    fn repo<'a>(file: &'a declared::HomeFile, name: &str) -> &'a Declared {
        file.repos.iter().find(|repo| repo.name == name).unwrap()
    }

    const FILE: &str = "\
# The repos.
repos:
  # The API.
  api:
    url: \"git@github.com:you/api.git\"
    # Fetches the crates.
    setup: \"cargo fetch\"
    checks:
      - cargo test
      - cargo clippy
  web:
    url: \"git@github.com:you/web.git\"

# Named sets.
sets:
  all: [api, web]
";

    #[test]
    fn a_command_is_replaced_added_or_removed_and_everything_else_stays() {
        use RepoCommandKey::{Checks, Clean, Setup};
        let after = edit(
            FILE,
            "api",
            &[
                (Setup, &["cargo fetch --locked"]),
                (Checks, &[]),
                (Clean, &["cargo clean"]),
            ],
        )
        .unwrap();
        assert_eq!(
            after,
            "\
# The repos.
repos:
  # The API.
  api:
    url: \"git@github.com:you/api.git\"
    # Fetches the crates.
    setup: \"cargo fetch --locked\"
    clean: \"cargo clean\"
  web:
    url: \"git@github.com:you/web.git\"

# Named sets.
sets:
  all: [api, web]
"
        );
        let file = declared::parse(&after).unwrap();
        assert_eq!(
            repo(&file, "api").setup.as_deref(),
            Some("cargo fetch --locked")
        );
        assert_eq!(repo(&file, "api").clean.as_deref(), Some("cargo clean"));
        assert!(repo(&file, "api").checks.is_empty());

        // The last entry, followed by a blank line and a comment at the margin.
        let after = edit(FILE, "web", &[(Checks, &["bun test", "bun run lint"])]).unwrap();
        assert!(
            after.contains(
                "  web:\n    url: \"git@github.com:you/web.git\"\n    checks: [\"bun test\", \"bun run lint\"]\n\n# Named sets."
            ),
            "{after}"
        );
    }

    #[test]
    fn an_entry_with_no_value_or_an_empty_mapping_gets_its_first_key() {
        let after = edit(
            "repos:\n  docs:\n  ui: {}  # later\n",
            "ui",
            &[(RepoCommandKey::Clean, &["rm -rf dist"])],
        )
        .unwrap();
        assert_eq!(
            after,
            "repos:\n  docs:\n  ui:  # later\n    clean: \"rm -rf dist\"\n"
        );
        let after = edit(
            "repos:\n  docs:\n",
            "docs",
            &[(RepoCommandKey::Setup, &["make"])],
        )
        .unwrap();
        assert_eq!(after, "repos:\n  docs:\n    setup: make\n");
    }

    #[test]
    fn a_value_cannot_add_a_key_or_another_repo() {
        for evil in [
            "x\"\n    clean: \"rm -rf /",
            "x\n  evil:\n    setup: pwned",
            "x\r    clean: y",
            "a\u{2028}  evil: {}",
            "a\u{85}b",
            "rm -rf build\u{202e}gnirts",
            "rm\u{200b} -rf x",
            "\"'#&*!|>{[%@`",
        ] {
            let edited = edit(FILE, "web", &[(RepoCommandKey::Setup, &[evil])]);
            match edited {
                Ok(after) => {
                    let file = declared::parse(&after).unwrap();
                    assert_eq!(file.repos.len(), 2, "{after}");
                    let web = repo(&file, "web");
                    assert_eq!(web.setup.as_deref(), Some(evil));
                    assert_eq!(web.clean, None);
                    assert_eq!(
                        repo(&file, "api"),
                        repo(&declared::parse(FILE).unwrap(), "api")
                    );
                }
                Err(err) => assert!(matches!(err, Error::Invalid(_)), "{evil:?}: {err}"),
            }
        }
    }

    #[test]
    fn a_shape_calin_cannot_edit_safely_is_refused() {
        let refused = [
            ("repos:\n  api: { url: x, setup: y }\n", "api"),
            ("repos: { api: {} }\n", "api"),
            ("repos:\n  api:\n    setup: |\n      make\n", "web"),
            ("repos:\n  \"api\":\n    setup: x\n", "api"),
        ];
        for (text, name) in refused {
            let edited = edit(text, name, &[(RepoCommandKey::Setup, &["make"])]);
            assert!(
                matches!(edited, Err(Error::Conflict(_))),
                "{text:?}: {edited:?}"
            );
        }
        // A block scalar under the key is replaced whole.
        let after = edit(
            "repos:\n  api:\n    setup: |\n      make\n      make more\n    url: u\n",
            "api",
            &[(RepoCommandKey::Setup, &["make all"])],
        )
        .unwrap();
        assert_eq!(
            after,
            "repos:\n  api:\n    setup: \"make all\"\n    url: u\n"
        );
    }
}
