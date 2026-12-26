//! A session's files: what it changed, diffs, directory listings, reading
//! and writing. Everything here is `calin-git` behind `spawn_blocking`.

use std::collections::HashMap;
use std::path::{Path, PathBuf};

use calin_git::Tip;
use calin_proto::{
    EventBody, FileContent, FileDiff, FileOp, PullRequest, RepoChanges, RepoMode, SessionDetail,
    SessionRepo, TreeEntry, WorkPullRequest, WriteFileRequest,
};

use crate::error::{Error, Result};
use crate::manager::SessionManager;
use crate::repos::blocking;
use crate::store::EventDraft;

/// The largest side of a diff whose content is sent to a client.
pub const MAX_FILE_BYTES: u64 = 1024 * 1024;

/// The largest file the editor reads or saves.
pub const MAX_EDIT_BYTES: u64 = 5 * 1024 * 1024;

/// The remote whose branches a pull request targets (the one a ship pushes to).
const REMOTE: &str = "origin";

/// What one repo's changes are measured against.
pub(crate) struct Reference {
    /// The commit.
    base: String,
    /// The branch it is the merge base of, when it is one.
    pub(crate) target: Option<String>,
    /// The session's pull request in the repo.
    pull_request: Option<u32>,
}

/// Which branch a repo's changes are measured against, before git is asked.
#[derive(Debug, PartialEq)]
enum Target<'a> {
    /// The commit the session started from: a child session without a pull
    /// request of its own (its parent merges its work), or nothing to say.
    Started,
    /// The branch of the pull request.
    Branch(&'a str),
    /// The branch a pull request would open against, as a ship picks it.
    Default,
}

/// The one rule of "what did this session change": the changes are those a
/// pull request of the session's branch shows, so they are measured against
/// its base branch when it has a pull request, else the branch it would
/// open against. A child session without a pull request of its own keeps the
/// commit it started from: its work is merged by its parent, not by a pull
/// request, and a base that moved on would hide the parent's commits it
/// depends on (design spec, "Child sessions").
fn target_of<'a>(
    child: bool,
    recorded: Option<&PullRequest>,
    branch: &str,
    listed: &'a [WorkPullRequest],
) -> (Target<'a>, Option<u32>) {
    let pull = recorded
        .and_then(|recorded| listed.iter().find(|one| one.number == recorded.number))
        .or_else(|| {
            let own = |one: &&WorkPullRequest| one.branch.as_deref() == Some(branch);
            // A draft is as much the branch's pull request as an open one.
            let open = |one: &&WorkPullRequest| {
                use calin_proto::PullRequestState::{Draft, Open};
                matches!(one.state, Draft | Open)
            };
            listed.iter().filter(own).find(open)
        });
    let number = recorded
        .map(|pull| pull.number)
        .or(pull.map(|pull| pull.number));
    match (pull.and_then(|pull| pull.base.as_deref()), number, child) {
        (Some(base), ..) => (Target::Branch(base), number),
        (None, Some(_), _) => (Target::Default, number),
        (None, None, true) => (Target::Started, None),
        (None, None, false) => (Target::Default, None),
    }
}

impl SessionManager {
    /// What the commit to measure `repo`'s changes against is, and why. The
    /// remote-tracking branch is read as it is: nothing is fetched here. Falls
    /// back to the commit the session started from, never to an error, for a
    /// repo that is not `write`, has no remote, is on a detached head, or
    /// whose target branch is not known.
    pub(crate) async fn reference(
        &self,
        detail: &SessionDetail,
        repo: &SessionRepo,
    ) -> Option<Reference> {
        let started = repo.base_ref.clone()?;
        let plain = Reference {
            base: started,
            target: None,
            pull_request: None,
        };
        let Some(branch) = repo.branch.clone().filter(|_| repo.mode == RepoMode::Write) else {
            return Some(plain);
        };
        let listed = self.seen_pulls(&repo.repo_id).await;
        let recorded = detail
            .pull_requests
            .iter()
            .find(|pull| pull.session_repo_id == repo.id);
        let child = detail.session.parent_session_id.is_some();
        let (target, number) = target_of(child, recorded, &branch, &listed);
        let named = match target {
            Target::Started => return Some(plain),
            Target::Branch(base) => Some(base.to_owned()),
            Target::Default => None,
        };
        let found = self
            .branch_reference(repo, move |dir| {
                if !calin_git::has_remote(dir, REMOTE)? {
                    return Ok(None);
                }
                match named {
                    Some(named) => Ok(Some(named)),
                    None => Ok(calin_git::default_branch(dir, REMOTE)?),
                }
            })
            .await;
        match found {
            Ok(reference) => Some(Reference {
                pull_request: number,
                ..reference.unwrap_or(plain)
            }),
            Err(_) => Some(plain),
        }
    }

