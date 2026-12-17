//! Cleaning up merged work (workspace spec, section 2, "Cleaning up merged
//! work"): the facts of each `write` repo, read without fetching anything,
//! the plan they give, and the confirmed action that carries a plan out
//! after reading the facts again. The rule itself is [`crate::cleanup::decide`].

use std::collections::{BTreeMap, HashMap, HashSet};
use std::path::{Path, PathBuf};
use std::sync::Arc;

use calin_proto::{
    CleanupItem, CleanupMerged, CleanupOtherBranch, CleanupOutcome, CleanupPlan, CleanupRequest,
    CleanupResult, CleanupScope, CleanupSkip, CleanupTarget, PullRequest, PullRequestState,
    RepoMode, Session, SessionDetail, SessionRepo, WorkPullRequest,
};

use super::{Command, SessionManager, status_name};
use crate::cleanup::{
    Delivery, Facts, MergedPull, Remote, Scope, Unsaved, Verdict, decide, delivered, skip_reason,
};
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
    /// Ignored paths in the worktree, deleted with it.
    ignored: u32,
    /// The branch the worktree is on when it is not the session's.
    other_branch: Option<CleanupOtherBranch>,
}

impl Gathered {
    fn is(&self, session_id: &str, session_repo_id: &str) -> bool {
        self.session.id == session_id && self.repo.id == session_repo_id
    }

