//! The one rule of cleaning up a session's merged work (workspace spec,
//! section 2, "Cleaning up merged work"): what a clean-up may do to one
//! `write` repo of one session, and why not. Pure: the facts are read
//! beforehand, with no git and no network here.

use calin_proto::{CleanupMerged, PullRequestState};

/// What removing a worktree, and deleting its branch with it, would lose.
/// `POST /worktrees/remove` and the clean-up both decide with it.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(crate) struct Unsaved {
    /// Paths with uncommitted changes in the worktree.
    pub(crate) uncommitted: u32,
    /// Commits no remote has.
    pub(crate) commits: u32,
}

impl Unsaved {
    /// From what a worktree holds (`calin_git::WorktreeStatus`). `kept`: every
    /// commit of the branch is in a branch that stays (its target, its
    /// parent's), so none is lost even when no remote has it.
    pub(crate) fn of(uncommitted: u32, unpushed: u32, kept: bool) -> Self {
        Self {
            uncommitted,
            commits: if kept { 0 } else { unpushed },
        }
    }

    /// What would be lost, in words; `None` when nothing would.
    pub(crate) fn words(&self) -> Option<String> {
        let mut lost = Vec::new();
        if self.uncommitted > 0 {
            lost.push(format!("{} uncommitted paths", self.uncommitted));
        }
        if self.commits > 0 {
            lost.push(format!("{} unpushed commits", self.commits));
        }
        (!lost.is_empty()).then(|| lost.join(" and "))
    }
}

/// Which clean-up asks.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Scope {
    /// One task's tree, as it is being archived.
    Task,
    /// Everything no active task uses (Settings).
    Unused,
}

/// What is known of one `write` repo of one session, read just before.
#[derive(Clone, Debug)]
pub(crate) struct Facts<'a> {
    pub(crate) scope: Scope,
    /// The session's status, when it is queued, preparing, running or waiting.
    pub(crate) busy: Option<&'a str>,
    /// The root of the session's tree is archived.
    pub(crate) archived: bool,
    /// The branch is one Calin made for this session (`calin_git::is_session_branch`).
    pub(crate) calin_branch: bool,
    /// The worktree is on disk.
    pub(crate) worktree: bool,
    pub(crate) uncommitted: u32,
    /// Commits of the branch no remote has (`calin_git::WorktreeStatus::unpushed`).
    pub(crate) unpushed: u32,
    /// The branch exists in the clone.
    pub(crate) branch_exists: bool,
    pub(crate) default_branch: bool,
    /// Checked out in a work tree that is not this session's own worktree.
    pub(crate) checked_out_elsewhere: bool,
    /// A session outside this tree whose root is not archived works on it.
    pub(crate) used_by_active: bool,
    /// An open or draft pull request the server knows of targets it.
    pub(crate) base_of_open_pull: bool,
    /// The session's pull request on this branch, and its state as last known.
    pub(crate) pull: Option<(u32, PullRequestState)>,
    /// The branch its changes are measured against (workspace spec, section 8).
    pub(crate) target: Option<&'a str>,
    /// Its tip is an ancestor of `target`; `None` when that is not known.
    pub(crate) in_target: Option<bool>,
    /// Commits beyond the commit it started from.
    pub(crate) own_commits: Option<u32>,
    /// A child session's tip is in its parent's branch, and that branch is merged.
    pub(crate) in_merged_parent: bool,
}

/// What a clean-up may do to that repo.
#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) enum Verdict {
    /// Neither a worktree nor a branch is left: nothing to say.
    Nothing,
    /// Left as it is, and why.
    Skip(String),
    /// Removes the worktree when `worktree`, and deletes the branch when
    /// `branch` says why it is merged; else `branch` says why it stays.
    Clean {
        worktree: bool,
        branch: Result<CleanupMerged, String>,
        unsaved: Unsaved,
    },
}

impl Verdict {
    /// The branch may go.
    pub(crate) fn merged(&self) -> Option<&CleanupMerged> {
        match self {
            Verdict::Clean {
                branch: Ok(merged), ..
            } => Some(merged),
            _ => None,
        }
    }
}

/// The rule (workspace spec, section 2, "Cleaning up merged work").
pub(crate) fn decide(facts: &Facts<'_>) -> Verdict {
    if let Some(status) = facts.busy {
        return Verdict::Skip(format!(
            "the task is {status}: its agent may still work there"
        ));
    }
    if facts.scope == Scope::Unused && !facts.archived {
        return Verdict::Skip("in use: its task is not archived".to_owned());
    }
    if !facts.worktree && !facts.branch_exists {
        return Verdict::Nothing;
    }
    let branch = branch(facts);
    if !facts.worktree
        && let Err(why) = &branch
    {
        return Verdict::Skip(format!("worktree already gone; branch kept: {why}"));
    }
    // Commits in a branch that stays are not lost with this one.
    let kept = matches!(
        branch,
        Ok(CleanupMerged::Target { .. } | CleanupMerged::Parent | CleanupMerged::Empty)
    );
    let uncommitted = if facts.worktree { facts.uncommitted } else { 0 };
    Verdict::Clean {
        worktree: facts.worktree,
        branch,
        unsaved: Unsaved::of(uncommitted, facts.unpushed, kept),
    }
}