    async fn comparison_location(&self, repo: &SessionRepo) -> (PathBuf, Option<String>) {
        match self.deleted_worktree(repo).await {
            Some((clone, branch)) => (clone, Some(branch)),
            None => (PathBuf::from(&repo.path), None),
        }
    }

    async fn branch_reference(
        &self,
        repo: &SessionRepo,
        choose: impl FnOnce(&Path) -> Result<Option<String>> + Send + 'static,
    ) -> Result<Option<Reference>> {
        let (dir, branch) = self.comparison_location(repo).await;
        blocking(move || {
            let Some(target) = choose(&dir)? else {
                return Ok(None);
            };
            let tip = branch.as_deref().map_or(Tip::WorktreeHead, Tip::Branch);
            let base = calin_git::target_merge_base(&dir, REMOTE, &target, tip)?;
            Ok(base.map(|base| Reference {
                base,
                target: Some(target),
                pull_request: None,
            }))
        })
        .await
        .inspect_err(|err| {
            tracing::debug!(repo = %repo.name, %err, "no target branch to measure against");
        })
    }

    pub async fn comparison_branches(
        &self,
        session_id: &str,
        session_repo_id: &str,
    ) -> Result<Vec<String>> {
        let repo = self.session_repo(session_id, session_repo_id).await?;
        require_write(&repo)?;
        let (dir, _) = self.comparison_location(&repo).await;
        blocking(move || {
            Ok(calin_git::comparison_branches(&dir, REMOTE)?
                .into_iter()
                .collect())
        })
        .await
    }

    async fn comparison_reference(
        &self,
        detail: &SessionDetail,
        repo: &SessionRepo,
        target: Option<&str>,
    ) -> Result<Option<Reference>> {
        let Some(target) = target else {
            return Ok(self.reference(detail, repo).await);
        };
        require_write(repo)?;
        let target = target.to_owned();
        let reference = self
            .branch_reference(repo, move |dir| {
                Ok(calin_git::comparison_branches(dir, REMOTE)?.take(&target))
            })
            .await;
        Ok(reference.unwrap_or_default())
    }

    /// What the session changed, one entry per attached repo, primary first.
    /// A repo without a base, or attached `read`, has no files.
    pub async fn changes(&self, session_id: &str) -> Result<Vec<RepoChanges>> {
        self.changes_against(session_id, HashMap::new()).await
    }