    /// The commit `origin`'s branch goes at, when it goes.
    fn remote_deleted_at(&self) -> Option<&str> {
        match &self.verdict {
            Verdict::Clean {
                branch: Ok(_),
                remote_kept: None,
                ..
            } => self.remote_tip.as_deref(),
            _ => None,
        }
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

fn by_depth(sessions: Vec<&Session>) -> impl Iterator<Item = Vec<(usize, &Session)>> {
    let mut depths = HashMap::new();
    let mut levels = BTreeMap::new();
    for (index, session) in sessions.into_iter().enumerate() {
        let depth = session
            .parent_session_id
            .as_ref()
            .and_then(|id| depths.get(id))
            .map_or(0, |depth| depth + 1);
        depths.insert(&session.id, depth);
        levels
            .entry(depth)
            .or_insert_with(Vec::new)
            .push((index, session));
    }
    levels.into_values()
}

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
    /// whose worktree, branch, commits or unsaved work changed since the
    /// plan, and does the others, one refusal never stopping the rest.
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
        let Checked {
            worktree,
            merged,
            discard,
        } = match checked {
            Ok(found) => found,
            Err(why) => {
                outcome.refused = Some(why);
                return outcome;
            }
        };
        let session_id = asked.session_id.clone();
        if worktree {
            let session_repo_id = asked.session_repo_id.clone();
            // The driver reads the worktree again and refuses work beyond what was confirmed.
            let removed = self
                .command(&session_id, |reply| Command::RemoveWorktree {
                    session_repo_id,
                    discard,
                    commits_kept: merged,
                    reply,
                })
                .await;
            if let Err(err) = removed {
                outcome.refused = Some(reason_of(&err, "remove a worktree"));
                return outcome;
            }
            outcome.worktree_removed = true;
        }
        let Some(tip) = asked.local_tip.clone().filter(|_| merged) else {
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
        candidates.sort_by_key(|session| session.created_at);
        let mut listed = HashMap::new();
        let mut merged = HashMap::new();
        let mut gathered = Vec::new();
        for level in by_depth(candidates) {
            let mut reads = Vec::new();
            for (index, session) in level {
                let detail = Arc::new(match details.remove(&session.id) {
                    Some(detail) => detail,
                    None => self.get(&session.id).await?,
                });
                let archived = archived(session);
                let busy = (!detail.session.status.is_settled())
                    .then(|| status_name(detail.session.status));
                for (offset, repo) in detail.repos.iter().enumerate() {
                    let Some(branch) = repo.branch.clone().filter(|_| repo.mode == RepoMode::Write)
                    else {
                        continue;
                    };
                    if !listed.contains_key(&repo.repo_id)
                        && skip_reason(rule, busy.as_deref(), archived).is_none()
                    {
                        let pulls = self.known_pulls(&repo.repo_id).await.map(Arc::from);
                        listed.insert(repo.repo_id.clone(), pulls);
                    }
                    let context = Context {
                        rule,
                        archived,
                        busy: busy.clone(),
                        used_by_active: in_use
                            .get(&(repo.repo_id.clone(), branch.clone()))
                            .is_some_and(|roots| {
                                roots.iter().any(|root| root != &session.root_session_id)
                            }),
                        pulls: listed.get(&repo.repo_id).cloned().flatten(),
                        parent_branch: session
                            .parent_session_id
                            .as_ref()
                            .and_then(|parent| merged.get(&(parent.clone(), repo.repo_id.clone())))
                            .cloned(),
                    };
                    let manager = self.clone();
                    let detail = detail.clone();
                    reads.push(async move {
                        let one = manager
                            .gather_one(&detail, &detail.repos[offset], branch, &context)
                            .await;
                        Ok((index, one))
                    });
                }
            }
            for (index, one) in self.read_worktrees(reads).await? {
                if one.verdict.merged().is_some() {
                    merged.insert(
                        (one.session.id.clone(), one.repo.repo_id.clone()),
                        one.branch.clone(),
                    );
                }
                gathered.push((index, one));
            }
        }
        gathered.sort_by_key(|(index, _)| *index);
        Ok(gathered.into_iter().map(|(_, one)| one).collect())
    }

    /// The facts of one repo of one session, and the rule's verdict on them.
    async fn gather_one(
        &self,
        detail: &SessionDetail,
        repo: &SessionRepo,
        branch: String,
        context: &Context,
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
            ignored: 0,
            other_branch: None,
        };
        let Some(clone) = self.clone_path(&repo.repo_id).await else {
            gathered.verdict = Verdict::Skip("no longer a registered repo".to_owned());
            return gathered;
        };
        if let Some(reason) = skip_reason(context.rule, context.busy.as_deref(), context.archived) {
            gathered.verdict = Verdict::Skip(reason);
            return gathered;
        }
        let listed = context.pulls.as_deref().unwrap_or_default();
        let recorded = detail
            .pull_requests
            .iter()
            .find(|pull| pull.session_repo_id == repo.id);
        let pulls = pulls_on(recorded, &branch, listed);
        let base_of_open_pull = listed.iter().any(|pull| {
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
            let listed = context.pulls.clone().unwrap_or_default();
            let pulls = pulls.clone();
            blocking(move || {
                let status = calin_git::worktree_status(&clone, &path, &branch, start.as_deref())?;
                let state = calin_git::branch_state(
                    &clone,
                    REMOTE,
                    &branch,
                    start.as_deref(),
                    target.as_deref(),
                )?;
                let own = std::fs::canonicalize(&path).unwrap_or(path.clone());
                let elsewhere = state.checked_out.iter().any(|at| at != &own);
                let in_parent = match (&state.local_tip, parent_branch) {
                    (Some(tip), Some(parent)) => {
                        calin_git::commit_in_branch(&clone, tip, &parent)? == Some(true)
                    }
                    _ => false,
                };
                let merged = merged_facts(&clone, &branch, &pulls)?;
                let target_merged = match &target {
                    Some(target) => calin_git::in_default(&clone, REMOTE, target)?,
                    None => false,
                };
                let other = match status.exists {
                    true => other_branch(&clone, &path, &branch, &listed)?,
                    false => None,
                };
                Ok(Read {
                    status,
                    state,
                    elsewhere,
                    in_parent,
                    merged,
                    target_merged,
                    other,
                })
            })
            .await
        };
        let read = match read {
            Ok(read) => read,
            Err(err) => {
                tracing::warn!(session = %session.id, repo = %repo.name, %err, "could not read a branch to clean up");
                gathered.verdict = Verdict::Skip("git could not read it".to_owned());
                return gathered;
            }
        };
        let (status, state) = (&read.status, &read.state);
        let facts = Facts {
            scope: context.rule,
            busy: context.busy.as_deref(),
            archived: context.archived,
            calin_branch: calin_git::is_session_branch(&branch, &session.id),
            worktree: status.exists,
            uncommitted: status.uncommitted,
            unpushed: status.unpushed,
            stray: status.stray,
            branch_exists: state.local_tip.is_some(),
            default_branch: state.default,
            checked_out_elsewhere: read.elsewhere,
            used_by_active: context.used_by_active,
            base_of_open_pull,
            delivery: Delivery {
                open_pull: pulls.open,
                merged_pull: read.merged.as_ref().map(|merged| merged.borrowed()),
                closed_pull: pulls.closed,
                target: target.as_deref(),
                target_merged: read.target_merged,
                in_target: state.in_target,
                own_commits: state.own_commits,
                in_merged_parent: read.in_parent && pulls.none(),
            },
            remote: Remote {
                exists: state.remote_tip.is_some(),
                ahead: state.remote_ahead,
                pulls_known: context.pulls.is_some(),
            },
        };
        gathered.verdict = decide(&facts);
        gathered.ignored = status.ignored;
        gathered.other_branch = read.other;
        gathered.local_tip = read.state.local_tip;
        // Dry run reaches no remote (AGENTS.md): only the local branch goes.
        gathered.remote_tip = read
            .state
            .remote_tip
            .filter(|_| !self.inner.registry.dry_run());
        gathered
    }
}

/// What the blocking part of [`SessionManager::gather_one`] read.
struct Read {
    status: calin_git::WorktreeStatus,
    state: calin_git::BranchState,
    elsewhere: bool,
    in_parent: bool,
    merged: Option<OwnedMerged>,
    target_merged: bool,
    other: Option<CleanupOtherBranch>,
}

/// [`MergedPull`] with its own strings, read off the runtime.
struct OwnedMerged {
    number: u32,
    after: Option<u32>,
    base: Option<String>,
    base_merged: bool,
}

impl OwnedMerged {
    fn borrowed(&self) -> MergedPull<'_> {
        MergedPull {
            number: self.number,
            after: self.after,
            base: self.base.as_deref(),
            base_merged: self.base_merged,
        }
    }
}

