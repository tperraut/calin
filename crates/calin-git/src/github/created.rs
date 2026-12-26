//! What an agent's shell command created on GitHub: a pull request or an
//! issue, found from the command and the output `gh` printed (GitHub work
//! spec, section 1). Pure: it reads two strings and runs nothing.
//!
//! Both strings are untrusted (an agent can print anything, and a file the
//! agent reads can hold any URL), so a hit needs both: a command whose own
//! words run `gh pr create`, `gh issue create` or a plain `gh api` creation
//! call, and a line of the output that is exactly the address `gh` prints for
//! what it made. The number always comes from that line.
//!
//! Limits, on purpose: the command is read like a shell reads it, but nothing
//! is expanded or run. Quotes, `\`, comments, here-documents and `bash -c '…'`
//! are understood; a function, an alias, `eval`, `xargs`, a variable that holds
//! the command and a script file that holds it are not.

use calin_proto::WorkKind;

/// The longest title taken from a command line.
const TITLE_CHARS: usize = 200;
/// How many nested `bash -c '…'` are read.
const MAX_NESTING: u8 = 2;

/// A pull request or an issue that the command made.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct CreatedItem {
    pub kind: WorkKind,
    /// `owner/name`, as in the address.
    pub repository: String,
    pub number: u32,
    pub url: String,
    /// The `--title` of the command, when it is plain text.
    pub title: Option<String>,
}

/// The items a shell `command` created, given the `output` it printed. Empty
/// when the command does not create anything or printed no address for it
/// (`--web`, a failure, a command that only views).
pub fn created_by_command(command: &str, output: &str) -> Vec<CreatedItem> {
    let mut creations = Vec::new();
    collect(command, Reading::Plain, 0, &mut |program, args| {
        if program == "gh" {
            gh(args, &mut creations);
        }
    });
    if creations.is_empty() {
        return Vec::new();
    }
    let addresses = addresses_in(output);
    let mut found: Vec<CreatedItem> = Vec::new();
    for kind in [WorkKind::PullRequest, WorkKind::Issue] {
        let wanted: Vec<&Creation> = creations.iter().filter(|c| c.kind == kind).collect();
        if wanted.is_empty() {
            continue;
        }
        let of_kind: Vec<&Address> = addresses.iter().filter(|a| a.kind == kind).collect();
        let mut taken: Vec<&Address> = Vec::new();
        for creation in &wanted {
            let candidate = match &creation.repository {
                // A call to the API names the repository it posts to.
                Some(repository) => of_kind
                    .iter()
                    .rev()
                    .find(|a| a.repository.eq_ignore_ascii_case(repository) && !taken.contains(a)),
                // `gh pr create` and `gh issue create` print the address, not JSON.
                None => of_kind.iter().rev().find(|a| !a.json && !taken.contains(a)),
            };
            if let Some(address) = candidate {
                taken.push(address);
            }
        }
        // In the order they were printed, each with the title of its command.
        taken.sort_by_key(|a| a.line);
        let titled = taken.len() == wanted.len();
        for (at, address) in taken.iter().enumerate() {
            found.push(CreatedItem {
                kind,
                repository: address.repository.clone(),
                number: address.number,
                url: address.url.clone(),
                title: titled.then(|| wanted[at].title.clone()).flatten(),
            });
        }
    }
    found
}

/// One creating invocation in a command.
pub(super) struct Creation {
    pub(super) kind: WorkKind,
    title: Option<String>,
    /// `owner/name` an API call posts to.
    pub(super) repository: Option<String>,
}

/// An address `gh` printed, alone on its line.
#[derive(PartialEq, Eq)]
struct Address {
    kind: WorkKind,
    repository: String,
    number: u32,
    url: String,
    line: usize,
    /// Taken from the `html_url` of a JSON object, not from a line.
    json: bool,
}

/// Each line of the output that is exactly one address, and the `html_url`
/// of an output that is the JSON of a created object.
fn addresses_in(output: &str) -> Vec<Address> {
    let mut found: Vec<Address> = output
        .lines()
        .enumerate()
        .filter_map(|(line, text)| address_of(text.trim(), line, false))
        .collect();
    let trimmed = output.trim();
    if trimmed.starts_with('{')
        && let Ok(serde_json::Value::Object(object)) = serde_json::from_str(trimmed)
        && let Some(url) = object.get("html_url").and_then(|url| url.as_str())
        && let Some(address) = address_of(url, usize::MAX, true)
    {
        found.push(address);
    }
    found
}

