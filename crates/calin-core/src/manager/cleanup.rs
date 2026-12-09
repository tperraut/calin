//! Cleaning up merged work (workspace spec, section 2, "Cleaning up merged
//! work"): the facts of each `write` repo, read without fetching anything,
//! the plan they give, and the confirmed action that carries a plan out
//! after reading the facts again. The rule itself is [`crate::cleanup::decide`].

use std::collections::{HashMap, HashSet};
use std::path::PathBuf;

use calin_proto::{
    CleanupItem, CleanupMerged, CleanupOutcome, CleanupPlan, CleanupRequest, CleanupResult,
    CleanupScope, CleanupSkip, CleanupTarget, PullRequest, PullRequestState, RepoMode, Session,
    SessionDetail, SessionRepo, WorkPullRequest,
};

use super::{Command, SessionManager, status_name};
use crate::cleanup::{Facts, Scope, Unsaved, Verdict, decide};
use crate::error::{Error, Result};
use crate::repos::blocking;

/// The remote a session's branch is pushed to and pull requests target.
const REMOTE: &str = "origin";

/// One `write` repo of one session, with what the rule says of it.
struct Gathered {
    session: Session,
    repo: SessionRepo,
    branch: String,
    archived: bool,
    verdict: Verdict,
    local_tip: Option<String>,
    remote_tip: Option<String>,
}

impl Gathered {
    fn is(&self, session_id: &str, session_repo_id: &str) -> bool {
        self.session.id == session_id && self.repo.id == session_repo_id
    }
}

/// What the clean-up asked of the driver failed: its words when they are a
/// refusal, else "internal error" and a log line. `remove_worktrees` says it
/// the same way.
pub(super) fn reason_of(err: &Error, what: &str) -> String {
    if err.is_refusal() {
        err.to_string()
    } else {
        tracing::error!(%err, "could not {what}");
        "internal error".to_owned()
    }
}

/// The branches active tasks use, per registry repo: each with the roots of
/// the trees that use it.
type InUse = HashMap<(String, String), HashSet<String>>;

impl SessionManager {
    /// `GET /worktrees/cleanup`: what cleaning up `task`'s tree, or with no
    /// task everything no active task uses, would do. Changes nothing.
    /// `Missing` for an unknown task.
    pub async fn cleanup_plan(&self, task: Option<&str>) -> Result<CleanupPlan> {
        let scope = match task {
            Some(id) => CleanupScope::Task {
                session_id: id.to_owned(),
            },
            None => CleanupScope::Unused,
        };
        let gathered = self.gather(&scope).await?;
        Ok(plan_of(&gathered))
    }

    /// `POST /worktrees/cleanup`, once its confirmation was redeemed: reads
    /// every fact again, refuses each item the rule no longer allows or
    /// whose worktree, branch or commits changed since the plan, and does
    /// the others, one refusal never stopping the rest.
    pub async fn clean_up(&self, request: CleanupRequest) -> Result<CleanupResult> {
        let fresh = self.gather(&request.scope).await?;
        let mut items = Vec::with_capacity(request.items.len());
        for asked in &request.items {
            items.push(self.clean_one(asked, &fresh, request.discard_unsaved).await);
        }
        Ok(CleanupResult { items })
    }