    pub async fn changes_against(
        &self,
        session_id: &str,
        targets: HashMap<String, String>,
    ) -> Result<Vec<RepoChanges>> {
        let detail = self.get(session_id).await?;
        for id in targets.keys() {
            find_repo(&detail, id)?;
        }
        let mut all = Vec::with_capacity(detail.repos.len());
        for repo in detail.repos.clone() {
            let target = targets.get(&repo.id).map(String::as_str);
            let reference = self.comparison_reference(&detail, &repo, target).await?;
            let base_ref = reference.as_ref().map(|reference| reference.base.clone());
            let (files, branch_deleted) =
                match (self.deleted_worktree(&repo).await, base_ref.clone()) {
                    (Some((clone, branch)), base) => {
                        blocking(move || {
                            let state =
                                calin_git::branch_state(&clone, REMOTE, &branch, None, None)?;
                            if state.local_tip.is_none() {
                                return Ok((Vec::new(), true));
                            }
                            let files = match base {
                                Some(base) => calin_git::committed_changes(&clone, &base, &branch)?,
                                None => Vec::new(),
                            };
                            Ok((files, false))
                        })
                        .await?
                    }
                    (None, Some(base)) if repo.mode != RepoMode::Read => {
                        let dir = PathBuf::from(&repo.path);
                        (
                            blocking(move || Ok(calin_git::changes(&dir, &base)?)).await?,
                            false,
                        )
                    }
                    _ => (Vec::new(), false),
                };
            all.push(RepoChanges {
                added: files.iter().map(|file| file.added).sum(),
                removed: files.iter().map(|file| file.removed).sum(),
                session_repo_id: repo.id,
                name: repo.name,
                branch: repo.branch,
                base_ref,
                target: reference
                    .as_ref()
                    .and_then(|reference| reference.target.clone()),
                pull_request: reference.and_then(|reference| reference.pull_request),
                branch_deleted,
                files,
            });
        }
        Ok(all)
    }

    /// Both sides of one file: at the repo's base and on disk.
    pub async fn file_diff(
        &self,
        session_id: &str,
        session_repo_id: &str,
        path: &str,
    ) -> Result<FileDiff> {
        self.file_diff_against(session_id, session_repo_id, path, None)
            .await
    }

    pub async fn file_diff_against(
        &self,
        session_id: &str,
        session_repo_id: &str,
        path: &str,
        target: Option<&str>,
    ) -> Result<FileDiff> {
        let detail = self.get(session_id).await?;
        let repo = find_repo(&detail, session_repo_id)?;
        let Some(Reference { base, .. }) = self.comparison_reference(&detail, repo, target).await?
        else {
            if let Some(target) = target {
                return Err(Error::Conflict(format!(
                    "Cannot compare {} against {target}",
                    repo.name
                )));
            }
            return Err(Error::Conflict(format!(
                "{} has no commit to compare with",
                repo.name
            )));
        };
        if let Some((clone, branch)) = self.deleted_worktree(repo).await {
            let path = path.to_owned();
            return blocking(move || {
                let renamed_from = calin_git::committed_changes(&clone, &base, &branch)?
                    .into_iter()
                    .find(|file| file.path == path)
                    .and_then(|file| file.old_path);
                Ok(calin_git::committed_file_diff(
                    &clone,
                    &base,
                    &branch,
                    &path,
                    renamed_from.as_deref(),
                    MAX_FILE_BYTES,
                )?)
            })
            .await;
        }
        let (dir, path) = (PathBuf::from(&repo.path), path.to_owned());
        blocking(move || {
            // The library shows a link as git stores it, without following
            // it. The contract is stricter: a path that leads outside the
            // repo is refused on every route, this one included.
            calin_git::resolve_path(&dir, &path)?;
            let diff = calin_git::file_diff(&dir, &base, &path, None, MAX_FILE_BYTES)?;
            if diff.old.is_some() {
                return Ok(diff);
            }
            // Nothing at this path in the base. The route cannot say where a
            // renamed file came from, so look the old path up.
            let renamed_from = calin_git::changes(&dir, &base)?
                .into_iter()
                .find(|file| file.path == diff.path)
                .and_then(|file| file.old_path);
            match renamed_from {
                Some(old) => Ok(calin_git::file_diff(
                    &dir,
                    &base,
                    &path,
                    Some(&old),
                    MAX_FILE_BYTES,
                )?),
                None => Ok(diff),
            }
        })
        .await
    }

    /// One level of a directory of a session repo. An empty `path` is the root.
    pub async fn tree(
        &self,
        session_id: &str,
        session_repo_id: &str,
        path: &str,
    ) -> Result<Vec<TreeEntry>> {
        let repo = self.session_repo(session_id, session_repo_id).await?;
        let (dir, path) = (PathBuf::from(repo.path), path.to_owned());
        blocking(move || Ok(calin_git::list_dir(&dir, &path)?)).await
    }

