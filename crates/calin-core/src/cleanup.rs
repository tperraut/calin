//! The one rule of cleaning up a session's merged work (workspace spec,
//! section 2, "Cleaning up merged work"): what a clean-up may do to one
//! `write` repo of one session, and why not. Pure: the facts are read
//! beforehand, with no git and no network here.

use calin_proto::CleanupMerged;

/// What removing a worktree, and deleting its branch with it, would lose.
/// `POST /worktrees/remove` and the clean-up both decide with it.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(crate) struct Unsaved {
    /// Paths with uncommitted changes in the worktree.
    pub(crate) uncommitted: u32,
    /// Commits nothing else has: no remote, no branch that stays.
    pub(crate) commits: u32,
}

impl Unsaved {
    /// From what a worktree holds (`calin_git::WorktreeStatus`). `merged`:
    /// every commit of the branch is in work that was delivered (its pull
    /// request's head, its target, its parent's branch), so none of them is
    /// lost even when no remote has it. `stray` commits (a detached `HEAD`)
    /// are lost whatever the branch is.
    pub(crate) fn of(uncommitted: u32, unpushed: u32, stray: u32, merged: bool) -> Self {
        Self {
            uncommitted,
            commits: if merged { 0 } else { unpushed } + stray,
        }
    }

    /// No limit: `POST /worktrees/remove` with `discard_unsaved`.
    pub(crate) const ANY: Self = Self {
        uncommitted: u32::MAX,
        commits: u32::MAX,
    };

    /// Neither kind of work goes past what `limit` allows.
    pub(crate) fn within(&self, limit: &Self) -> bool {
        self.uncommitted <= limit.uncommitted && self.commits <= limit.commits
    }

    /// What would be lost beyond `limit`, in words; `None` when nothing would.
    pub(crate) fn beyond(&self, limit: &Self) -> Option<String> {
        self.words().filter(|_| !self.within(limit))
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

/// A merged pull request on the branch, with what makes it count.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) struct MergedPull<'a> {
    pub(crate) number: u32,
    /// Commits of the branch, here and on origin, that are not in the pull
    /// request's last commit; `None` when that commit is not known here.
    pub(crate) after: Option<u32>,
    /// The branch it was merged into.
    pub(crate) base: Option<&'a str>,
    /// That branch is the default branch, or is in it.
    pub(crate) base_merged: bool,
}

/// How a branch's work was delivered, as far as it is known.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) struct Delivery<'a> {
    /// An open or draft pull request on the branch.
    pub(crate) open_pull: Option<u32>,
    pub(crate) merged_pull: Option<MergedPull<'a>>,
    /// A pull request on the branch closed without merge.
    pub(crate) closed_pull: Option<u32>,
    /// The branch its changes are measured against (workspace spec, section 8).
    pub(crate) target: Option<&'a str>,
    /// `target` is the default branch, or is in it.
    pub(crate) target_merged: bool,
    /// Its tip is an ancestor of `target`; `None` when that is not known.
    pub(crate) in_target: Option<bool>,
    /// Commits beyond the commit it started from.
    pub(crate) own_commits: Option<u32>,
    /// A child session's tip is in its parent's branch, and that branch is merged.
    pub(crate) in_merged_parent: bool,
}

