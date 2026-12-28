use std::fs::{self, File};
use std::io::{BufRead, BufReader};
use std::path::Path;
use std::time::Instant;

use calin_core::{EventDraft, Home, NewSession, Store, resolve_home};
use calin_proto::EventBody;
use serde_json::{Value, json};
use tokio::task::JoinSet;

type Result<T> = std::result::Result<T, Box<dyn std::error::Error + Send + Sync>>;

const HELP: &str = r#"Use an existing throwaway DIR only. Never use a server home.
Times are nanoseconds. CPU times are process-wide user + system deltas from
getrusage(RUSAGE_SELF), sampled just outside each wall-clock interval. Store
only, no subscribers during append.

store_bench rebuild --home DIR
  Remove calin.db and SQLite sidecars before timing Store::open through index
  catch-up. Sample process peak RSS (Linux VmHWM in KiB) immediately at return.
  Exclude validation, store close and final WAL checkpoint. Peak is null
  outside Linux. Reports rebuild_ns and rebuild_cpu_ns.
store_bench append --home DIR --count N
  One open store. Create one new mock session and append N times, then create
  ten new sessions and append N times per session concurrently, one outstanding
  call per session. Time Store::append through its reply, including queueing,
  log write and index commit. Prepare each UserMessage ("store bench", no
  attachments, agent or parent) before timing. Pool samples per phase. Median
  averages the two middle ranks for even counts. P99 uses rank ceil(0.99*n).
  In each of one and ten, median_ns and p99_ns are per-call wall latencies.
  wall_ns and cpu_ns cover the whole phase from launching writers through
  collecting all samples, excluding session creation and sorting.
  Leaves 11 sessions in DIR. Restore the input before repeating.
store_bench read --home DIR
  After opening the store, time one Store::sessions call. Select the largest
  events.ndjson by bytes (greatest session ID on ties) outside the timer.
  Time one Store::subscribe(id, 0) through the fully decoded backlog.
  Reports list_ns, list_cpu_ns, replay_ns and replay_cpu_ns."#;

#[cfg(unix)]
fn process_cpu_ns() -> Result<i64> {
    use nix::sys::resource::{UsageWho, getrusage};
    use nix::sys::time::TimeValLike;

    let usage = getrusage(UsageWho::RUSAGE_SELF)?;
    Ok(usage.user_time().num_nanoseconds() + usage.system_time().num_nanoseconds())
}

#[cfg(not(unix))]
fn process_cpu_ns() -> Result<i64> {
    Err("store_bench requires getrusage on Unix".into())
}

struct Timer {
    cpu_ns: i64,
    wall: Instant,
}

impl Timer {
    fn start() -> Result<Self> {
        Ok(Self {
            cpu_ns: process_cpu_ns()?,
            wall: Instant::now(),
        })
    }

    fn elapsed(self) -> Result<(u128, i64)> {
        let wall_ns = self.wall.elapsed().as_nanos();
        Ok((wall_ns, process_cpu_ns()? - self.cpu_ns))
    }
}

#[tokio::main(flavor = "current_thread")]
async fn main() -> Result<()> {
    let args: Vec<_> = std::env::args().skip(1).collect();
    if args.iter().any(|arg| arg == "--help" || arg == "-h") {
        println!("{HELP}");
        return Ok(());
    }
    let args: Vec<_> = args.iter().map(String::as_str).collect();
    let result = match args.as_slice() {
        ["rebuild", "--home", dir] => rebuild(throwaway(dir)?).await?,
        ["read", "--home", dir] => {
            let store = Store::open(throwaway(dir)?).await?;
            let result = read(&store).await;
            store.close().await;
            result?
        }
        ["append", "--home", dir, "--count", n] => {
            let count = n.parse::<std::num::NonZeroUsize>()?.get();
            let store = Store::open(throwaway(dir)?).await?;
            let one = append(&store, 1, count).await?;
            let ten = append(&store, 10, count).await?;
            store.close().await;
            json!({"one": one, "ten": ten})
        }
        _ => return Err(HELP.into()),
    };
    println!("{result}");
    Ok(())
}