    pub async fn read_file(
        &self,
        session_id: &str,
        session_repo_id: &str,
        path: &str,
    ) -> Result<FileContent> {
        let repo = self.session_repo(session_id, session_repo_id).await?;
        let (dir, path) = (PathBuf::from(repo.path), path.to_owned());
        blocking(move || Ok(calin_git::read_file(&dir, &path, MAX_EDIT_BYTES)?)).await
    }

    /// Saves a file from the editor and records the change in the session's
    /// log, attributed to the user.
    pub async fn write_file(
        &self,
        session_id: &str,
        session_repo_id: &str,
        path: &str,
        request: WriteFileRequest,
    ) -> Result<FileContent> {
        let repo = self.session_repo(session_id, session_repo_id).await?;
        if repo.mode == RepoMode::Read {
            return Err(Error::Conflict(format!(
                "{} is attached read-only",
                repo.name
            )));
        }
        if request.text.len() as u64 > MAX_EDIT_BYTES {
            return Err(Error::Invalid(format!(
                "the text is larger than {} MB, the most the editor saves",
                MAX_EDIT_BYTES / 1024 / 1024
            )));
        }
        // Without a hash the library only writes a file that does not exist yet.
        let op = match request.expected_hash {
            Some(_) => FileOp::Edit,
            None => FileOp::Create,
        };
        let (dir, path) = (PathBuf::from(&repo.path), path.to_owned());
        let save = async {
            let content = blocking(move || {
                Ok(calin_git::write_file(
                    &dir,
                    &path,
                    &request.text,
                    request.expected_hash.as_deref(),
                )?)
            })
            .await?;
            let changed = EventBody::FileChanged {
                session_repo_id: Some(repo.id.clone()),
                path: content.path.clone(),
                op,
            };
            self.store()
                .append(session_id, EventDraft::new(changed))
                .await?;
            Ok(content)
        };
        let content = self
            .user_save(session_id, &repo, save, |content| &content.path)
            .await?;
        Ok(content)
    }

    /// Where a terminal of the session starts: the root of the given repo,
    /// or the agent's working directory.
    pub async fn terminal_dir(
        &self,
        session_id: &str,
        session_repo_id: Option<&str>,
    ) -> Result<PathBuf> {
        if let Some(session_repo_id) = session_repo_id {
            let repo = self.session_repo(session_id, session_repo_id).await?;
            return Ok(PathBuf::from(repo.path));
        }
        let detail = self.get(session_id).await?;
        let home = self.store().home().clone();
        working_directory(&home.work_dir(session_id), &detail.repos).await
    }

    /// The clone and the branch of a repo whose worktree was deleted while
    /// its branch was kept (workspace spec, section 2); `None` otherwise.
    async fn deleted_worktree(&self, repo: &SessionRepo) -> Option<(PathBuf, String)> {
        let branch = repo
            .branch
            .clone()
            .filter(|_| repo.mode == RepoMode::Write)?;
        if Path::new(&repo.path).exists() {
            return None;
        }
        Some((self.clone_path(&repo.repo_id).await?, branch))
    }

    async fn session_repo(&self, session_id: &str, session_repo_id: &str) -> Result<SessionRepo> {
        find_repo(&self.get(session_id).await?, session_repo_id).cloned()
    }
}

fn find_repo<'a>(detail: &'a SessionDetail, id: &str) -> Result<&'a SessionRepo> {
    detail
        .repos
        .iter()
        .find(|repo| repo.id == id)
        .ok_or_else(|| Error::Missing(format!("session {} has no repo {id}", detail.session.id)))
}

fn require_write(repo: &SessionRepo) -> Result<()> {
    if repo.mode != RepoMode::Write {
        return Err(Error::Invalid(
            "Only write repos have comparison branches".into(),
        ));
    }
    Ok(())
}