/// What is known of the branch of the same name on `origin`.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub(crate) struct Remote {
    /// The clone knows of one.
    pub(crate) exists: bool,
    /// It has commits the local branch does not.
    pub(crate) ahead: bool,
    /// The repo's pull requests were read since the server started: without
    /// that, an open pull request on it, or based on it, could not be known.
    pub(crate) pulls_known: bool,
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
    /// Commits of the worktree's `HEAD` that no branch and no remote has.
    pub(crate) stray: u32,
    /// The branch exists in the clone.
    pub(crate) branch_exists: bool,
    pub(crate) default_branch: bool,
    /// Checked out in a work tree that is not this session's own worktree.
    pub(crate) checked_out_elsewhere: bool,
    /// A session outside this tree whose root is not archived works on it.
    pub(crate) used_by_active: bool,
    /// An open or draft pull request the server knows of targets it.
    pub(crate) base_of_open_pull: bool,
    pub(crate) delivery: Delivery<'a>,
    pub(crate) remote: Remote,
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
    /// `remote_kept` says why the branch on `origin` stays when it does.
    Clean {
        worktree: bool,
        branch: Result<CleanupMerged, String>,
        remote_kept: Option<String>,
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

/// Why the branch on `origin` stays though the local one goes.
pub(crate) const PULLS_UNKNOWN: &str =
    "this repo's pull requests were not read since the server started";

pub(crate) fn skip_reason(scope: Scope, busy: Option<&str>, archived: bool) -> Option<String> {
    if let Some(status) = busy {
        return Some(format!(
            "the task is {status}: its agent may still work there"
        ));
    }
    (scope == Scope::Unused && !archived).then(|| "its task is not archived".to_owned())
}

/// The rule (workspace spec, section 2, "Cleaning up merged work").
pub(crate) fn decide(facts: &Facts<'_>) -> Verdict {
    if let Some(reason) = skip_reason(facts.scope, facts.busy, facts.archived) {
        return Verdict::Skip(reason);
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
    let remote_kept = match (&branch, facts.remote) {
        (
            Ok(_),
            Remote {
                exists: true,
                ahead: true,
                ..
            },
        ) => Some(calin_git::ORIGIN_AHEAD.to_owned()),
        (
            Ok(_),
            Remote {
                exists: true,
                pulls_known: false,
                ..
            },
        ) => Some(PULLS_UNKNOWN.to_owned()),
        _ => None,
    };
    let uncommitted = if facts.worktree { facts.uncommitted } else { 0 };
    let stray = if facts.worktree { facts.stray } else { 0 };
    Verdict::Clean {
        worktree: facts.worktree,
        unsaved: Unsaved::of(uncommitted, facts.unpushed, stray, branch.is_ok()),
        branch,
        remote_kept,
    }
}

/// Why the branch may be deleted, or why it stays.
fn branch(facts: &Facts<'_>) -> Result<CleanupMerged, String> {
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
    delivered(&facts.delivery, facts.worktree && facts.uncommitted > 0)
}

/// Whether a branch's work was delivered, and how; or why it was not. Also
/// says it of a branch a clean-up never deletes (one an agent made itself).
pub(crate) fn delivered(
    delivery: &Delivery<'_>,
    uncommitted: bool,
) -> Result<CleanupMerged, String> {
    // An open pull request is work in progress: its head branch stays,
    // whatever else is merged or in the target.
    if let Some(number) = delivery.open_pull {
        return Err(format!("not merged: pull request #{number} is still open"));
    }
    let any_pull = delivery.merged_pull.is_some() || delivery.closed_pull.is_some();
    // Merged by pull request only when every commit, here and on origin, is
    // in what it merged, and it merged into a branch that is merged itself.
    let by_pull = delivery.merged_pull.map(|pull| {
        let number = pull.number;
        match (pull.after, pull.base_merged) {
            (Some(0), true) => Ok(CleanupMerged::PullRequest { number }),
            (Some(0), false) => Err(format!(
                "not merged: pull request #{number} was merged into {}, which is not merged",
                pull.base.unwrap_or("another branch")
            )),
            (Some(after), _) => Err(format!(
                "not merged: {after} {} after pull request #{number} was merged",
                if after == 1 { "commit" } else { "commits" }
            )),
            (None, _) => Err(format!(
                "not merged: pull request #{number} is merged, but its last commit is not known here"
            )),
        }
    });
    if let Some(Ok(merged)) = by_pull {
        return Ok(merged);
    }
    // Nothing delivered: deleting it loses nothing, unless work waits uncommitted.
    if !any_pull && delivery.own_commits == Some(0) {
        return match uncommitted {
            true => Err("nothing committed, and its worktree holds uncommitted work".to_owned()),
            false => Ok(CleanupMerged::Empty),
        };
    }
    if let (Some(true), Some(target), true) =
        (delivery.in_target, delivery.target, delivery.target_merged)
    {
        return Ok(CleanupMerged::Target {
            target: target.to_owned(),
        });
    }
    if delivery.in_merged_parent {
        return Ok(CleanupMerged::Parent);
    }
    Err(if let Some(Err(why)) = by_pull {
        why
    } else if let Some(number) = delivery.closed_pull {
        format!("not merged: pull request #{number} was closed without merging")
    } else {
        match delivery.target {
            Some(target) => format!("not merged: its commits are not in {target}"),
            None => "not merged: no pull request, and no branch to compare it with".to_owned(),
        }
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    /// An archived task whose branch's pull request is merged into `main`
    /// with the branch's tip as its last commit, nothing unsaved.
    fn merged() -> Facts<'static> {
        Facts {
            scope: Scope::Unused,
            busy: None,
            archived: true,
            calin_branch: true,
            worktree: true,
            uncommitted: 0,
            unpushed: 0,
            stray: 0,
            branch_exists: true,
            default_branch: false,
            checked_out_elsewhere: false,
            used_by_active: false,
            base_of_open_pull: false,
            delivery: Delivery {
                open_pull: None,
                merged_pull: Some(MergedPull {
                    number: 7,
                    after: Some(0),
                    base: Some("main"),
                    base_merged: true,
                }),
                closed_pull: None,
                target: Some("main"),
                target_merged: true,
                in_target: Some(false),
                own_commits: Some(2),
                in_merged_parent: false,
            },
            remote: Remote {
                exists: false,
                ahead: false,
                pulls_known: true,
            },
        }
    }

    fn with(
        branch: Result<CleanupMerged, &str>,
        remote_kept: Option<&str>,
        uncommitted: u32,
        commits: u32,
    ) -> Verdict {
        Verdict::Clean {
            worktree: true,
            branch: branch.map_err(str::to_owned),
            remote_kept: remote_kept.map(str::to_owned),
            unsaved: Unsaved {
                uncommitted,
                commits,
            },
        }
    }

    fn clean(branch: Result<CleanupMerged, &str>, uncommitted: u32, commits: u32) -> Verdict {
        with(branch, None, uncommitted, commits)
    }

    fn skip(why: &str) -> Verdict {
        Verdict::Skip(why.to_owned())
    }

    fn pull() -> Result<CleanupMerged, &'static str> {
        Ok(CleanupMerged::PullRequest { number: 7 })
    }

    fn target() -> Result<CleanupMerged, &'static str> {
        Ok(CleanupMerged::Target {
            target: "main".into(),
        })
    }

    /// The pull request's facts, changed.
    fn merged_pull<'f>(f: &'f mut Facts<'static>) -> &'f mut MergedPull<'static> {
        f.delivery.merged_pull.as_mut().unwrap()
    }

    #[test]
    fn the_rule_as_a_table() {
        type Change = fn(&mut Facts<'static>);
        let rows: Vec<(&str, Change, Verdict)> = vec![
            ("merged pull request", |_| {}, clean(pull(), 0, 0)),
            (
                "merged pull request: its commits are in it even when no remote has them",
                |f| f.unpushed = 1,
                clean(pull(), 0, 0),
            ),
            (
                "a commit pushed after the merge",
                |f| merged_pull(f).after = Some(1),
                clean(
                    Err("not merged: 1 commit after pull request #7 was merged"),
                    0,
                    0,
                ),
            ),
            (
                "commits after the merge, unpushed: kept, and counted",
                |f| (merged_pull(f).after, f.unpushed) = (Some(2), 2),
                clean(
                    Err("not merged: 2 commits after pull request #7 was merged"),
                    0,
                    2,
                ),
            ),
            (
                "commits after the merge, but in the target",
                |f| (merged_pull(f).after, f.delivery.in_target) = (Some(1), Some(true)),
                clean(target(), 0, 0),
            ),
            (
                "the pull request's last commit is not known",
                |f| merged_pull(f).after = None,
                clean(
                    Err(
                        "not merged: pull request #7 is merged, but its last commit is not known here",
                    ),
                    0,
                    0,
                ),
            ),
            (
                "stacked: merged into a branch that is not merged",
                |f| (merged_pull(f).base, merged_pull(f).base_merged) = (Some("feature"), false),
                clean(
                    Err("not merged: pull request #7 was merged into feature, which is not merged"),
                    0,
                    0,
                ),
            ),
            (
                "an open pull request beside the merged one",
                |f| f.delivery.open_pull = Some(8),
                clean(Err("not merged: pull request #8 is still open"), 0, 0),
            ),
            (
                "an open pull request whose commits are in the target keeps its branch",
                |f| {
                    (
                        f.delivery.merged_pull,
                        f.delivery.open_pull,
                        f.delivery.in_target,
                    ) = (None, Some(8), Some(true))
                },
                clean(Err("not merged: pull request #8 is still open"), 0, 0),
            ),
            (
                "merged by ancestry, no pull request",
                |f| (f.delivery.merged_pull, f.delivery.in_target) = (None, Some(true)),
                clean(target(), 0, 0),
            ),
            (
                "in a target that is not merged itself",
                |f| {
                    (
                        f.delivery.merged_pull,
                        f.delivery.in_target,
                        f.delivery.target_merged,
                    ) = (None, Some(true), false)
                },
                clean(Err("not merged: its commits are not in main"), 0, 0),
            ),
            (
                "merged by ancestry: commits no remote has stay in the target",
                |f| {
                    (f.delivery.merged_pull, f.delivery.in_target, f.unpushed) =
                        (None, Some(true), 3)
                },
                clean(target(), 0, 0),
            ),
            (
                "uncommitted work is unsaved",
                |f| f.uncommitted = 2,
                clean(pull(), 2, 0),
            ),
            (
                "commits on a detached HEAD are unsaved whatever the branch",
                |f| f.stray = 1,
                clean(pull(), 0, 1),
            ),
            (
                "closed without merge",
                |f| (f.delivery.merged_pull, f.delivery.closed_pull) = (None, Some(7)),
                clean(
                    Err("not merged: pull request #7 was closed without merging"),
                    0,
                    0,
                ),
            ),
            (
                "closed, but its commits are in the target",
                |f| {
                    (
                        f.delivery.merged_pull,
                        f.delivery.closed_pull,
                        f.delivery.in_target,
                    ) = (None, Some(7), Some(true))
                },
                clean(target(), 0, 0),
            ),
            (
                "no pull request and not in the target: its unpushed commits are kept",
                |f| (f.delivery.merged_pull, f.unpushed) = (None, 2),
                clean(Err("not merged: its commits are not in main"), 0, 2),
            ),
            (
                "no target known",
                |f| {
                    (
                        f.delivery.merged_pull,
                        f.delivery.target,
                        f.delivery.in_target,
                    ) = (None, None, None)
                },
                clean(
                    Err("not merged: no pull request, and no branch to compare it with"),
                    0,
                    0,
                ),
            ),
            (
                "empty: no commit, no pull request",
                |f| {
                    (
                        f.delivery.merged_pull,
                        f.delivery.own_commits,
                        f.delivery.in_target,
                    ) = (None, Some(0), Some(true))
                },
                clean(Ok(CleanupMerged::Empty), 0, 0),
            ),
            (
                "empty but uncommitted work: kept",
                |f| {
                    (
                        f.delivery.merged_pull,
                        f.delivery.own_commits,
                        f.uncommitted,
                    ) = (None, Some(0), 1)
                },
                clean(
                    Err("nothing committed, and its worktree holds uncommitted work"),
                    1,
                    0,
                ),
            ),
            (
                "a child's branch in its merged parent's",
                |f| {
                    f.delivery = Delivery {
                        merged_pull: None,
                        target: None,
                        in_target: None,
                        in_merged_parent: true,
                        ..f.delivery
                    }
                },
                clean(Ok(CleanupMerged::Parent), 0, 0),
            ),
            (
                "origin has commits this machine does not: origin keeps it",
                |f| {
                    f.remote = Remote {
                        exists: true,
                        ahead: true,
                        pulls_known: true,
                    }
                },
                with(
                    pull(),
                    Some("origin has commits this machine does not"),
                    0,
                    0,
                ),
            ),
            (
                "pull requests unknown since a restart: origin keeps it",
                |f| {
                    f.remote = Remote {
                        exists: true,
                        ahead: false,
                        pulls_known: false,
                    }
                },
                with(pull(), Some(PULLS_UNKNOWN), 0, 0),
            ),
            (
                "origin at the merged commit goes too",
                |f| {
                    f.remote = Remote {
                        exists: true,
                        ahead: false,
                        pulls_known: true,
                    }
                },
                clean(pull(), 0, 0),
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
                skip("its task is not archived"),
            ),
            (
                "an active task being archived",
                |f| (f.archived, f.scope) = (false, Scope::Task),
                clean(pull(), 0, 0),
            ),
            (
                "the worktree already gone, the branch merged",
                |f| (f.worktree, f.uncommitted, f.stray) = (false, 4, 1),
                Verdict::Clean {
                    worktree: false,
                    branch: pull().map_err(str::to_owned),
                    remote_kept: None,
                    unsaved: Unsaved::default(),
                },
            ),
            (
                "the worktree already gone, the branch kept",
                |f| (f.worktree, f.delivery.open_pull) = (false, Some(7)),
                skip(
                    "worktree already gone; branch kept: not merged: pull request #7 is still open",
                ),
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
        let wrong: Vec<String> = rows
            .into_iter()
            .filter_map(|(name, change, expected)| {
                let mut facts = merged();
                change(&mut facts);
                let got = decide(&facts);
                (got != expected).then(|| format!("{name}:\n  got  {got:?}\n  want {expected:?}"))
            })
            .collect();
        assert!(wrong.is_empty(), "{}", wrong.join("\n"));
    }

    #[test]
    fn unsaved_work_is_said_in_words_and_merged_commits_are_not_lost() {
        assert_eq!(Unsaved::of(0, 0, 0, false).words(), None);
        assert_eq!(
            Unsaved::of(1, 2, 0, false).words().as_deref(),
            Some("1 uncommitted paths and 2 unpushed commits")
        );
        assert_eq!(
            Unsaved::of(0, 2, 0, true).words(),
            None,
            "delivered commits"
        );
        assert_eq!(Unsaved::of(0, 2, 1, true).commits, 1, "a detached HEAD's");
    }
}