struct Context {
    rule: Scope,
    archived: bool,
    busy: Option<String>,
    used_by_active: bool,
    /// The repo's pull requests as last listed; `None` when not read since
    /// the server started.
    pulls: Option<Arc<[WorkPullRequest]>>,
    /// The parent's branch in this repo, when the parent's is merged.
    parent_branch: Option<String>,
}

/// The pull requests on one branch, by what they say of its work.
#[derive(Clone, Debug, Default)]
struct PullsOn {
    /// An open or draft one: the branch is not done, whatever else is merged.
    open: Option<u32>,
    /// A merged one, with its head's last commit and its base when listed.
    merged: Option<(u32, Option<String>, Option<String>)>,
    closed: Option<u32>,
}

impl PullsOn {
    fn none(&self) -> bool {
        self.open.is_none() && self.merged.is_none() && self.closed.is_none()
    }
}

/// The pull requests on `branch`: the session's own (recorded), with the
/// state, head and base the list has for it, and every other one the list
/// has on that branch. A recorded one the list does not have keeps its
/// recorded state, with no head: it cannot count as merged by pull request.
fn pulls_on(recorded: Option<&PullRequest>, branch: &str, listed: &[WorkPullRequest]) -> PullsOn {
    use PullRequestState::{Closed, Draft, Merged, Open};
    let mut on: Vec<(u32, PullRequestState, Option<String>, Option<String>)> = listed
        .iter()
        .filter(|pull| pull.branch.as_deref() == Some(branch))
        .map(|pull| {
            (
                pull.number,
                pull.state,
                pull.head_sha.clone(),
                pull.base.clone(),
            )
        })
        .collect();
    if let Some(recorded) = recorded
        && !on.iter().any(|(number, ..)| *number == recorded.number)
    {
        let listed = listed.iter().find(|pull| pull.number == recorded.number);
        on.push(match listed {
            Some(pull) => (
                pull.number,
                pull.state,
                pull.head_sha.clone(),
                pull.base.clone(),
            ),
            None => (recorded.number, recorded.state, None, None),
        });
    }
    let first =
        |wanted: &[PullRequestState]| on.iter().find(|(_, state, ..)| wanted.contains(state));
    PullsOn {
        open: first(&[Open, Draft]).map(|(number, ..)| *number),
        merged: first(&[Merged])
            .map(|(number, _, head, base)| (*number, head.clone(), base.clone())),
        closed: first(&[Closed]).map(|(number, ..)| *number),
    }
}

/// What makes the merged pull request on `branch` count: the commits made
/// after its head, and whether its base is merged. Blocking.
fn merged_facts(clone: &Path, branch: &str, pulls: &PullsOn) -> Result<Option<OwnedMerged>> {
    let Some((number, head, base)) = &pulls.merged else {
        return Ok(None);
    };
    let after = match head {
        Some(head) => calin_git::commits_after(clone, REMOTE, branch, head)?,
        None => None,
    };
    let base_merged = match base {
        Some(base) => calin_git::in_default(clone, REMOTE, base)?,
        None => false,
    };
    Ok(Some(OwnedMerged {
        number: *number,
        after,
        base: base.clone(),
        base_merged,
    }))
}

