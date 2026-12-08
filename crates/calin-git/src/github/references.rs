//! The issues a pull request refers to, from what GitHub and the author wrote: GitHub's own
//! closing references, closing words in the body, and `#N` in the title. GitHub's references stay
//! empty for a pull request that does not target the default branch, so the text is read too.

use calin_proto::IssueReference;

/// The most references kept for one pull request.
const MAX_REFERENCES: usize = 20;

/// The words that close an issue, longest first so `fixes` is not read as `fix` plus `es`.
const KEYWORDS: [&str; 9] = [
    "resolved", "resolves", "resolve", "closed", "closes", "close", "fixed", "fixes", "fix",
];

/// A reference as written: the repository only when the text names it.
type Written = (Option<String>, u32);

/// The issues the pull request `number` of `repository` (`owner/name`, when known) refers to:
/// GitHub's `closing` references, then closing words in the `body`, then the `title`'s
/// references. Each once, never the pull request itself, at most [`MAX_REFERENCES`].
pub fn issue_references(
    repository: Option<&str>,
    number: u32,
    closing: Vec<IssueReference>,
    title: &str,
    body: &str,
) -> Vec<IssueReference> {
    let written = closing_words(body)
        .into_iter()
        .chain(hash_references(title))
        .chain(closing_words(title));
    let mut found: Vec<IssueReference> = Vec::new();
    let all = closing
        .into_iter()
        .chain(written.filter_map(|(named, issue)| {
            let repository = named.or_else(|| repository.map(str::to_owned))?;
            Some(IssueReference {
                repository,
                number: issue,
            })
        }));
    for reference in all {
        let own = reference.number == number
            && repository.is_some_and(|own| own.eq_ignore_ascii_case(&reference.repository));
        let seen = found.iter().any(|one| {
            one.number == reference.number
                && one.repository.eq_ignore_ascii_case(&reference.repository)
        });
        if !own && !seen && found.len() < MAX_REFERENCES {
            found.push(reference);
        }
    }
    found
}

/// What can start a word: not the middle of a name, a path or a link.
fn starts_word(text: &str, at: usize) -> bool {
    text[..at]
        .chars()
        .next_back()
        .is_none_or(|before| !before.is_alphanumeric() && !"_/.-:&#".contains(before))
}

/// The digits at the start of `text` as an issue number, when nothing word-like follows them.
fn number_at(text: &str) -> Option<(u32, usize)> {
    let digits = text.bytes().take_while(u8::is_ascii_digit).count();
    let next = text[digits..].chars().next();
    if digits == 0 || digits > 9 || next.is_some_and(|c| c.is_alphanumeric() || c == '_') {
        return None;
    }
    let number: u32 = text[..digits].parse().ok()?;
    (number > 0).then_some((number, digits))
}

/// The length of the leading run of `text` made of letters, digits and `extra`.
fn run(text: &str, extra: &str) -> usize {
    text.find(|c: char| !(c.is_ascii_alphanumeric() || extra.contains(c)))
        .unwrap_or(text.len())
}

/// `#N` or `owner/name#N` at the start of `text`, and its length.
fn hash_reference(text: &str) -> Option<(Written, usize)> {
    if let Some(rest) = text.strip_prefix('#') {
        let (number, digits) = number_at(rest)?;
        return Some(((None, number), 1 + digits));
    }
    let owner = run(text, "-");
    let rest = text[owner..].strip_prefix('/')?;
    let name = run(rest, "._-");
    let (number, digits) = number_at(rest[name..].strip_prefix('#')?)?;
    if owner == 0 || name == 0 {
        return None;
    }
    let length = owner + 1 + name + 1 + digits;
    Some(((Some(text[..owner + 1 + name].to_owned()), number), length))
}

/// `https://github.com/owner/name/issues/N` at the start of `text`, and its length.
fn url_reference(text: &str) -> Option<(Written, usize)> {
    let scheme = ["https://github.com/", "http://github.com/"]
        .into_iter()
        .find(|scheme| {
            text.get(..scheme.len())
                .is_some_and(|start| start.eq_ignore_ascii_case(scheme))
        })?
        .len();
    let rest = &text[scheme..];
    let owner = run(rest, "-");
    let after = rest[owner..].strip_prefix('/')?;
    let name = run(after, "._-");
    let (number, digits) = number_at(after[name..].strip_prefix("/issues/")?)?;
    if owner == 0 || name == 0 {
        return None;
    }
    let length = scheme + owner + 1 + name + "/issues/".len() + digits;
    Some(((Some(rest[..owner + 1 + name].to_owned()), number), length))
}

/// Every `#N` and `owner/name#N` in `text`, outside words, paths and links.
fn hash_references(text: &str) -> Vec<Written> {
    let mut found = Vec::new();
    let mut at = 0;
    while at < text.len() {
        if text.is_char_boundary(at)
            && starts_word(text, at)
            && let Some((written, length)) = hash_reference(&text[at..])
        {
            found.push(written);
            at += length;
        } else {
            at += 1;
        }
    }
    found
}

/// The references that follow a closing word: `Closes #1, owner/name#2`, `fixes: <issue link>`.
fn closing_words(text: &str) -> Vec<Written> {
    let mut found = Vec::new();
    let mut at = 0;
    while at < text.len() {
        let Some(word) = keyword_at(text, at) else {
            at += 1;
            continue;
        };
        at += word;
        let mut rest = text[at..].trim_start_matches(' ');
        rest = rest
            .strip_prefix(':')
            .unwrap_or(rest)
            .trim_start_matches(' ');
        while let Some((written, length)) = url_reference(rest).or_else(|| hash_reference(rest)) {
            found.push(written);
            rest = &rest[length..];
            let Some(next) = rest
                .trim_start_matches(' ')
                .strip_prefix(',')
                .map(|more| more.trim_start_matches(' '))
            else {
                break;
            };
            rest = next;
        }
        at = text.len() - rest.len();
    }
    found
}

/// The length of the closing word at `at`, when one stands there as a word of its own.
fn keyword_at(text: &str, at: usize) -> Option<usize> {
    if !text.is_char_boundary(at)
        || !text[..at]
            .chars()
            .next_back()
            .is_none_or(|c| !c.is_alphanumeric() && c != '_')
    {
        return None;
    }
    let word = KEYWORDS.iter().find(|word| {
        text.get(at..at + word.len())
            .is_some_and(|start| start.eq_ignore_ascii_case(word))
    })?;
    let next = text[at + word.len()..].chars().next();
    next.is_none_or(|c| !c.is_alphanumeric() && c != '_')
        .then_some(word.len())
}

#[cfg(test)]
mod tests;
