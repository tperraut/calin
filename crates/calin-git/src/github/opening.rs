//! What a shell command, and what it printed, say of a pull request it may have opened without
//! printing its address alone on a line (GitHub work spec, section 1). Pure, like `created`, and
//! as wary: a branch counts only where a branch stands, and a command that only reads is none.

use calin_proto::WorkKind;

use super::created::{ApiCall, gh, plain_word, value_of, visit_shell_commands};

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

/// What a command has to do with opening a pull request.
#[derive(Debug, Default, PartialEq, Eq)]
pub struct Opening {
    /// The head branch each `gh pr create` or its API call names; `None` when it names none.
    pub creations: Vec<Option<String>>,
    /// The branches the other commands push, create or are given as a head.
    pub branches: Vec<String>,
    /// One of its commands may open a pull request: it creates one, or what it does is unknown.
    pub may_open: bool,
    pub pushes: bool,
}

impl Opening {
    /// Whether what the command printed can say something of a pull request it opened.
    pub fn speaks(&self) -> bool {
        self.may_open || self.pushes
    }
}

pub fn opening_of(command: &str) -> Opening {
    let mut opening = Opening::default();
    visit_shell_commands(command, |program, args| match program {
        "gh" => opening.gh(args),
        "git" => opening.git(args),
        "curl" => opening.may_open |= args.iter().any(|arg| sends(arg)),
        _ if NO_OPENERS.contains(&program) => {}
        _ => opening.unknown(args),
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
        let mut creations = Vec::new();
        gh(args, &mut creations);
        let heads = creations
            .into_iter()
            .filter(|one| one.kind == WorkKind::PullRequest)
            .map(|one| one.head.map(|head| branch_of_head(&head).to_owned()));
        let before = self.creations.len();
        self.creations.extend(heads);
        let rest = args.get(1..).unwrap_or_default();
        self.may_open |= self.creations.len() > before
            || match args.first().map(String::as_str) {
                Some("api") => {
                    let call = ApiCall::read(rest);
                    call.posts
                        && (call.endpoint != Some("graphql")
                            || rest.iter().any(|arg| arg.contains("mutation")))
                }
                Some("pr") | None => false,
                Some(group) => !GH_GROUPS.contains(&group),
            };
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
            _ => return self.unknown(rest),
        };
        self.branches.extend(created.and_then(plain_word));
    }

    fn unknown(&mut self, args: &[String]) {
        self.may_open = true;
        let head = value_of(args, &["--head"]).and_then(plain_word);
        self.branches.extend(head);
        let refs = args
            .iter()
            .filter_map(|arg| arg.split_once("refs/heads/"))
            .filter_map(|(_, branch)| plain_word(branch));
        self.branches.extend(refs);
    }
}

/// The branch of a head, which names the owner of a fork as `owner:branch`.
fn branch_of_head(head: &str) -> &str {
    head.split_once(':').map_or(head, |(_, branch)| branch)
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
        opening_of(command).may_open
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
            "git town propose",
            "curl -X POST https://api.github.com/repos/acme/api/pulls -d @pr.json",
        ] {
            assert!(may_open(command), "{command}");
        }
    }

    #[test]
    fn a_creation_says_its_head_when_it_has_one() {
        let creations = |command| opening_of(command).creations;
        let head = |name: &str| vec![Some(name.to_owned())];
        assert_eq!(creations("gh pr create --head fix --fill"), head("fix"));
        assert_eq!(creations("gh pr create -H me:tp/fix"), head("tp/fix"));
        assert_eq!(creations("rtk gh pr create --head=fix"), head("fix"));
        let api = "gh api repos/acme/api/pulls -f title=T -f head=fix -f base=main";
        assert_eq!(creations(api), head("fix"));
        assert_eq!(creations("url=\"$(gh pr create -H fix)\""), head("fix"));
        assert_eq!(creations("gh pr create --head \"$BRANCH\""), [None]);
        assert_eq!(creations("gh pr create --fill"), [None]);
        assert!(creations("gh issue create --title T").is_empty());
        assert!(creations("gh pr list --head fix").is_empty());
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