/// The directory the session's agent works in: its primary repo, or the
/// session's own work folder (created here) when it has no repo.
pub(crate) async fn working_directory(work_dir: &Path, repos: &[SessionRepo]) -> Result<PathBuf> {
    if let Some(primary) = primary(repos) {
        return Ok(PathBuf::from(&primary.path));
    }
    let work_dir = work_dir.to_owned();
    blocking(move || {
        std::fs::create_dir_all(&work_dir)?;
        Ok(work_dir)
    })
    .await
}

/// Makes sure the session's artifacts folder is there. A link in its place, or
/// in the place of the work folder that holds it, is refused: the agent would
/// be let into whatever it points to.
pub(crate) async fn make_artifacts_dir(dir: PathBuf) -> Result<PathBuf> {
    blocking(move || {
        if let Some(link) = dir.ancestors().take(2).find(|folder| folder.is_symlink()) {
            return Err(Error::Conflict(format!("{} is a link", link.display())));
        }
        std::fs::create_dir_all(&dir)?;
        Ok(dir)
    })
    .await
}

/// The repo the agent's working directory is in. A session started without
/// repos has none, whatever is attached to it later: its agent keeps working
/// in the session's own folder, which is also where its conversation lives.
pub(crate) fn primary(repos: &[SessionRepo]) -> Option<&SessionRepo> {
    repos.iter().find(|repo| repo.primary)
}

/// Places a path an agent reported in the session's repo set: the id of the
/// repo whose root is the longest prefix of it and the path below that root
/// with `/` separators, or `None` and the path as it is when no repo holds it.
pub(crate) fn locate(repos: &[SessionRepo], location: &str) -> (Option<String>, String) {
    let path = Path::new(location);
    let mut best: Option<(&SessionRepo, usize, String)> = None;
    for repo in repos {
        let root = Path::new(&repo.path);
        let Ok(below) = path.strip_prefix(root) else {
            continue;
        };
        let parts: Option<Vec<&str>> = below.iter().map(|part| part.to_str()).collect();
        // The root itself is not a file of the repo.
        let Some(parts) = parts.filter(|parts| !parts.is_empty()) else {
            continue;
        };
        let depth = root.components().count();
        if best.as_ref().is_none_or(|(_, deepest, _)| depth > *deepest) {
            best = Some((repo, depth, parts.join("/")));
        }
    }
    match best {
        Some((repo, _, relative)) => (Some(repo.id.clone()), relative),
        None => (None, location.to_owned()),
    }
}

#[cfg(test)]
mod tests {
    use calin_proto::{CheckState, PullRequestState, ReviewState};

    use super::*;

    fn repo(id: &str, path: &str) -> SessionRepo {
        SessionRepo {
            id: id.to_owned(),
            session_id: "s".to_owned(),
            repo_id: format!("repo-{id}"),
            name: id.to_owned(),
            mode: RepoMode::Write,
            path: path.to_owned(),
            branch: None,
            base_ref: None,
            primary: false,
        }
    }

    fn listed(
        number: u32,
        branch: &str,
        base: Option<&str>,
        state: PullRequestState,
    ) -> WorkPullRequest {
        WorkPullRequest {
            repo_id: "r".into(),
            number,
            title: String::new(),
            state,
            author: None,
            created_at: None,
            assignees: None,
            labels: None,
            updated_at: 0,
            url: format!("https://github.com/o/r/pull/{number}"),
            branch: Some(branch.into()),
            base: base.map(Into::into),
            head_sha: None,
            checks: CheckState::None,
            review: ReviewState::None,
            sessions: Vec::new(),
            repository: None,
            additions: None,
            deletions: None,
            issues: None,
            unread: None,
        }
    }

    fn recorded(number: u32) -> PullRequest {
        PullRequest {
            session_repo_id: "r1".into(),
            number,
            url: format!("https://github.com/o/r/pull/{number}"),
            title: String::new(),
            state: PullRequestState::Open,
            checks: CheckState::None,
            review: ReviewState::None,
            updated_at: 0,
        }
    }