/// The branch the worktree at `path` is on when it is not `branch`, with
/// what is known of its work: an agent's own branch, which a clean-up never
/// deletes. Blocking.
fn other_branch(
    clone: &Path,
    path: &Path,
    branch: &str,
    listed: &[WorkPullRequest],
) -> Result<Option<CleanupOtherBranch>> {
    let Some(other) = calin_git::current_branch(path)?.filter(|other| other != branch) else {
        return Ok(None);
    };
    let default = calin_git::default_branch(clone, REMOTE)?;
    let state = calin_git::branch_state(clone, REMOTE, &other, None, default.as_deref())?;
    let pulls = pulls_on(None, &other, listed);
    let merged = merged_facts(clone, &other, &pulls)?;
    let delivery = Delivery {
        open_pull: pulls.open,
        merged_pull: merged.as_ref().map(OwnedMerged::borrowed),
        closed_pull: pulls.closed,
        target: default.as_deref(),
        target_merged: true,
        in_target: state.in_target,
        own_commits: None,
        in_merged_parent: false,
    };
    let verdict = delivered(&delivery, false);
    let whereabouts = match (&state.remote_tip, state.remote_ahead) {
        (None, _) => "only on this machine",
        (Some(_), true) => "on origin, with commits this machine does not have",
        (Some(_), false) => "on origin",
    };
    Ok(Some(CleanupOtherBranch {
        branch: other,
        merged: verdict.is_ok(),
        state: match verdict {
            Ok(merged) => format!("{}; {whereabouts}", merged_words(&merged)),
            Err(why) => format!("{why}; {whereabouts}"),
        },
    }))
}

/// How a branch's work was delivered, in words.
fn merged_words(merged: &CleanupMerged) -> String {
    match merged {
        CleanupMerged::PullRequest { number } => format!("merged by pull request #{number}"),
        CleanupMerged::Target { target } => format!("merged into {target}"),
        CleanupMerged::Parent => "merged by its parent task".to_owned(),
        CleanupMerged::Empty => "empty".to_owned(),
    }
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
                remote_kept,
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
                    remote_tip: one.remote_deleted_at().map(str::to_owned),
                    remote_kept: remote_kept.clone(),
                    uncommitted: unsaved.uncommitted,
                    unsaved_commits: unsaved.commits,
                    ignored: if *worktree { one.ignored } else { 0 },
                    other_branch: one.other_branch.clone(),
                });
            }
        }
    }
    // The archive dialog's "everything is merged" also covers an agent's own branch.
    let all_merged = !items.is_empty()
        && gathered.iter().all(|one| {
            let delivered = one.other_branch.as_ref().is_none_or(|other| other.merged);
            one.verdict == Verdict::Nothing || (one.verdict.merged().is_some() && delivered)
        });
    CleanupPlan {
        items,
        skipped,
        all_merged,
    }
}

/// An item asked for, as the rule reads it again.
#[derive(Debug, PartialEq, Eq)]
struct Checked {
    /// The worktree goes.
    worktree: bool,
    /// The branch goes: its work was delivered.
    merged: bool,
    /// The unsaved work that may go with it: what the user saw and confirmed.
    discard: Unsaved,
}

/// The rule's verdict on an item asked for, read again: what may be done,
/// or why the item is refused. Unsaved work is discarded only up to what
/// this item showed: an item shown with none is never deleted with any.
fn check(
    asked: &CleanupTarget,
    fresh: &[Gathered],
    discard_unsaved: bool,
) -> std::result::Result<Checked, String> {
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
            ..
        } => (*worktree, branch, unsaved),
        Verdict::Skip(reason) => return Err(reason.clone()),
        Verdict::Nothing => return Err("nothing is left to clean up".to_owned()),
    };
    let merged = branch.is_ok();
    let tips = match merged {
        true => (one.local_tip.as_deref(), one.remote_deleted_at()),
        false => (None, None),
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
    let shown = Unsaved {
        uncommitted: asked.uncommitted,
        commits: asked.unsaved_commits,
    };
    if !unsaved.within(&shown) {
        return Err("it holds unsaved work the dialog did not show: look at it again".to_owned());
    }
    let discard = if discard_unsaved {
        *unsaved
    } else {
        Unsaved::default()
    };
    if let Some(lost) = unsaved.beyond(&discard) {
        return Err(format!("it holds {lost}: confirm again to discard them"));
    }
    Ok(Checked {
        worktree,
        merged,
        discard,
    })
}
