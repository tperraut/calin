//! What a shell command, and what it printed, say of a pull request it may have opened without
//! printing its address alone on a line (GitHub work spec, section 1). Pure, like `created`, and
//! as wary: a branch counts only where a branch stands, and a command that only reads is none.

use calin_proto::WorkKind;

use super::created::{ApiCall, is_dry_run, plain_word, value_of, visit_shell_commands};
use super::mine::MyPullRequest;

/// Programs that open no pull request, and the words of a loop the lexer takes for programs.
const NO_OPENERS: &[&str] = &[
    "[", "[[", "awk", "basename", "break", "case", "cat", "cd", "continue", "cut", "date", "diff",
    "dirname", "done", "echo", "egrep", "esac", "exit", "export", "false", "fi", "find", "for",
    "grep", "head", "jq", "ls", "mkdir", "printf", "pwd", "read", "rg", "sed", "set", "sleep",
    "sort", "tail", "tee", "test", "touch", "tr", "true", "uniq", "wc", "xargs",
];
/// Groups of `gh` commands that open no pull request. What is not here may be an extension or an
/// alias.
const GH_GROUPS: &[&str] = &[
    "auth", "browse", "config", "issue", "label", "project", "release", "repo", "run", "search",
    "status", "workflow",
];
/// Git's own commands but `push`. What is not here may be an alias or an extension.
const GIT_COMMANDS: &[&str] = &[
    "add",
    "am",
    "apply",
    "blame",
    "branch",
    "checkout",
    "cherry-pick",
    "clean",
    "clone",
    "commit",
    "config",
    "describe",
    "diff",
    "fetch",
    "for-each-ref",
    "init",
    "log",
    "ls-files",
    "ls-remote",
    "merge",
    "merge-base",
    "mv",
    "pull",
    "rebase",
    "reflog",
    "remote",
    "reset",
    "restore",
    "rev-list",
    "rev-parse",
    "rm",
    "show",
    "stash",
    "status",
    "symbolic-ref",
    "tag",
    "worktree",
];
/// Flags of `git` and of `git push` that take the next word.
const GIT_VALUED: [&str; 4] = ["-C", "-c", "--git-dir", "--work-tree"];
const PUSH_VALUED: [&str; 4] = ["-o", "--push-option", "--receive-pack", "--exec"];

/// A `gh pr create`, or the API call that does the same.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct PullRequestCreation {
    /// The `owner/name` it names, lowercase.
    pub repository: Option<String>,
    /// The head branch it names, when it is plain text: `owner:branch` for a fork's.
    pub head: Option<String>,
}

impl PullRequestCreation {
    /// Whether it can have made `pull`: nothing it names says otherwise.
    pub fn fits(&self, pull: &MyPullRequest) -> bool {
        let in_repository = |name: &String| *name == pull.repository;
        let of_head = |head: &String| match head.split_once(':') {
            None => !pull.from_fork && *head == pull.branch,
            Some((owner, branch)) => {
                let own = pull.repository.split('/').next();
                branch == pull.branch
                    && own.is_some_and(|own| own.eq_ignore_ascii_case(owner)) != pull.from_fork
            }
        };
        self.repository.as_ref().is_none_or(in_repository) && self.head.as_ref().is_none_or(of_head)
    }
}

/// What a command has to do with opening a pull request.
#[derive(Debug, Default, PartialEq, Eq)]
pub struct Opening {
    pub creations: Vec<PullRequestCreation>,
    /// The branches the other commands push, create or are given as a head.
    pub branches: Vec<String>,
    /// What one of its commands does is unknown: it may open any pull request.
    pub unknown: bool,
    pub pushes: bool,
}

impl Opening {
    pub fn may_open(&self) -> bool {
        self.unknown || !self.creations.is_empty()
    }

    /// Whether what the command printed can say something of a pull request it opened.
    pub fn speaks(&self) -> bool {
        self.may_open() || self.pushes
    }
}

pub fn opening_of(command: &str) -> Opening {
    let mut opening = Opening::default();
    visit_shell_commands(command, |program, args| match program {
        "gh" => opening.gh(args),
        "git" => opening.git(args),
        "curl" => opening.unknown |= args.iter().any(|arg| sends(arg)),
        _ if NO_OPENERS.contains(&program) => {}
        _ => opening.unknown_program(args),
    });
    opening
}

