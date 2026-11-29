//! The sizes of worktrees on disk, measured off the request path and kept a
//! while (workspace spec, section 2): listing the worktrees never walks
//! their files, it says "size unknown" until a measure is in.

use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex, PoisonError};
use std::time::{Duration, Instant};

/// How long a measured size is shown before it is measured again.
pub const FRESH_FOR: Duration = Duration::from_secs(10 * 60);
/// How long one walk may take; a tree that takes longer is of unknown size.
pub const WALK_LIMIT: Duration = Duration::from_secs(5);

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
enum Entry {
    /// A walk is on its way.
    Measuring,
    /// What the last walk found, `None` when it ran out of time.
    Measured { bytes: Option<u64>, at: Instant },
}

/// What a listing does about one worktree's size.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Lookup {
    /// Known and fresh, or known to be unknown: show it.
    Known(Option<u64>),
    /// Not known yet and nobody is measuring: the caller measures now.
    Measure,
    /// A walk is on its way: unknown for now.
    Pending,
}

/// The sizes measured so far, by worktree path.
#[derive(Clone, Debug, Default)]
pub struct SizeCache {
    entries: Arc<Mutex<HashMap<PathBuf, Entry>>>,
}

impl SizeCache {
    fn with<T>(&self, run: impl FnOnce(&mut HashMap<PathBuf, Entry>) -> T) -> T {
        // A poisoned map holds sizes, nothing that breaks: keep using it.
        let mut entries = self.entries.lock().unwrap_or_else(PoisonError::into_inner);
        run(&mut entries)
    }

    /// The size to show for `path` now. `Measure` marks it as being measured,
    /// so one caller only starts the walk.
    pub fn lookup(&self, path: &Path, now: Instant) -> Lookup {
        self.with(|entries| match entries.get(path) {
            Some(Entry::Measuring) => Lookup::Pending,
            Some(Entry::Measured { bytes, at }) if now.duration_since(*at) < FRESH_FOR => {
                Lookup::Known(*bytes)
            }
            _ => {
                entries.insert(path.to_path_buf(), Entry::Measuring);
                Lookup::Measure
            }
        })
    }

    /// What a walk found; dropped when the worktree was forgotten meanwhile,
    /// as its files may have changed under the walk.
    pub fn record(&self, path: PathBuf, bytes: Option<u64>, now: Instant) {
        self.with(|entries| {
            if entries.get(&path) == Some(&Entry::Measuring) {
                entries.insert(path, Entry::Measured { bytes, at: now });
            }
        });
    }

    /// Forgets a worktree that was removed or put back.
    pub fn forget(&self, path: &Path) {
        self.with(|entries| entries.remove(path));
    }
}

/// The size shown while nothing better is known.
pub const fn shown(lookup: Lookup) -> Option<u64> {
    match lookup {
        Lookup::Known(bytes) => bytes,
        Lookup::Measure | Lookup::Pending => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_size_is_measured_once_shown_while_fresh_and_measured_again_after() {
        let cache = SizeCache::default();
        let path = Path::new("/w/a");
        let now = Instant::now();
        assert_eq!(cache.lookup(path, now), Lookup::Measure);
        // Asked again before the walk is in: one walk is enough.
        assert_eq!(cache.lookup(path, now), Lookup::Pending);
        assert_eq!(shown(Lookup::Pending), None);
        cache.record(path.to_path_buf(), Some(42), now);
        // A walk forgotten on its way, the worktree removed or put back: its result is dropped.
        let other = Path::new("/w/b");
        assert_eq!(cache.lookup(other, now), Lookup::Measure);
        cache.forget(other);
        cache.record(other.to_path_buf(), Some(1), now);
        assert_eq!(cache.lookup(other, now), Lookup::Measure);
        assert_eq!(
            cache.lookup(path, now + FRESH_FOR / 2),
            Lookup::Known(Some(42))
        );
        assert_eq!(shown(Lookup::Known(Some(42))), Some(42));
        assert_eq!(cache.lookup(path, now + FRESH_FOR), Lookup::Measure);
        // A walk that ran out of time is shown as unknown, then tried again later.
        assert_eq!(cache.lookup(path, now + FRESH_FOR), Lookup::Pending);
        cache.record(path.to_path_buf(), None, now);
        assert_eq!(cache.lookup(path, now), Lookup::Known(None));
        cache.forget(path);
        assert_eq!(cache.lookup(path, now), Lookup::Measure);
        assert_eq!(shown(Lookup::Measure), None);
    }
}
