//! A task's artifacts (design spec, "Artifacts"): what its sessions produced,
//! found on disk in each session's work directories.

use std::path::PathBuf;

use calin_proto::{Artifact, RepoMode, Session};

use super::SessionManager;
use crate::error::{Error, Result};
use crate::home::ARTIFACTS_FOLDER;
use crate::repos::blocking;

/// The largest artifact the server sends.
const MAX_ARTIFACT_BYTES: u64 = 25 * 1024 * 1024;

struct Root {
    session_repo_id: Option<String>,
    repo: Option<String>,
    dir: PathBuf,
    user_folder: Option<&'static str>,
}

fn keep_most_recent(found: &mut Vec<Artifact>) {
    calin_git::keep_most_recent(found, |one| (one.for_user, one.modified, &one.path));
}

impl SessionManager {
    /// The artifacts of the session and of every session it dispatched,
    /// newest first. `NotFound` for an unknown session.
    pub async fn artifacts(&self, session_id: &str) -> Result<Vec<Artifact>> {
        let root = self.get(session_id).await?.session;
        let mut found = Vec::new();
        for session in std::iter::once(root).chain(self.descendants(session_id).await?) {
            found.extend(self.session_artifacts(&session).await?);
        }
        keep_most_recent(&mut found);
        Ok(found)
    }

    /// The bytes of one artifact and its `Content-Type`. `session_repo_id`
    /// absent means the session's work folder. Only a file of an artifact
    /// kind inside the session's own directories is ever read.
    pub async fn artifact_file(
        &self,
        session_id: &str,
        session_repo_id: Option<&str>,
        path: &str,
    ) -> Result<(&'static str, Vec<u8>)> {
        let dir = self.work_root(session_id, session_repo_id).await?;
        let in_work_folder = session_repo_id.is_none();
        let content_type = calin_proto::ArtifactKind::content_type(path)
            .ok_or_else(|| Error::Invalid(format!("{path} is not an artifact")))?;
        let path = path.to_owned();
        let bytes = blocking(move || {
            if in_work_folder && dir.is_symlink() {
                return Err(Error::Conflict(format!("{} is a link", dir.display())));
            }
            Ok(calin_git::read_artifact(&dir, &path, MAX_ARTIFACT_BYTES)?)
        })
        .await?;
        Ok((content_type, bytes))
    }

    /// The directory of a repo of the session, or its work folder.
    async fn work_root(&self, session_id: &str, session_repo_id: Option<&str>) -> Result<PathBuf> {
        let detail = self.get(session_id).await?;
        let Some(id) = session_repo_id else {
            return Ok(self.store().home().work_dir(session_id));
        };
        let repo = detail
            .repos
            .into_iter()
            .find(|repo| repo.id == id)
            .ok_or_else(|| Error::Missing(format!("session {session_id} has no repo {id}")))?;
        // The list skips a repo attached `read`, so the file route must too.
        if repo.mode == RepoMode::Read {
            return Err(Error::Conflict(format!(
                "{} is attached read-only",
                repo.name
            )));
        }
        Ok(PathBuf::from(repo.path))
    }

    async fn session_artifacts(&self, session: &Session) -> Result<Vec<Artifact>> {
        let detail = self.get(&session.id).await?;
        // A repo attached `read` is not the session's to change.
        let mut roots: Vec<Root> = detail
            .repos
            .into_iter()
            .filter(|repo| repo.mode != RepoMode::Read)
            .map(|repo| Root {
                session_repo_id: Some(repo.id),
                repo: Some(repo.name),
                dir: PathBuf::from(repo.path),
                user_folder: None,
            })
            .collect();
        roots.push(Root {
            session_repo_id: None,
            repo: None,
            dir: self.store().home().work_dir(&session.id),
            user_folder: Some(ARTIFACTS_FOLDER),
        });
        let (session_id, session_title, since) = (
            session.id.clone(),
            session.title.clone(),
            session.created_at,
        );
        blocking(move || {
            let mut found = Vec::new();
            for root in roots {
                let linked_work = root.session_repo_id.is_none() && root.dir.is_symlink();
                // A deleted worktree or an unused work folder has nothing to show.
                if linked_work || !root.dir.is_dir() {
                    continue;
                }
                let files = match calin_git::find_artifacts(&root.dir, root.user_folder, since) {
                    Ok(files) => files,
                    Err(err) => {
                        tracing::warn!(session = %session_id, dir = %root.dir.display(), "no artifacts listed: {err}");
                        continue;
                    }
                };
                found.extend(files.into_iter().map(|file| Artifact {
                    session_id: session_id.clone(),
                    session_title: session_title.clone(),
                    session_repo_id: root.session_repo_id.clone(),
                    repo: root.repo.clone(),
                    path: file.path,
                    kind: file.kind,
                    size: file.size,
                    modified: file.modified,
                    for_user: file.for_user,
                }));
            }
            keep_most_recent(&mut found);
            Ok(found)
        })
        .await
    }
}