fn address_of(text: &str, line: usize, json: bool) -> Option<Address> {
    let (kind, repository, number) = parse_work_url(text)?;
    Some(Address {
        kind,
        repository,
        number,
        url: text.to_owned(),
        line,
        json,
    })
}

/// `https://github.com/<owner>/<repo>/pull/<n>` or `…/issues/<n>`, and
/// nothing else: no other host, scheme, path, query or text around it.
pub fn parse_work_url(text: &str) -> Option<(WorkKind, String, u32)> {
    let path = text.strip_prefix("https://github.com/")?;
    let parts: Vec<&str> = path.split('/').collect();
    let [owner, repo, which, number] = parts[..] else {
        return None;
    };
    let kind = match which {
        "pull" => WorkKind::PullRequest,
        "issues" => WorkKind::Issue,
        _ => return None,
    };
    let digits = number.len() <= 9 && number.bytes().all(|b| b.is_ascii_digit());
    let number: u32 = number.parse().ok().filter(|n| digits && *n > 0)?;
    Some((kind, repository_name(owner, repo)?, number))
}

/// The pull requests whose address stands anywhere in `text`, each once: the lowercase
/// `owner/name` and the number. Untrusted, like the text: it says what may be asked about.
pub fn pull_requests_in(text: &str) -> Vec<(String, u32)> {
    let mut found = Vec::new();
    for (at, host) in text.match_indices("github.com/") {
        let mut parts = text[at + host.len()..].splitn(4, '/');
        let (Some(owner), Some(repo), Some("pull"), Some(rest)) =
            (parts.next(), parts.next(), parts.next(), parts.next())
        else {
            continue;
        };
        let digits = rest.len() - rest.trim_start_matches(|c: char| c.is_ascii_digit()).len();
        let url = format!("https://github.com/{owner}/{repo}/pull/{}", &rest[..digits]);
        if let Some((_, repository, number)) = parse_work_url(&url) {
            let one = (repository.to_ascii_lowercase(), number);
            if !found.contains(&one) {
                found.push(one);
            }
        }
    }
    found
}

fn repository_name(owner: &str, repo: &str) -> Option<String> {
    let owner_ok = (1..=39).contains(&owner.len())
        && owner
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'-');
    let repo_ok = (1..=100).contains(&repo.len())
        && !matches!(repo, "." | "..")
        && repo
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_' | b'.'));
    (owner_ok && repo_ok).then(|| format!("{owner}/{repo}"))
}

/// How much of a script is read.
#[derive(Clone, Copy, Default, PartialEq, Eq)]
enum Reading {
    /// What is enough to believe a printed address without asking GitHub: `$(…)` in double quotes,
    /// redirections and wrappers are not understood, and hide a command.
    #[default]
    Plain,
    Wide,
}

/// Visits program names and arguments, including nested shell scripts, without running them.
pub fn visit_shell_commands(script: &str, mut visit: impl FnMut(&str, &[String])) {
    collect(script, Reading::Wide, 0, &mut visit);
}

fn collect(script: &str, reading: Reading, depth: u8, visit: &mut impl FnMut(&str, &[String])) {
    let lexer = Lexer::read(script, reading);
    for words in &lexer.commands {
        invocation(words, reading, depth, visit);
    }
    if depth < MAX_NESTING {
        for script in &lexer.substitutions {
            collect(script, reading, depth + 1, visit);
        }
    }
}

/// Words that come before a command's own name without changing what it is.
fn is_prefix(word: &str) -> bool {
    const KEYWORDS: [&str; 14] = [
        "env", "command", "exec", "time", "nohup", "!", "if", "then", "else", "elif", "do",
        "while", "until", "{",
    ];
    KEYWORDS.contains(&word) || is_assignment(word)
}

fn is_assignment(word: &str) -> bool {
    word.split_once('=').is_some_and(|(name, _)| {
        !name.is_empty()
            && !name.starts_with(|c: char| c.is_ascii_digit())
            && name.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'_')
    })
}

fn base_name(program: &str) -> &str {
    program.rsplit('/').next().unwrap_or(program)
}