/// Whether a flag of `curl` makes it send something.
fn sends(arg: &str) -> bool {
    ["-X", "-d", "--request", "--data", "--json"]
        .iter()
        .any(|flag| arg.starts_with(flag))
}

impl Opening {
    fn gh(&mut self, args: &[String]) {
        let (repository, args) = without_repository(args);
        let args: Vec<String> = args
            .into_iter()
            .skip_while(|arg| arg.starts_with('-'))
            .collect();
        let rest = args.get(1..).unwrap_or_default();
        match args.first().map(String::as_str) {
            Some("pr") => {
                let creates = matches!(rest.first().map(String::as_str), Some("create" | "new"));
                if creates && !is_dry_run(rest) {
                    let head = value_of(rest, &["--head", "-H"]).and_then(plain_word);
                    self.creations
                        .push(PullRequestCreation { repository, head });
                }
            }
            Some("api") => {
                let call = ApiCall::read(rest);
                match call.creation() {
                    Some(made) if made.kind == WorkKind::PullRequest => {
                        self.creations.push(PullRequestCreation {
                            repository: made.repository.map(|name| name.to_ascii_lowercase()),
                            head: call.head,
                        });
                    }
                    Some(_) => {}
                    None => {
                        self.unknown |= call.posts
                            && (call.endpoint != Some("graphql")
                                || rest.iter().any(|arg| arg.contains("mutation")));
                    }
                }
            }
            Some(group) => self.unknown |= !GH_GROUPS.contains(&group),
            None => {}
        }
    }

    fn git(&mut self, args: &[String]) {
        let mut at = 0;
        while let Some(flag) = args.get(at).filter(|arg| arg.starts_with('-')) {
            at += if GIT_VALUED.contains(&flag.as_str()) {
                2
            } else {
                1
            };
        }
        let Some(command) = args.get(at) else {
            return;
        };
        let rest = &args[at + 1..];
        let created = match command.as_str() {
            "push" => {
                self.pushes = true;
                self.branches.extend(pushed(rest));
                None
            }
            "checkout" => value_of(rest, &["-b", "-B"]),
            "switch" => value_of(rest, &["-c", "-C", "--create", "--force-create"]),
            known if GIT_COMMANDS.contains(&known) => None,
            _ => return self.unknown_program(rest),
        };
        self.branches.extend(created.and_then(plain_word));
    }

    fn unknown_program(&mut self, args: &[String]) {
        self.unknown = true;
        let head = value_of(args, &["--head"]).and_then(plain_word);
        self.branches.extend(head);
        let refs = args
            .iter()
            .filter_map(|arg| arg.split_once("refs/heads/"))
            .filter_map(|(_, branch)| plain_word(branch));
        self.branches.extend(refs);
    }
}

/// `gh`'s arguments without `-R <repository>`, which may stand anywhere, and the `owner/name` it
/// says, lowercase: the end of `[host/]owner/name` or of an address.
fn without_repository(args: &[String]) -> (Option<String>, Vec<String>) {
    const FLAGS: [&str; 2] = ["--repo", "-R"];
    let named = value_of(args, &FLAGS)
        .and_then(plain_word)
        .and_then(|name| {
            let name = name.trim_end_matches(".git").to_ascii_lowercase();
            let mut parts = name.rsplit(['/', ':']);
            let (repo, owner) = (parts.next()?, parts.next()?);
            Some(format!("{owner}/{repo}"))
        });
    let mut rest = Vec::new();
    let mut words = args.iter();
    while let Some(word) = words.next() {
        if FLAGS.contains(&word.as_str()) {
            words.next();
        } else if !word.starts_with("--repo=") {
            rest.push(word.clone());
        }
    }
    (named, rest)
}

/// The branches `git push <remote> [+]<from>[:<to>]…` writes; one it deletes is none.
fn pushed(args: &[String]) -> Vec<String> {
    if args.iter().any(|arg| arg == "--delete" || arg == "-d") {
        return Vec::new();
    }
    let mut plain = Vec::new();
    let mut at = 0;
    while let Some(arg) = args.get(at) {
        if !arg.starts_with('-') {
            plain.push(arg.as_str());
        }
        at += if PUSH_VALUED.contains(&arg.as_str()) {
            2
        } else {
            1
        };
    }
    plain
        .into_iter()
        .skip(1)
        .filter(|refspec| !refspec.starts_with(':'))
        .map(|refspec| refspec.trim_start_matches('+'))
        .map(|refspec| refspec.split_once(':').map_or(refspec, |(_, to)| to))
        .map(|to| to.strip_prefix("refs/heads/").unwrap_or(to))
        .filter(|to| *to != "HEAD")
        .filter_map(plain_word)
        .collect()
}