    async fn clean_one(
        &self,
        asked: &CleanupTarget,
        fresh: &[Gathered],
        discard_unsaved: bool,
    ) -> CleanupOutcome {
        let mut outcome = CleanupOutcome {
            session_id: asked.session_id.clone(),
            session_repo_id: asked.session_repo_id.clone(),
            branch: asked.branch.clone(),
            worktree_removed: false,
            local_deleted: false,
            remote_deleted: false,
            refused: None,
        };
        let checked = check(asked, fresh, discard_unsaved);
        let (worktree, merged) = match checked {
            Ok(found) => found,
            Err(why) => {
                outcome.refused = Some(why);
                return outcome;
            }
        };
        let session_id = asked.session_id.clone();
        if worktree {
            let session_repo_id = asked.session_repo_id.clone();
            let commits_kept = kept(merged);
            let removed = self
                .command(&session_id, |reply| Command::RemoveWorktree {
                    session_repo_id,
                    discard_unsaved,
                    commits_kept,
                    reply,
                })
                .await;
            if let Err(err) = removed {
                outcome.refused = Some(reason_of(&err, "remove a worktree"));
                return outcome;
            }
            outcome.worktree_removed = true;
        }
        let Some(tip) = asked.local_tip.clone().filter(|_| merged.is_some()) else {
            return outcome;
        };
        let (session_repo_id, remote_tip) =
            (asked.session_repo_id.clone(), asked.remote_tip.clone());
        let deleted = self
            .command(&session_id, |reply| Command::DeleteBranch {
                session_repo_id,
                tip,
                remote_tip,
                reply,
            })
            .await;
        match deleted {
            Ok(remote) => {
                outcome.local_deleted = true;
                match remote {
                    calin_git::RemoteDeletion::Deleted => outcome.remote_deleted = true,
                    calin_git::RemoteDeletion::Refused(words) => {
                        outcome.refused = Some(format!(
                            "deleted on this machine; {REMOTE} kept it: {words}"
                        ));
                    }
                    calin_git::RemoteDeletion::NotAsked => {}
                }
            }
            Err(err) => outcome.refused = Some(reason_of(&err, "delete a branch")),
        }
        outcome
    }

    /// Every `write` repo of the scope's sessions with its verdict: the
    /// task's tree, or every session. Parents come before their children.
    async fn gather(&self, scope: &CleanupScope) -> Result<Vec<Gathered>> {
        let sessions = self.inner.store.sessions().await?;
        let archived_roots: HashSet<&str> = sessions
            .iter()
            .filter(|session| session.archived && session.parent_session_id.is_none())
            .map(|session| session.id.as_str())
            .collect();
        let archived =
            |session: &Session| archived_roots.contains(session.root_session_id.as_str());
        let (rule, tree) = match scope {
            CleanupScope::Task { session_id } => {
                let root = self.get(session_id).await?.session.root_session_id;
                (Scope::Task, Some(root))
            }
            CleanupScope::Unused => (Scope::Unused, None),
        };
        let mut details: HashMap<String, SessionDetail> = HashMap::new();
        let mut in_use = InUse::new();
        for session in sessions.iter().filter(|session| !archived(session)) {
            let detail = self.get(&session.id).await?;
            for repo in &detail.repos {
                if let Some(branch) = &repo.branch {
                    in_use
                        .entry((repo.repo_id.clone(), branch.clone()))
                        .or_default()
                        .insert(session.root_session_id.clone());
                }
            }
            details.insert(session.id.clone(), detail);
        }
        let mut candidates: Vec<&Session> = sessions
            .iter()
            .filter(|session| {
                tree.as_ref()
                    .is_none_or(|root| &session.root_session_id == root)
            })
            .collect();
        // A child is created after its parent: its parent's verdict is known first.
        candidates.sort_by_key(|session| session.created_at);
        let mut listed: HashMap<String, Vec<WorkPullRequest>> = HashMap::new();
        let mut merged: HashMap<(String, String), String> = HashMap::new();
        let mut gathered = Vec::new();
        for session in candidates {
            let detail = match details.remove(&session.id) {
                Some(detail) => detail,
                None => self.get(&session.id).await?,
            };
            for repo in &detail.repos {
                let Some(branch) = repo.branch.clone().filter(|_| repo.mode == RepoMode::Write)
                else {
                    continue;
                };
                if !listed.contains_key(&repo.repo_id) {
                    let pulls = self.seen_pulls(&repo.repo_id).await;
                    listed.insert(repo.repo_id.clone(), pulls);
                }
                let pulls = listed
                    .get(&repo.repo_id)
                    .map(Vec::as_slice)
                    .unwrap_or_default();
                let parent_branch = session
                    .parent_session_id
                    .as_ref()
                    .and_then(|parent| merged.get(&(parent.clone(), repo.repo_id.clone())))
                    .cloned();
                let context = Context {
                    rule,
                    archived: archived(session),
                    in_use: &in_use,
                    pulls,
                    parent_branch,
                };
                let one = self.gather_one(&detail, repo, branch, &context).await;
                if one.verdict.merged().is_some() {
                    merged.insert(
                        (session.id.clone(), repo.repo_id.clone()),
                        one.branch.clone(),
                    );
                }
                gathered.push(one);
            }
        }
        Ok(gathered)
    }