fn invocation(
    words: &[String],
    reading: Reading,
    depth: u8,
    visit: &mut impl FnMut(&str, &[String]),
) {
    let wide = reading == Reading::Wide;
    let wrapper = |word: &str| is_prefix(word) || (wide && is_prefix(base_name(word)));
    let is_env = |word: &str| word == "env" || (wide && base_name(word) == "env");
    let mut at = 0;
    while at < words.len()
        && (wrapper(&words[at]) || (at > 0 && is_env(&words[at - 1]) && words[at].starts_with('-')))
    {
        at += 1;
    }
    // `rtk [proxy|test|bypass] <command>` runs the command and condenses what it prints.
    if wide && words.get(at).is_some_and(|word| base_name(word) == "rtk") {
        at += 1;
        let mode = words.get(at).map(String::as_str);
        at += usize::from(matches!(mode, Some("proxy" | "test" | "bypass")));
    }
    let Some(program) = words.get(at) else {
        return;
    };
    let name = base_name(program);
    let rest = &words[at + 1..];
    if matches!(name, "bash" | "sh" | "zsh" | "dash" | "ksh") && depth < MAX_NESTING {
        // `bash -c '…'`, `bash -lc '…'`: the word after the flag is a script.
        let flag = rest
            .iter()
            .position(|w| w.starts_with('-') && !w.starts_with("--") && w.contains('c'));
        if let Some(script) = flag.and_then(|flag| rest.get(flag + 1)) {
            return collect(script, reading, depth + 1, visit);
        }
    }
    visit(name, rest);
}

/// `gh`'s arguments: `pr create`, `issue create`, `api …`.
fn gh(args: &[String], into: &mut Vec<Creation>) {
    let (Some(group), rest) = (args.first(), args.get(1..).unwrap_or_default()) else {
        return;
    };
    match (group.as_str(), rest.first().map(String::as_str)) {
        ("pr", Some("create")) if !is_dry_run(rest) => into.push(Creation {
            kind: WorkKind::PullRequest,
            title: title_of(&rest[1..]),
            repository: None,
        }),
        ("issue", Some("create")) => into.push(Creation {
            kind: WorkKind::Issue,
            title: title_of(&rest[1..]),
            repository: None,
        }),
        ("api", _) => into.extend(ApiCall::read(rest).creation()),
        _ => {}
    }
}

/// `gh pr create --dry-run` prints what it would create.
pub(super) fn is_dry_run(args: &[String]) -> bool {
    args.iter().any(|arg| arg == "--dry-run")
}

/// The `--title` / `-t` value, unless it needs a shell to know it.
fn title_of(args: &[String]) -> Option<String> {
    value_of(args, &["--title", "-t"]).and_then(plain_title)
}

/// The value of the first flag of `names`: `--name value`, or `--name=value` for a long one.
pub(super) fn value_of<'a>(args: &'a [String], names: &[&str]) -> Option<&'a str> {
    args.iter().enumerate().find_map(|(at, word)| {
        if names.contains(&word.as_str()) {
            return args.get(at + 1).map(String::as_str);
        }
        let (name, value) = word.split_once('=')?;
        (name.starts_with("--") && names.contains(&name)).then_some(value)
    })
}

/// A word the shell does not change.
pub(super) fn plain_word(word: &str) -> Option<String> {
    (!word.is_empty() && !word.contains(['$', '`'])).then(|| word.to_owned())
}

fn plain_title(value: &str) -> Option<String> {
    let line = value.trim().lines().next()?.trim();
    if line.is_empty() || line.contains(['$', '`']) {
        return None;
    }
    Some(line.chars().take(TITLE_CHARS).collect())
}

/// Flags of `gh api` that take a value as the next word.
const API_VALUED: [&str; 12] = [
    "-X",
    "--method",
    "-f",
    "-F",
    "--field",
    "--raw-field",
    "-H",
    "--header",
    "--input",
    "--jq",
    "-q",
    "--template",
];

/// What a `gh api` call sends, and where.
#[derive(Default)]
pub(super) struct ApiCall<'a> {
    pub(super) endpoint: Option<&'a str>,
    pub(super) posts: bool,
    title: Option<String>,
    /// The head branch it names, when it is plain text.
    pub(super) head: Option<String>,
}