fn throwaway(path: &str) -> Result<Home> {
    let root = Path::new(path).canonicalize()?;
    let default = std::env::home_dir().ok_or("missing home")?.join(".calin");
    for protected in [default.as_path(), resolve_home(None)?.root()] {
        if protected.canonicalize().is_ok_and(|p| root == p) {
            return Err("refusing a server home".into());
        }
    }
    let home = resolve_home(Some(root))?;
    for path in [home.sessions_dir(), home.lock_path(), home.db_path()] {
        if path.is_symlink() {
            return Err("refusing symlinked store files".into());
        }
    }
    Ok(home)
}

fn remove_index(home: &Home) -> Result<()> {
    let lock = File::options()
        .create(true)
        .append(true)
        .open(home.lock_path())?;
    lock.try_lock()?;
    for suffix in ["-wal", "-shm", "-journal", ""] {
        let mut path = home.db_path().into_os_string();
        path.push(suffix);
        let path = Path::new(&path);
        if path.try_exists()? {
            fs::remove_file(path)?;
        }
    }
    Ok(())
}

fn peak_kib() -> Result<Option<u64>> {
    if !cfg!(target_os = "linux") {
        return Ok(None);
    }
    let status = fs::read_to_string("/proc/self/status")?;
    let value = status
        .lines()
        .find_map(|s| s.strip_prefix("VmHWM:"))
        .and_then(|s| s.strip_suffix("kB"))
        .ok_or("missing VmHWM")?;
    Ok(Some(value.trim().parse()?))
}

async fn rebuild(home: Home) -> Result<Value> {
    remove_index(&home)?;
    let start = Timer::start()?;
    let store = Store::open(home).await?;
    let (elapsed, cpu) = start.elapsed()?;
    let peak = peak_kib()?;
    let sessions = store.sessions().await?;
    let home = store.home().clone();
    store.close().await;
    let count = sessions.len();
    let events = tokio::task::spawn_blocking(move || verify(&home, &sessions)).await??;
    Ok(
        json!({"rebuild_ns": elapsed, "rebuild_cpu_ns": cpu, "peak_kib": peak,
              "sessions": count, "events": events}),
    )
}

fn verify(home: &Home, sessions: &[calin_proto::Session]) -> Result<u64> {
    let dirs = fs::read_dir(home.sessions_dir())?.collect::<std::io::Result<Vec<_>>>()?;
    if dirs.len() != sessions.len() {
        return Err("session count differs from snapshot".into());
    }
    let mut total = 0;
    for session in sessions {
        let mut log = BufReader::new(File::open(home.log_path(&session.id))?);
        let mut lines = 0;
        while log.skip_until(b'\n')? != 0 {
            lines += 1;
        }
        if lines != session.head_seq {
            return Err("incomplete index".into());
        }
        total += lines;
    }
    Ok(total)
}

async fn read(store: &Store) -> Result<Value> {
    let start = Timer::start()?;
    let sessions = store.sessions().await?;
    let (list, list_cpu) = start.elapsed()?;
    let mut logs = Vec::new();
    for session in &sessions {
        let bytes = fs::metadata(store.home().log_path(&session.id))?.len();
        logs.push((bytes, &session.id, session.head_seq));
    }
    let (bytes, id, expected) = logs.into_iter().max().ok_or("no sessions")?;
    let start = Timer::start()?;
    let replay = store.subscribe(id, 0).await?;
    let (elapsed, replay_cpu) = start.elapsed()?;
    let events = replay.backlog.len();
    if events as u64 != expected {
        return Err("incomplete replay".into());
    }
    Ok(
        json!({"list_ns": list, "list_cpu_ns": list_cpu, "replay_ns": elapsed,
              "replay_cpu_ns": replay_cpu, "sessions": sessions.len(),
              "log_bytes": bytes, "events": events}),
    )
}

fn session() -> NewSession {
    NewSession {
        title: "store bench".into(),
        prompt: "store bench".into(),
        runner: "mock".into(),
        permission_mode: Default::default(),
        workflow: None,
        model: None,
        effort: None,
        auto_resume: None,
        task_preferences: None,
        advisor: None,
        role: None,
        instructions: None,
        agent: None,
        repos: Vec::new(),
        dispatch: None,
        issue: None,
        context: None,
        automation_id: None,
        attachments: Vec::new(),
        branches: Default::default(),
    }
}