/// Why the branch may be deleted, or why it stays.
fn branch(facts: &Facts<'_>) -> Result<CleanupMerged, String> {
    use PullRequestState::{Closed, Draft, Merged, Open};
    if !facts.branch_exists {
        return Err("already deleted".to_owned());
    }
    let refused = [
        (
            !facts.calin_branch,
            "not a branch Calin created for this task",
        ),
        (facts.default_branch, "the repository's default branch"),
        (
            facts.checked_out_elsewhere,
            "checked out in another worktree",
        ),
        (facts.used_by_active, "a task that is not archived uses it"),
        (facts.base_of_open_pull, "an open pull request targets it"),
    ];
    if let Some((_, why)) = refused.iter().find(|(refuse, _)| *refuse) {
        return Err((*why).to_owned());
    }
    if let Some((number, Merged)) = facts.pull {
        return Ok(CleanupMerged::PullRequest { number });
    }
    // Nothing delivered: deleting it loses nothing, unless work waits uncommitted.
    if facts.pull.is_none() && facts.own_commits == Some(0) {
        return match facts.worktree && facts.uncommitted > 0 {
            true => Err("nothing committed, and its worktree holds uncommitted work".to_owned()),
            false => Ok(CleanupMerged::Empty),
        };
    }
    if let (Some(true), Some(target)) = (facts.in_target, facts.target) {
        return Ok(CleanupMerged::Target {
            target: target.to_owned(),
        });
    }
    if facts.in_merged_parent {
        return Ok(CleanupMerged::Parent);
    }
    Err(match facts.pull {
        Some((number, Open | Draft)) => format!("not merged: pull request #{number} is still open"),
        Some((number, Closed)) => {
            format!("not merged: pull request #{number} was closed without merging")
        }
        _ => match facts.target {
            Some(target) => format!("not merged: its commits are not in {target}"),
            None => "not merged: no pull request, and no branch to compare it with".to_owned(),
        },
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    /// An archived task whose branch's pull request is merged, nothing unsaved.
    fn merged() -> Facts<'static> {
        Facts {
            scope: Scope::Unused,
            busy: None,
            archived: true,
            calin_branch: true,
            worktree: true,
            uncommitted: 0,
            unpushed: 0,
            branch_exists: true,
            default_branch: false,
            checked_out_elsewhere: false,
            used_by_active: false,
            base_of_open_pull: false,
            pull: Some((7, PullRequestState::Merged)),
            target: Some("main"),
            in_target: Some(false),
            own_commits: Some(2),
            in_merged_parent: false,
        }
    }

    fn clean(branch: Result<CleanupMerged, &str>, uncommitted: u32, commits: u32) -> Verdict {
        Verdict::Clean {
            worktree: true,
            branch: branch.map_err(str::to_owned),
            unsaved: Unsaved {
                uncommitted,
                commits,
            },
        }
    }

    fn skip(why: &str) -> Verdict {
        Verdict::Skip(why.to_owned())
    }

    #[test]
    fn the_rule_as_a_table() {
        use PullRequestState::{Closed, Draft, Open};
        let pull = Ok(CleanupMerged::PullRequest { number: 7 });
        let gone_ok = || Ok(CleanupMerged::PullRequest { number: 7 });
        let target = || {
            Ok(CleanupMerged::Target {
                target: "main".into(),
            })
        };
        type Change = fn(&mut Facts<'static>);
        let rows: Vec<(&str, Change, Verdict)> = vec![
            ("merged pull request", |_| {}, clean(pull.clone(), 0, 0)),
            (
                "merged by ancestry, no pull request",
                |f| (f.pull, f.in_target) = (None, Some(true)),
                clean(target(), 0, 0),
            ),
            (
                "merged by ancestry: commits no remote has stay in the target",
                |f| (f.pull, f.in_target, f.unpushed) = (None, Some(true), 3),
                clean(target(), 0, 0),
            ),
            (
                "squash merged: only the pull request says it, unpushed commits count",
                |f| f.unpushed = 1,
                clean(pull.clone(), 0, 1),
            ),
            (
                "uncommitted work is unsaved",
                |f| f.uncommitted = 2,
                clean(pull.clone(), 2, 0),
            ),
            (
                "open pull request",
                |f| f.pull = Some((7, Open)),
                clean(Err("not merged: pull request #7 is still open"), 0, 0),
            ),
            (
                "draft pull request",
                |f| f.pull = Some((7, Draft)),
                clean(Err("not merged: pull request #7 is still open"), 0, 0),
            ),
            (
                "closed without merge",
                |f| f.pull = Some((7, Closed)),
                clean(
                    Err("not merged: pull request #7 was closed without merging"),
                    0,
                    0,
                ),
            ),
            (
                "closed, but its commits are in the target",
                |f| (f.pull, f.in_target) = (Some((7, Closed)), Some(true)),
                clean(target(), 0, 0),
            ),
            (
                "no pull request and not in the target: its unpushed commits are kept",
                |f| (f.pull, f.unpushed) = (None, 2),
                clean(Err("not merged: its commits are not in main"), 0, 2),
            ),
            (
                "no target known",
                |f| (f.pull, f.target, f.in_target) = (None, None, None),
                clean(
                    Err("not merged: no pull request, and no branch to compare it with"),
                    0,
                    0,
                ),
            ),
            (
                "empty: no commit, no pull request",
                |f| (f.pull, f.own_commits, f.in_target) = (None, Some(0), Some(true)),
                clean(Ok(CleanupMerged::Empty), 0, 0),
            ),
            (
                "empty but uncommitted work: kept",
                |f| (f.pull, f.own_commits, f.uncommitted) = (None, Some(0), 1),
                clean(
                    Err("nothing committed, and its worktree holds uncommitted work"),
                    1,
                    0,
                ),
            ),
            (
                "a child's branch in its merged parent's",
                |f| (f.pull, f.target, f.in_target, f.in_merged_parent) = (None, None, None, true),
                clean(Ok(CleanupMerged::Parent), 0, 0),
            ),
            (
                "not Calin's branch",
                |f| f.calin_branch = false,
                clean(Err("not a branch Calin created for this task"), 0, 0),
            ),
            (
                "the default branch",
                |f| f.default_branch = true,
                clean(Err("the repository's default branch"), 0, 0),
            ),
            (
                "checked out elsewhere",
                |f| f.checked_out_elsewhere = true,
                clean(Err("checked out in another worktree"), 0, 0),
            ),
            (
                "used by an active task",
                |f| f.used_by_active = true,
                clean(Err("a task that is not archived uses it"), 0, 0),
            ),
            (
                "the base of an open pull request",
                |f| f.base_of_open_pull = true,
                clean(Err("an open pull request targets it"), 0, 0),
            ),
            (
                "a busy session",
                |f| f.busy = Some("running"),
                skip("the task is running: its agent may still work there"),
            ),
            (
                "an active task in Settings",
                |f| f.archived = false,
                skip("in use: its task is not archived"),
            ),
            (
                "an active task being archived",
                |f| (f.archived, f.scope) = (false, Scope::Task),
                clean(pull.clone(), 0, 0),
            ),
            (
                "the worktree already gone, the branch merged",
                |f| f.worktree = false,
                Verdict::Clean {
                    worktree: false,
                    branch: gone_ok(),
                    unsaved: Unsaved::default(),
                },
            ),
            (
                "the worktree already gone, the branch kept",
                |f| (f.worktree, f.pull) = (false, Some((7, Open))),
                skip(
                    "worktree already gone; branch kept: not merged: pull request #7 is still open",
                ),
            ),
            (
                "the worktree gone, uncommitted counts nothing there",
                |f| (f.worktree, f.uncommitted) = (false, 4),
                Verdict::Clean {
                    worktree: false,
                    branch: gone_ok(),
                    unsaved: Unsaved::default(),
                },
            ),
            (
                "the branch already deleted, the worktree still there",
                |f| f.branch_exists = false,
                clean(Err("already deleted"), 0, 0),
            ),
            (
                "neither is left",
                |f| (f.worktree, f.branch_exists) = (false, false),
                Verdict::Nothing,
            ),
        ];
        for (name, change, expected) in rows {
            let mut facts = merged();
            change(&mut facts);
            assert_eq!(decide(&facts), expected, "{name}");
        }
    }

    #[test]
    fn unsaved_work_is_said_in_words_and_kept_commits_are_not_lost() {
        assert_eq!(Unsaved::of(0, 0, false).words(), None);
        assert_eq!(
            Unsaved::of(1, 2, false).words().as_deref(),
            Some("1 uncommitted paths and 2 unpushed commits")
        );
        assert_eq!(
            Unsaved::of(0, 2, true).words(),
            None,
            "commits in a branch that stays"
        );
    }
}