    /// The facts of one repo of one session, and the rule's verdict on them.
    async fn gather_one(
        &self,
        detail: &SessionDetail,
        repo: &SessionRepo,
        branch: String,
        context: &Context<'_>,
    ) -> Gathered {
        let session = &detail.session;
        let mut gathered = Gathered {
            session: session.clone(),
            repo: repo.clone(),
            branch: branch.clone(),
            archived: context.archived,
            verdict: Verdict::Nothing,
            local_tip: None,
            remote_tip: None,
        };
        let Some(clone) = self.clone_path(&repo.repo_id).await else {
            gathered.verdict = Verdict::Skip("no longer a registered repo".to_owned());
            return gathered;
        };
        let recorded = detail
            .pull_requests
            .iter()
            .find(|pull| pull.session_repo_id == repo.id);
        let pull = pull_of(recorded, &branch, context.pulls);
        let base_of_open_pull = context.pulls.iter().any(|pull| {
            pull.base.as_deref() == Some(branch.as_str())
                && matches!(pull.state, PullRequestState::Open | PullRequestState::Draft)
        });
        let target = self
            .reference(detail, repo)
            .await
            .and_then(|reference| reference.target);
        let read = {
            let (clone, path, branch) = (clone, PathBuf::from(&repo.path), branch.clone());
            let (start, target) = (repo.base_ref.clone(), target.clone());
            let parent_branch = context.parent_branch.clone();
            blocking(move || {
                let status = calin_git::worktree_status(&clone, &path, &branch, start.as_deref())?;
                let state = calin_git::branch_state(
                    &clone,
                    REMOTE,
                    &branch,
                    start.as_deref(),
                    target.as_deref(),
                )?;
                let own = std::fs::canonicalize(&path).unwrap_or(path);
                let elsewhere = state.checked_out.iter().any(|at| at != &own);
                let in_parent = match (&state.local_tip, parent_branch) {
                    (Some(tip), Some(parent)) => {
                        calin_git::commit_in_branch(&clone, tip, &parent)? == Some(true)
                    }
                    _ => false,
                };
                Ok((status, state, elsewhere, in_parent))
            })
            .await
        };
        let (status, state, elsewhere, in_parent) = match read {
            Ok(read) => read,
            Err(err) => {
                tracing::warn!(session = %session.id, repo = %repo.name, %err, "could not read a branch to clean up");
                gathered.verdict = Verdict::Skip("git could not read it".to_owned());
                return gathered;
            }
        };
        let busy = (!session.status.is_settled()).then(|| status_name(session.status));
        let used_by_active = context
            .in_use
            .get(&(repo.repo_id.clone(), branch.clone()))
            .is_some_and(|roots| roots.iter().any(|root| root != &session.root_session_id));
        let facts = Facts {
            scope: context.rule,
            busy: busy.as_deref(),
            archived: context.archived,
            calin_branch: calin_git::is_session_branch(&branch, &session.id),
            worktree: status.exists,
            uncommitted: status.uncommitted,
            unpushed: status.unpushed,
            branch_exists: state.local_tip.is_some(),
            default_branch: state.default,
            checked_out_elsewhere: elsewhere,
            used_by_active,
            base_of_open_pull,
            pull,
            target: target.as_deref(),
            in_target: state.in_target,
            own_commits: state.own_commits,
            in_merged_parent: in_parent && pull.is_none(),
        };
        gathered.verdict = decide(&facts);
        gathered.local_tip = state.local_tip;
        // Dry run reaches no remote (AGENTS.md): only the local branch goes.
        gathered.remote_tip = state.remote_tip.filter(|_| !self.inner.registry.dry_run());
        gathered
    }
}

/// What every repo of one session shares when it is decided.
struct Context<'a> {
    rule: Scope,
    archived: bool,
    in_use: &'a InUse,
    pulls: &'a [WorkPullRequest],
    /// The parent's branch in this repo, when the parent's is merged.
    parent_branch: Option<String>,
}