fn draft() -> EventDraft {
    EventDraft::new(EventBody::UserMessage {
        text: "store bench".into(),
        attachments: Vec::new(),
    })
}

async fn append(store: &Store, writers: usize, count: usize) -> Result<Value> {
    let mut ids = Vec::new();
    for _ in 0..writers {
        ids.push(store.create_session(session()).await?.id);
    }
    let mut jobs = JoinSet::new();
    let phase = Timer::start()?;
    for id in ids {
        let store = store.clone();
        jobs.spawn(async move {
            let mut times = Vec::with_capacity(count);
            for seq in 1..=count {
                let event = draft();
                let start = Instant::now();
                let saved = store.append(&id, event).await?;
                times.push(start.elapsed().as_nanos());
                if saved.seq != seq as u64 {
                    return Err("unexpected sequence number".into());
                }
            }
            Result::Ok(times)
        });
    }
    let mut times = Vec::new();
    while let Some(job) = jobs.join_next().await {
        times.extend(job??);
    }
    let (wall, cpu) = phase.elapsed()?;
    let mut stats = latency(times);
    stats["wall_ns"] = json!(wall);
    stats["cpu_ns"] = json!(cpu);
    Ok(stats)
}

fn latency(mut times: Vec<u128>) -> Value {
    times.sort_unstable();
    let n = times.len();
    let median = (times[(n - 1) / 2] + times[n / 2]) as f64 / 2.0;
    json!({"samples": n, "median_ns": median, "p99_ns": times[n - n / 100 - 1]})
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn even_median_and_nearest_rank_tail() {
        let samples = (1..=100).rev().collect();
        let stats = latency(samples);
        assert_eq!(stats["median_ns"], 50.5);
        assert_eq!(stats["p99_ns"], 99);
        assert_eq!(latency(vec![3])["p99_ns"], 3);
        assert_eq!(latency((1..=101).collect())["p99_ns"], 100);
    }

    #[tokio::test]
    async fn concurrent_writes_survive_rebuild_and_largest_log_replays() {
        let dir = tempfile::tempdir().unwrap();
        let home = Home::new(dir.path());
        let store = Store::open(home.clone()).await.unwrap();
        let stats = append(&store, 10, 4).await.unwrap();
        assert_eq!(stats["samples"], 40);
        assert!(stats["wall_ns"].as_u64().unwrap() > 0);
        assert!(stats["cpu_ns"].as_u64().unwrap() > 0);
        let sessions = store.sessions().await.unwrap();
        assert_eq!(sessions.len(), 10);
        assert!(sessions.iter().all(|s| s.head_seq == 4));
        store.append(&sessions[0].id, draft()).await.unwrap();
        store.close().await;

        let rebuilt = rebuild(home.clone()).await.unwrap();
        assert_eq!(rebuilt["events"], 41);
        assert_eq!(rebuilt["sessions"], 10);
        assert!(rebuilt["rebuild_cpu_ns"].as_u64().unwrap() > 0);
        let store = Store::open(home).await.unwrap();
        let stats = read(&store).await.unwrap();
        assert_eq!(stats["events"], 5);
        assert_eq!(stats["sessions"], 10);
        assert!(stats["list_cpu_ns"].as_u64().unwrap() > 0);
        assert!(stats["replay_cpu_ns"].as_u64().unwrap() > 0);
        store.close().await;
    }

    #[tokio::test]
    async fn refuses_to_time_a_partial_index() {
        let dir = tempfile::tempdir().unwrap();
        let home = Home::new(dir.path());
        let store = Store::open(home.clone()).await.unwrap();
        let id = store.create_session(session()).await.unwrap().id;
        store.close().await;
        fs::write(home.log_path(&id), "invalid\n").unwrap();
        assert!(rebuild(home).await.is_err());
    }

    #[tokio::test]
    async fn refuses_to_remove_an_open_index() {
        let dir = tempfile::tempdir().unwrap();
        let home = Home::new(dir.path());
        let store = Store::open(home.clone()).await.unwrap();
        assert!(rebuild(home.clone()).await.is_err());
        assert!(home.db_path().exists());
        store.close().await;
    }
}