impl<'a> ApiCall<'a> {
    pub(super) fn read(args: &'a [String]) -> Self {
        let mut call = Self::default();
        let mut method: Option<String> = None;
        let mut sends_fields = false;
        let mut at = 0;
        while at < args.len() {
            let word = args[at].as_str();
            let next = args.get(at + 1).map(String::as_str);
            match word {
                "-X" | "--method" => method = next.map(str::to_ascii_uppercase),
                "-f" | "-F" | "--field" | "--raw-field" => {
                    sends_fields = true;
                    match next.and_then(|field| field.split_once('=')) {
                        Some(("title", value)) => call.title = plain_title(value),
                        Some(("head", value)) => call.head = plain_word(value),
                        _ => {}
                    }
                }
                "--input" => sends_fields = true,
                _ => {
                    if let Some(value) = word.strip_prefix("--method=") {
                        method = Some(value.to_ascii_uppercase());
                    } else if let Some(value) = word.strip_prefix("-X").filter(|v| !v.is_empty()) {
                        method = Some(value.to_ascii_uppercase());
                    } else if !word.starts_with('-') {
                        call.endpoint.get_or_insert(word);
                    }
                }
            }
            at += if API_VALUED.contains(&word) { 2 } else { 1 };
        }
        call.posts = match method.as_deref() {
            Some(method) => method == "POST",
            None => sends_fields,
        };
        call
    }

    /// `gh api [-X POST] repos/<owner>/<repo>/pulls|issues -f title=…`: a call that creates.
    /// One with another method, another endpoint (a comment, a list with `-f` filters under
    /// `-X GET`) is not read.
    pub(super) fn creation(&self) -> Option<Creation> {
        let endpoint = self.endpoint.filter(|_| self.posts)?;
        let parts: Vec<&str> = endpoint.trim_start_matches('/').split('/').collect();
        let ["repos", owner, repo, which] = parts[..] else {
            return None;
        };
        let kind = match which {
            "pulls" => WorkKind::PullRequest,
            "issues" => WorkKind::Issue,
            _ => return None,
        };
        Some(Creation {
            kind,
            title: self.title.clone(),
            repository: Some(format!("{owner}/{repo}")),
        })
    }
}

/// The shell's own words of a script, one list per simple command, as a shell
/// would split them: operators and newlines end a command; quotes and `\`
/// group; comments and here-document bodies are skipped. Nothing is expanded.
#[derive(Default)]
struct Lexer {
    reading: Reading,
    commands: Vec<Vec<String>>,
    /// The scripts of the `$(…)` within double quotes, which a shell runs too, in a wide reading.
    substitutions: Vec<String>,
    words: Vec<String>,
    word: String,
    /// A word has begun, even an empty one (`""`).
    open: bool,
    /// The next word is where a redirection goes, and none of the command's.
    redirected: bool,
    /// Delimiters of the here-documents whose bodies follow the line.
    heredocs: Vec<String>,
}

impl Lexer {
    fn read(script: &str, reading: Reading) -> Self {
        let mut lexer = Self {
            reading,
            ..Self::default()
        };
        let chars: Vec<char> = script.chars().collect();
        let mut at = 0;
        while at < chars.len() {
            at += lexer.step(&chars, at);
        }
        lexer.end_command();
        lexer
    }

    fn end_word(&mut self) {
        if self.open {
            let word = std::mem::take(&mut self.word);
            if !std::mem::take(&mut self.redirected) {
                self.words.push(word);
            }
            self.open = false;
        }
    }

    fn end_command(&mut self) {
        self.end_word();
        self.redirected = false;
        if !self.words.is_empty() {
            self.commands.push(std::mem::take(&mut self.words));
        }
    }

    fn push(&mut self, c: char) {
        self.word.push(c);
        self.open = true;
    }