/// The session's pull request on `branch`: the one it recorded, with the
/// state last listed when the list has it; else one listed on that branch,
/// a merged one first.
fn pull_of(
    recorded: Option<&PullRequest>,
    branch: &str,
    listed: &[WorkPullRequest],
) -> Option<(u32, PullRequestState)> {
    use PullRequestState::{Closed, Draft, Merged, Open};
    if let Some(recorded) = recorded {
        let state = listed
            .iter()
            .find(|pull| pull.number == recorded.number)
            .map_or(recorded.state, |pull| pull.state);
        return Some((recorded.number, state));
    }
    let rank = |state: PullRequestState| match state {
        Merged => 0,
        Open | Draft => 1,
        Closed => 2,
    };
    listed
        .iter()
        .filter(|pull| pull.branch.as_deref() == Some(branch))
        .min_by_key(|pull| rank(pull.state))
        .map(|pull| (pull.number, pull.state))
}

/// Commits of a branch deleted for this reason stay in another branch.
fn kept(merged: Option<&CleanupMerged>) -> bool {
    matches!(
        merged,
        Some(CleanupMerged::Target { .. } | CleanupMerged::Parent | CleanupMerged::Empty)
    )
}

/// The plan the verdicts give.
fn plan_of(gathered: &[Gathered]) -> CleanupPlan {
    let mut items = Vec::new();
    let mut skipped = Vec::new();
    for one in gathered {
        match &one.verdict {
            Verdict::Nothing => {}
            Verdict::Skip(reason) => skipped.push(CleanupSkip {
                session_id: one.session.id.clone(),
                session_title: one.session.title.clone(),
                session_repo_id: one.repo.id.clone(),
                repo_name: one.repo.name.clone(),
                branch: one.branch.clone(),
                reason: reason.clone(),
            }),
            Verdict::Clean {
                worktree,
                branch,
                unsaved,
            } => {
                let merged = branch.as_ref().ok().cloned();
                let deleting = merged.is_some();
                items.push(CleanupItem {
                    session_id: one.session.id.clone(),
                    session_title: one.session.title.clone(),
                    session_repo_id: one.repo.id.clone(),
                    repo_id: one.repo.repo_id.clone(),
                    repo_name: one.repo.name.clone(),
                    branch: one.branch.clone(),
                    worktree: *worktree,
                    merged,
                    branch_kept: branch.as_ref().err().cloned(),
                    local_tip: one.local_tip.clone().filter(|_| deleting),
                    remote_tip: one.remote_tip.clone().filter(|_| deleting),
                    uncommitted: unsaved.uncommitted,
                    unsaved_commits: unsaved.commits,
                });
            }
        }
    }
    let all_merged = !items.is_empty()
        && gathered
            .iter()
            .all(|one| one.verdict == Verdict::Nothing || one.verdict.merged().is_some());
    CleanupPlan {
        items,
        skipped,
        all_merged,
    }
}

/// The rule's verdict on an item asked for, read again: whether its worktree
/// goes and why its branch does, or why the item is refused.
fn check<'a>(
    asked: &CleanupTarget,
    fresh: &'a [Gathered],
    discard_unsaved: bool,
) -> std::result::Result<(bool, Option<&'a CleanupMerged>), String> {
    let changed = || "it changed since the dialog read it: look at it again".to_owned();
    let Some(one) = fresh
        .iter()
        .find(|one| one.is(&asked.session_id, &asked.session_repo_id))
    else {
        return Err("not part of this clean-up".to_owned());
    };
    if !one.archived {
        return Err("its task is not archived".to_owned());
    }
    let (worktree, branch, unsaved) = match &one.verdict {
        Verdict::Clean {
            worktree,
            branch,
            unsaved,
        } => (*worktree, branch, unsaved),
        Verdict::Skip(reason) => return Err(reason.clone()),
        Verdict::Nothing => return Err("nothing is left to clean up".to_owned()),
    };
    let merged = branch.as_ref().ok();
    let tips = match merged {
        Some(_) => (one.local_tip.as_deref(), one.remote_tip.as_deref()),
        None => (None, None),
    };
    if one.branch != asked.branch
        || worktree != asked.worktree
        || tips != (asked.local_tip.as_deref(), asked.remote_tip.as_deref())
    {
        return Err(match (&asked.local_tip, branch) {
            (Some(_), Err(why)) => format!("the branch stays: {why}"),
            _ => changed(),
        });
    }
    if let Some(lost) = Unsaved::words(unsaved).filter(|_| !discard_unsaved) {
        return Err(format!("it holds {lost}: confirm again to discard them"));
    }
    Ok((worktree, merged))
}