/// The branches an output names where a branch stands: git's report of a push, GitHub's hint to
/// open a pull request for one, `refs/heads/<name>`, and `branch=<name>` as a tool prints it.
pub fn branches_printed(output: &str) -> Vec<String> {
    let mut found: Vec<String> = output.lines().filter_map(pushed_line).collect();
    for word in output.split_whitespace() {
        let named = word
            .strip_prefix("branch=")
            .or_else(|| Some(word.split_once("/pull/new/")?.1))
            .or_else(|| Some(word.split_once("refs/heads/")?.1));
        found.extend(named.map(|name| name.trim_matches(['\'', '"', ',']).to_owned()));
    }
    found.retain(|name| !name.is_empty());
    found
}

/// ` * [new branch]      HEAD -> fix`, `   1a2b3c4..5d6e7f8  fix -> fix`: what git prints of a ref
/// it pushed. A fetch prints `fix -> origin/fix`, a refused push begins with `!`.
fn pushed_line(line: &str) -> Option<String> {
    let line = line
        .trim_start()
        .trim_start_matches(['*', '+'])
        .trim_start();
    let summary_ends = match line.strip_prefix("[new branch]") {
        Some(rest) => rest,
        None => {
            let (range, rest) = line.split_once(char::is_whitespace)?;
            let (from, to) = range.split_once("..")?;
            let hex = |id: &str| id.len() >= 4 && id.bytes().all(|b| b.is_ascii_hexdigit());
            (hex(from) && hex(to.trim_start_matches('.'))).then_some(rest)?
        }
    };
    let mut words = summary_ends.split_whitespace().skip(1);
    (words.next() == Some("->")).then(|| words.next().map(str::to_owned))?
}

#[cfg(test)]
mod tests {
    use super::*;

    fn may_open(command: &str) -> bool {
        opening_of(command).may_open()
    }

    #[test]
    fn a_command_that_only_reads_opens_nothing() {
        for command in [
            "gh pr list --json url -q '.[].url'",
            "cd api && gh pr view 9 | tail -1",
            "rtk gh pr status",
            "until gh pr checks 9; do sleep 5; done",
            "for n in 1 2; do gh pr view $n; done",
            "gh pr edit 9 --add-label x",
            "gh api repos/acme/api/pulls",
            "gh api graphql -f query='query{viewer{login}}'",
            "gh api -X GET repos/acme/api/pulls -f state=all",
            "git log feature-x && git branch && git status",
            "git -C /api log",
            "echo \"$(gh pr list)\"",
            "curl -s https://api.github.com/repos/acme/api/pulls",
            "git push origin feature-x",
            "gh pr list --json url 2>&1 | head -10",
            "gh pr list >urls.txt 2>>log && cat <urls.txt",
            "gh pr list &>/dev/null; gh pr view 9 >&2 2>&-",
            "gh -R acme/api pr list",
            "gh pr --repo=acme/api list",
            "/opt/homebrew/bin/rtk gh pr list",
            "/usr/bin/env gh pr list",
            "gh pr create --dry-run --fill",
        ] {
            assert!(!may_open(command), "{command}");
        }
    }

    #[test]
    fn a_creation_and_a_program_nobody_knows_may_open_one() {
        for command in [
            "gh pr create --fill",
            "gh pr new --fill",
            "gh stack submit",
            "gh api repos/acme/api/pulls -f head=x -f base=main",
            "gh api graphql -f query='mutation{createPullRequest}'",
            "./publish.sh",
            "cd api && bash publish.sh",
            "url=\"$(./publish.sh)\"; echo \"$url\"",
            "2>&1 ./publish.sh >log",
            "diff <(./publish.sh) urls.txt",
            "url=\"$(gh pr create --fill)\"",
            "bash -c \"url=$(gh pr create --fill)\"",
            "gh -R acme/api pr create --fill",
            "/opt/homebrew/bin/rtk proxy gh pr new",
            "git town propose",
            "curl -X POST https://api.github.com/repos/acme/api/pulls -d @pr.json",
        ] {
            assert!(may_open(command), "{command}");
        }
    }