    /// Reads at `at`; returns how many characters it used.
    fn step(&mut self, chars: &[char], at: usize) -> usize {
        let c = chars[at];
        let next = chars.get(at + 1).copied();
        match c {
            '\'' => {
                self.open = true;
                let end = chars[at + 1..].iter().position(|&q| q == '\'');
                let stop = end.map_or(chars.len(), |end| at + 1 + end);
                self.word.extend(&chars[at + 1..stop]);
                stop + 1 - at
            }
            '"' => self.double_quoted(chars, at),
            '\\' => match next {
                Some('\n') => 2,
                Some(escaped) => {
                    self.push(escaped);
                    2
                }
                None => 1,
            },
            '#' if !self.open => {
                let end = chars[at..].iter().position(|&q| q == '\n');
                end.unwrap_or(chars.len() - at)
            }
            ' ' | '\t' | '\r' => {
                self.end_word();
                1
            }
            '\n' => {
                self.end_command();
                1 + self.skip_heredocs(chars, at + 1)
            }
            '&' if self.reading == Reading::Wide && next == Some('>') => {
                1 + self.redirection(chars, at + 1)
            }
            ';' | '|' | '&' | '(' | ')' | '`' => {
                self.end_command();
                1
            }
            '<' if next == Some('<') && chars.get(at + 2) != Some(&'<') => {
                self.end_word();
                2 + self.heredoc_delimiter(chars, at + 2)
            }
            '<' | '>' if self.reading == Reading::Wide && next != Some('(') => {
                self.redirection(chars, at)
            }
            '<' | '>' => {
                // A redirection: `2>&1`, `>>file`, `<<<text`.
                self.end_word();
                1
            }
            c => {
                self.push(c);
                1
            }
        }
    }

    /// Reads `>`, `>>`, `<`, `<<<`, `>&` or `>|` with the descriptor before it, and has the word
    /// after it dropped; returns what it used.
    fn redirection(&mut self, chars: &[char], at: usize) -> usize {
        if self.word.bytes().all(|b| b.is_ascii_digit()) {
            self.word.clear();
            self.open = false;
        }
        self.end_word();
        self.redirected = true;
        let arrows = chars[at..].iter().take_while(|c| matches!(c, '<' | '>'));
        let used = arrows.count();
        used + usize::from(matches!(chars.get(at + used), Some('&' | '|')))
    }

    fn double_quoted(&mut self, chars: &[char], at: usize) -> usize {
        self.open = true;
        let mut i = at + 1;
        while i < chars.len() && chars[i] != '"' {
            if chars[i] == '\\' && matches!(chars.get(i + 1), Some('$' | '`' | '"' | '\\' | '\n')) {
                if chars[i + 1] != '\n' {
                    self.word.push(chars[i + 1]);
                }
                i += 2;
            } else if self.reading == Reading::Wide
                && chars[i..].starts_with(&['$', '('])
                && chars.get(i + 2) != Some(&'(')
            {
                let end = substitution_end(chars, i + 2);
                // What it prints is unknown; the script itself is no part of the word.
                self.word.push_str("$(");
                let script = chars[i + 2..end].iter().collect();
                self.substitutions.push(script);
                i = end;
            } else {
                self.word.push(chars[i]);
                i += 1;
            }
        }
        i + 1 - at
    }

    /// Reads the delimiter after `<<` (or `<<-`); returns what it used.
    fn heredoc_delimiter(&mut self, chars: &[char], from: usize) -> usize {
        let mut i = from;
        if chars.get(i) == Some(&'-') {
            i += 1;
        }
        while matches!(chars.get(i), Some(' ' | '\t')) {
            i += 1;
        }
        let mut delimiter = String::new();
        while let Some(&c) = chars.get(i) {
            if c.is_whitespace() || ";|&()<>".contains(c) {
                break;
            }
            if !matches!(c, '\'' | '"' | '\\') {
                delimiter.push(c);
            }
            i += 1;
        }
        if !delimiter.is_empty() {
            self.heredocs.push(delimiter);
        }
        i - from
    }

    /// After a newline: skips the bodies of the pending here-documents;
    /// returns how many characters it used.
    fn skip_heredocs(&mut self, chars: &[char], from: usize) -> usize {
        let mut i = from;
        for delimiter in std::mem::take(&mut self.heredocs) {
            while i < chars.len() {
                let end = chars[i..].iter().position(|&q| q == '\n');
                let stop = end.map_or(chars.len(), |end| i + end);
                let line: String = chars[i..stop].iter().collect();
                i = (stop + 1).min(chars.len());
                if line.trim() == delimiter {
                    break;
                }
            }
        }
        i - from
    }
}

/// Where the `)` that closes a `$(` stands, from just after it. Quotes within are not read.
fn substitution_end(chars: &[char], from: usize) -> usize {
    let mut open = 1;
    let mut end = from;
    while end < chars.len() {
        open += match chars[end] {
            '(' => 1,
            ')' => -1,
            _ => 0,
        };
        if open == 0 {
            break;
        }
        end += 1;
    }
    end
}

#[cfg(test)]
mod tests;