    #[test]
    fn a_pull_request_with_its_own_base_sets_the_target() {
        let pulls = [listed(7, "calin/x", Some("dev"), PullRequestState::Open)];
        let (target, number) = target_of(false, Some(&recorded(7)), "calin/x", &pulls);
        assert_eq!((target, number), (Target::Branch("dev"), Some(7)));
        // Found by its branch when the session has not recorded it.
        let (target, number) = target_of(false, None, "calin/x", &pulls);
        assert_eq!((target, number), (Target::Branch("dev"), Some(7)));
        // A child with a pull request of its own is measured the same way.
        let (target, _) = target_of(true, Some(&recorded(7)), "calin/x", &pulls);
        assert_eq!(target, Target::Branch("dev"));
    }

    #[test]
    fn without_a_pull_request_the_target_is_where_one_would_open() {
        let (target, number) = target_of(false, None, "calin/x", &[]);
        assert_eq!((target, number), (Target::Default, None));
        // A closed pull request of the branch does not say where the next one goes.
        let closed = [listed(3, "calin/x", Some("dev"), PullRequestState::Closed)];
        assert_eq!(
            target_of(false, None, "calin/x", &closed).0,
            Target::Default
        );
        // A draft the agent opened itself (not on record) counts like an open one.
        let draft = [listed(5, "calin/x", Some("dev"), PullRequestState::Draft)];
        assert_eq!(
            target_of(false, None, "calin/x", &draft),
            (Target::Branch("dev"), Some(5))
        );
        // Another branch's pull request is not ours.
        let other = [listed(4, "other", Some("dev"), PullRequestState::Open)];
        assert_eq!(target_of(false, None, "calin/x", &other).0, Target::Default);
        // On record but not listed (or listed without a base): the default branch.
        let (target, number) = target_of(false, Some(&recorded(9)), "calin/x", &[]);
        assert_eq!((target, number), (Target::Default, Some(9)));
    }

    #[test]
    fn a_child_without_a_pull_request_stays_on_the_commit_it_started_from() {
        let (target, number) = target_of(true, None, "calin/child", &[]);
        assert_eq!((target, number), (Target::Started, None));
    }

    #[test]
    fn paths_are_placed_in_the_repo_with_the_longest_matching_root() {
        let repos = [
            repo("outer", "/work/outer"),
            repo("inner", "/work/outer/vendor/inner"),
            repo("other", "/work/other"),
        ];
        let at = |location| locate(&repos, location);
        assert_eq!(
            at("/work/outer/src/lib.rs"),
            (Some("outer".to_owned()), "src/lib.rs".to_owned())
        );
        assert_eq!(
            at("/work/outer/vendor/inner/a/b.txt"),
            (Some("inner".to_owned()), "a/b.txt".to_owned())
        );
        assert_eq!(
            at("/work/other/x"),
            (Some("other".to_owned()), "x".to_owned())
        );
        // A sibling whose name merely starts like a root is not inside it.
        assert_eq!(at("/work/outer2/x"), (None, "/work/outer2/x".to_owned()));
        assert_eq!(at("/etc/hosts"), (None, "/etc/hosts".to_owned()));
        assert_eq!(at("relative/x"), (None, "relative/x".to_owned()));
        // A root is a directory, never a changed file of its own repo.
        assert_eq!(at("/work/other"), (None, "/work/other".to_owned()));
        assert_eq!(
            at("/work/outer/vendor/inner"),
            (Some("outer".to_owned()), "vendor/inner".to_owned())
        );
        assert_eq!(locate(&[], "/a"), (None, "/a".to_owned()));
    }

    #[test]
    fn the_primary_repo_is_the_flagged_one_and_only_that() {
        let mut repos = vec![repo("a", "/a"), repo("b", "/b")];
        // Repos attached to a session that started without any.
        assert!(primary(&repos).is_none());
        repos[1].primary = true;
        assert_eq!(primary(&repos).unwrap().id, "b");
        assert!(primary(&[]).is_none());
    }
}