    fn creations(command: &str) -> Vec<(Option<String>, Option<String>)> {
        let made = opening_of(command).creations.into_iter();
        made.map(|one| (one.repository, one.head)).collect()
    }

    #[test]
    fn a_creation_says_its_repository_and_head_when_it_has_them() {
        let made = |repository: Option<&str>, head: Option<&str>| {
            vec![(repository.map(str::to_owned), head.map(str::to_owned))]
        };
        for (command, repository, head) in [
            ("gh pr create --head fix --fill", None, Some("fix")),
            ("gh pr create -H me:tp/fix", None, Some("me:tp/fix")),
            ("rtk gh pr create --head=fix", None, Some("fix")),
            ("url=\"$(gh pr create -H fix)\"", None, Some("fix")),
            ("gh pr create --head \"$BRANCH\"", None, None),
            ("gh pr create --fill", None, None),
            ("gh pr create -R Acme/API", Some("acme/api"), None),
            ("gh -R github.com/acme/api pr new", Some("acme/api"), None),
            (
                "gh pr --repo=https://github.com/acme/api.git create",
                Some("acme/api"),
                None,
            ),
            (
                "gh api repos/Acme/api/pulls -f title=T -f head=fix -f base=main",
                Some("acme/api"),
                Some("fix"),
            ),
        ] {
            assert_eq!(creations(command), made(repository, head), "{command}");
        }
        assert!(creations("gh issue create --title T").is_empty());
        assert!(creations("gh pr list --head fix").is_empty());
    }

    #[test]
    fn a_creation_fits_the_pull_request_nothing_it_names_contradicts() {
        let pull = |from_fork| MyPullRequest {
            repository: "acme/api".to_owned(),
            number: 9,
            url: String::new(),
            title: String::new(),
            branch: "fix".to_owned(),
            from_fork,
            created_at: 0,
        };
        let fits = |command: &str, from_fork| {
            let made = opening_of(command).creations.remove(0);
            made.fits(&pull(from_fork))
        };
        for (command, own, fork) in [
            ("gh pr create --fill", true, true),
            ("gh pr create --head fix", true, false),
            ("gh pr create --head acme:fix", true, false),
            ("gh pr create --head me:fix", false, true),
            ("gh pr create --head other", false, false),
            ("gh pr create -R acme/web --head fix", false, false),
        ] {
            assert_eq!(
                (fits(command, false), fits(command, true)),
                (own, fork),
                "{command}"
            );
        }
    }

    #[test]
    fn a_command_names_a_branch_only_where_a_branch_stands() {
        for command in [
            "git push -u origin fix",
            "git -C /api push origin +HEAD:fix",
            "git push origin HEAD:refs/heads/fix",
            "git push -o ci.skip origin main:fix",
            "git checkout -b fix origin/main",
            "git switch -c fix",
            "./publish.sh --head fix",
            "./publish.sh refs/heads/fix",
        ] {
            assert_eq!(opening_of(command).branches, ["fix"], "{command}");
        }
        for command in [
            "cargo test fix",
            "git log fix",
            "git log refs/heads/fix",
            "git push origin --delete fix",
            "git push origin :fix",
            "git push origin \"$BRANCH\"",
            "git push origin HEAD",
            "git push fix",
            "git commit -m fix",
            "gh pr list --head fix",
            "curl -H fix https://example.com",
        ] {
            assert!(opening_of(command).branches.is_empty(), "{command}");
        }
    }

    #[test]
    fn an_output_names_a_branch_only_where_a_branch_stands() {
        for output in [
            " * [new branch]      HEAD -> fix",
            "   1a2b3c4..5d6e7f8  fix -> fix",
            " + 1a2b3c4...5d6e7f8 fix -> fix (forced update)",
            "remote:      https://github.com/acme/api/pull/new/fix",
            "installed\nbranch=fix\ncommit=1",
            "created refs/heads/fix",
        ] {
            assert_eq!(branches_printed(output), ["fix"], "{output}");
        }
        for output in [
            "fix",
            "fix: ok",
            "  renamed: a -> fix",
            " * [new branch]      fix -> origin/fix",
            " ! [rejected]        fix -> fix (fetch first)",
            "mybranch=fix",
        ] {
            assert!(
                !branches_printed(output).contains(&"fix".to_owned()),
                "{output}"
            );
        }
    }
}
