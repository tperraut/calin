//! The plan limits agents report (integrations spec, section 1): the
//! newest report of each runner, kept in memory for `GET /usage/limits`,
//! and the rule that decides which reports go into a session's log.

use std::collections::{BTreeMap, HashMap};
use std::sync::{Mutex, MutexGuard, PoisonError};

use calin_proto::{LimitWindow, RunnerLimits};

/// An agent's limits are logged at most this often while nothing moves.
const LOG_INTERVAL_MS: i64 = 60_000;
/// A move of the used share by more than this is logged at once: one point.
const LOG_STEP: f64 = 0.01;
/// What an agent last logged is forgotten after this long, so the map does
/// not keep every agent that ever ran.
const FORGET_AFTER_MS: i64 = 60 * 60 * 1000;
/// A runner's CLI is asked for its limits again when neither a report nor a
/// question is newer than this (integrations spec, section 1).
const STALE_AFTER_MS: i64 = 5 * 60 * 1000;
/// A forced question (the refresh button) is refused when the last forced one
/// for the runner ended less than this ago, so that a held button cannot
/// spawn the CLI in a loop.
const FORCE_GAP_MS: i64 = 10_000;

/// What [`LimitBoard::begin_forced_question`] decided.
#[derive(Debug, PartialEq, Eq)]
pub(crate) enum Forced {
    /// The caller puts the question and ends it.
    Started,
    /// A question is running already: wait for it.
    Running,
    /// The last forced question ended too recently: keep the board as it is.
    TooSoon,
}

#[derive(Default)]
pub(crate) struct LimitBoard {
    state: Mutex<State>,
}

#[derive(Default)]
struct State {
    /// By runner id.
    newest: BTreeMap<String, RunnerLimits>,
    /// By runner id: when the CLI was last asked for its limits, even if it failed.
    asked: BTreeMap<String, i64>,
    /// The runners whose CLI is being asked now, and whether the question was forced.
    asking: HashMap<String, bool>,
    /// By runner id: when the last forced question ended.
    forced_ended: BTreeMap<String, i64>,
    /// By session and agent: when its limits were last logged, and what they were.
    logged: HashMap<(String, String), (i64, Vec<LimitWindow>)>,
}

impl State {
    /// `windows` as `runner`'s newest report.
    fn keep(&mut self, runner: &str, windows: Vec<LimitWindow>, now: i64) {
        let report = RunnerLimits {
            runner: runner.to_owned(),
            windows,
            reported_at: now,
        };
        self.newest.insert(runner.to_owned(), report);
    }
}

impl LimitBoard {
    fn state(&self) -> MutexGuard<'_, State> {
        // Each critical section is one lookup and one insert: consistent whatever panicked.
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    /// Keeps `windows` as `runner`'s newest report and says whether the
    /// agent's log should get a `limits` event for it now. When it should,
    /// the report counts as logged.
    pub(crate) fn report(
        &self,
        runner: &str,
        session_id: &str,
        agent_id: &str,
        windows: &[LimitWindow],
        now: i64,
    ) -> bool {
        let mut state = self.state();
        state.keep(runner, windows.to_vec(), now);
        let key = (session_id.to_owned(), agent_id.to_owned());
        if !worth_logging(state.logged.get(&key), windows, now) {
            return false;
        }
        state
            .logged
            .retain(|_, (at, _)| now.saturating_sub(*at) < FORGET_AFTER_MS);
        state.logged.insert(key, (now, windows.to_vec()));
        true
    }

    /// Whether `runner`'s CLI is due to be asked for its limits at `now`: no
    /// report and no question in the last five minutes, and none running. When
    /// it is, the question counts as running until [`Self::end_question`].
    pub(crate) fn begin_question(&self, runner: &str, now: i64) -> bool {
        let mut state = self.state();
        let last = state
            .newest
            .get(runner)
            .map(|report| report.reported_at)
            .into_iter()
            .chain(state.asked.get(runner).copied())
            .max();
        let stale = last.is_none_or(|at| now.saturating_sub(at) >= STALE_AFTER_MS);
        if !stale || state.asking.contains_key(runner) {
            return false;
        }
        state.asking.insert(runner.to_owned(), false);
        state.asked.insert(runner.to_owned(), now);
        true
    }

    /// Like [`Self::begin_question`] but whatever the age of the report: the
    /// user asked for the numbers now. Still one question at a time, and not
    /// again within ten seconds of the last forced one.
    pub(crate) fn begin_forced_question(&self, runner: &str, now: i64) -> Forced {
        let mut state = self.state();
        if state.asking.contains_key(runner) {
            return Forced::Running;
        }
        let recent = state
            .forced_ended
            .get(runner)
            .is_some_and(|at| now.saturating_sub(*at) < FORCE_GAP_MS);
        if recent {
            return Forced::TooSoon;
        }
        state.asking.insert(runner.to_owned(), true);
        state.asked.insert(runner.to_owned(), now);
        Forced::Started
    }

    /// Whether `runner`'s CLI is being asked now.
    pub(crate) fn is_asking(&self, runner: &str) -> bool {
        self.state().asking.contains_key(runner)
    }

    /// The question a `begin_` method allowed is over, at `now`.
    pub(crate) fn end_question(&self, runner: &str, now: i64) {
        let mut state = self.state();
        if state.asking.remove(runner) == Some(true) {
            state.forced_ended.insert(runner.to_owned(), now);
        }
    }

    /// Replaces `runner`'s windows with what its CLI said when asked at
    /// `asked_at`: a window it no longer calls locked stops refusing, one it
    /// calls locked refuses. An agent's report or refusal that came after the
    /// question is newer, so the answer is dropped; returns whether it was kept.
    pub(crate) fn answer(
        &self,
        runner: &str,
        windows: Vec<LimitWindow>,
        asked_at: i64,
        now: i64,
    ) -> bool {
        let mut state = self.state();
        if state
            .newest
            .get(runner)
            .is_some_and(|report| report.reported_at > asked_at)
        {
            return false;
        }
        state.keep(runner, windows, now);
        true
    }

    /// The newest report of each runner that reported since the start, by runner id.
    pub(crate) fn newest(&self) -> Vec<RunnerLimits> {
        self.state().newest.values().cloned().collect()
    }

    /// Records that `runner`'s allowance ran out in `window` (a name, when
    /// the runner said which): that window refuses until `resets_at`. A
    /// window the runner never reported is added. Returns the runner's
    /// windows as they now stand, to log.
    pub(crate) fn refuse(
        &self,
        runner: &str,
        window: Option<&str>,
        resets_at: Option<i64>,
        now: i64,
    ) -> Vec<LimitWindow> {
        let name = window.unwrap_or(UNNAMED_WINDOW);
        // A reset already past says nothing true: the window refuses until lifted.
        let resets_at = resets_at.filter(|at| *at > now);
        let mut state = self.state();
        let report = state
            .newest
            .entry(runner.to_owned())
            .or_insert_with(|| RunnerLimits {
                runner: runner.to_owned(),
                windows: Vec::new(),
                reported_at: now,
            });
        report.reported_at = now;
        let spent = LimitWindow {
            name: name.to_owned(),
            used: 1.0,
            resets_at,
            refused: true,
        };
        match report.windows.iter_mut().find(|w| w.name == name) {
            Some(held) => {
                held.used = 1.0;
                held.refused = true;
                held.resets_at = resets_at.or(held.resets_at);
            }
            None => report.windows.push(spent),
        }
        report.windows.clone()
    }

    /// The window of `runner` that refuses requests at `now`, if one does:
    /// the one that resets last. A refusal with no reset time holds until a
    /// newer report says otherwise.
    pub(crate) fn refusing(&self, runner: &str, now: i64) -> Option<LimitWindow> {
        let state = self.state();
        let report = state.newest.get(runner)?;
        report
            .windows
            .iter()
            .filter(|w| w.refused && w.resets_at.is_none_or(|at| at > now))
            .max_by_key(|w| w.resets_at.unwrap_or(i64::MAX))
            .cloned()
    }

    /// The user says `runner` may be asked again: its refusals are lifted
    /// until it reports otherwise.
    pub(crate) fn lift(&self, runner: &str) {
        if let Some(report) = self.state().newest.get_mut(runner) {
            for window in &mut report.windows {
                window.refused = false;
            }
        }
    }
}

/// The name of a window that ran out when the runner did not say which.
const UNNAMED_WINDOW: &str = "plan";

/// At most once a minute per agent, unless a used share moved by more than
/// a point, a window refuses or stops refusing, or a window came or went.
fn worth_logging(
    last: Option<&(i64, Vec<LimitWindow>)>,
    windows: &[LimitWindow],
    now: i64,
) -> bool {
    let Some((at, logged)) = last else {
        return true;
    };
    if now.saturating_sub(*at) >= LOG_INTERVAL_MS || logged.len() != windows.len() {
        return true;
    }
    windows.iter().any(
        |window| match logged.iter().find(|old| old.name == window.name) {
            None => true,
            Some(old) => old.refused != window.refused || (old.used - window.used).abs() > LOG_STEP,
        },
    )
}

#[cfg(test)]
mod tests {
    use super::*;

    fn window(name: &str, used: f64, refused: bool) -> LimitWindow {
        LimitWindow {
            name: name.to_owned(),
            used,
            resets_at: Some(1_000),
            refused,
        }
    }

    #[test]
    fn limits_are_logged_once_a_minute_unless_something_moves() {
        let board = LimitBoard::default();
        let at = |used: f64| {
            [
                window("five_hour", used, false),
                window("seven_day", 0.3, false),
            ]
        };
        let t0 = 1_700_000_000_000;
        // The first report of an agent is always logged.
        assert!(board.report("claude", "s1", "a1", &at(0.40), t0));
        // Small moves within the minute are not.
        assert!(!board.report("claude", "s1", "a1", &at(0.405), t0 + 1_000));
        assert!(!board.report("claude", "s1", "a1", &at(0.41), t0 + 2_000));
        // Compared with what was logged, not with the last report.
        assert!(board.report("claude", "s1", "a1", &at(0.4101), t0 + 3_000));
        // A minute after the last logged one, even unchanged.
        assert!(!board.report("claude", "s1", "a1", &at(0.4101), t0 + 62_999));
        assert!(board.report("claude", "s1", "a1", &at(0.4101), t0 + 63_000));
        // Refusing, or no longer refusing, is logged at once.
        let refusing = [
            window("five_hour", 0.4101, true),
            window("seven_day", 0.3, false),
        ];
        assert!(board.report("claude", "s1", "a1", &refusing, t0 + 64_000));
        assert!(!board.report("claude", "s1", "a1", &refusing, t0 + 65_000));
        assert!(board.report("claude", "s1", "a1", &at(0.4101), t0 + 66_000));
        // A window that appears or goes.
        assert!(board.report("claude", "s1", "a1", &at(0.4101)[..1], t0 + 67_000));
        let other = [window("opus", 0.4101, false)];
        assert!(board.report("claude", "s1", "a1", &other, t0 + 68_000));
        // Every agent has its own minute.
        assert!(board.report("claude", "s1", "a2", &at(0.4101), t0 + 68_500));
        assert!(board.report("claude", "s2", "a1", &at(0.4101), t0 + 69_000));
        // A move of exactly one point is not more than a point.
        let used = |used: f64| [window("five_hour", used, false)];
        assert!(board.report("claude", "s3", "a1", &used(0.0), t0));
        assert!(!board.report("claude", "s3", "a1", &used(0.01), t0 + 1_000));
    }

    #[test]
    fn the_newest_report_of_each_runner_is_kept() {
        let board = LimitBoard::default();
        assert_eq!(board.newest(), []);
        board.report("mock", "s1", "a1", &[window("five_hour", 0.1, false)], 10);
        board.report("claude", "s2", "a2", &[window("five_hour", 0.2, false)], 20);
        // Kept as newest even when it is not logged.
        board.report("mock", "s3", "a3", &[window("five_hour", 0.15, false)], 30);
        board.report("mock", "s3", "a3", &[window("five_hour", 0.151, false)], 40);
        let newest = board.newest();
        assert_eq!(
            newest,
            [
                RunnerLimits {
                    runner: "claude".into(),
                    windows: vec![window("five_hour", 0.2, false)],
                    reported_at: 20,
                },
                RunnerLimits {
                    runner: "mock".into(),
                    windows: vec![window("five_hour", 0.151, false)],
                    reported_at: 40,
                },
            ]
        );
    }

    #[test]
    fn agents_not_heard_of_for_an_hour_are_forgotten() {
        let board = LimitBoard::default();
        let windows = [window("five_hour", 0.1, false)];
        board.report("mock", "s1", "a1", &windows, 0);
        board.report("mock", "s2", "a2", &windows, FORGET_AFTER_MS + 1);
        assert_eq!(board.state().logged.len(), 1);
    }

    #[test]
    fn a_cli_is_asked_when_nothing_newer_than_five_minutes_is_known_and_one_question_at_a_time() {
        let board = LimitBoard::default();
        assert!(board.begin_question("claude", 1_000));
        // One at a time, and not again while the answer is awaited.
        assert!(!board.begin_question("claude", 1_000 + STALE_AFTER_MS));
        board.end_question("claude", 1_000);
        // A failed question counts as an attempt: the next is five minutes after it.
        assert!(!board.begin_question("claude", 1_000 + STALE_AFTER_MS - 1));
        assert!(board.begin_question("claude", 1_000 + STALE_AFTER_MS));
        board.end_question("claude", 1_000 + STALE_AFTER_MS);
        // An agent's report is as good as an answer.
        let at = 10 * STALE_AFTER_MS;
        board.report("claude", "s1", "a1", &[window("five_hour", 0.1, false)], at);
        assert!(!board.begin_question("claude", at + STALE_AFTER_MS - 1));
        assert!(board.begin_question("claude", at + STALE_AFTER_MS));
        // Each runner has its own.
        assert!(board.begin_question("codex", at));
    }

    #[test]
    fn a_forced_question_ignores_age_waits_for_a_running_one_and_keeps_a_ten_second_gap() {
        let board = LimitBoard::default();
        let t0 = 1_000_000;
        // A report a second old is fresh for the background rule, not for a forced one.
        board.report("claude", "s1", "a1", &[window("five_hour", 0.1, false)], t0);
        assert!(!board.begin_question("claude", t0 + 1_000));
        assert_eq!(
            board.begin_forced_question("claude", t0 + 1_000),
            Forced::Started
        );
        assert!(board.is_asking("claude"));
        // One at a time, for both kinds of question.
        assert_eq!(
            board.begin_forced_question("claude", t0 + 1_001),
            Forced::Running
        );
        assert!(!board.begin_question("claude", t0 + 10 * STALE_AFTER_MS));
        board.end_question("claude", t0 + 2_000);
        assert!(!board.is_asking("claude"));
        // Ten seconds from the end of the last forced one.
        assert_eq!(
            board.begin_forced_question("claude", t0 + 11_999),
            Forced::TooSoon
        );
        assert_eq!(
            board.begin_forced_question("claude", t0 + 12_000),
            Forced::Started
        );
        board.end_question("claude", t0 + 12_000);
        // A background question does not start the gap.
        assert!(board.begin_question("codex", t0));
        board.end_question("codex", t0);
        assert_eq!(board.begin_forced_question("codex", t0), Forced::Started);
        // Each runner has its own gap.
        assert_eq!(board.begin_forced_question("zed", t0), Forced::Started);
    }

    #[test]
    fn an_answer_replaces_the_windows_so_a_stale_refusal_is_cleared_and_a_locked_window_refuses() {
        let board = LimitBoard::default();
        board.refuse("claude", Some("five_hour"), Some(5_000), 10);
        board.refuse("claude", None, None, 11);
        assert!(board.refusing("claude", 20).is_some());
        // The CLI says nothing is locked: both refusals go, the unnamed one too.
        let open = vec![window("five_hour", 0.3, false)];
        assert!(board.answer("claude", open.clone(), 100, 120));
        assert_eq!(board.refusing("claude", 130), None);
        assert_eq!(board.newest()[0].windows, open);
        assert_eq!(board.newest()[0].reported_at, 120);
        // Locked: refuses until the reset it names.
        let locked = vec![window("five_hour", 1.0, true)];
        assert!(board.answer("claude", locked, 200, 220));
        assert_eq!(board.refusing("claude", 230).unwrap().name, "five_hour");
    }

    #[test]
    fn an_answer_older_than_what_an_agent_reported_since_is_dropped() {
        let board = LimitBoard::default();
        // Asked at 100; the agent was refused at 150 and the answer came at 200.
        board.refuse("claude", Some("five_hour"), Some(9_000), 150);
        assert!(!board.answer("claude", vec![window("five_hour", 0.3, false)], 100, 200));
        assert!(board.refusing("claude", 210).is_some());
        board.report("codex", "s1", "a1", &[window("five_hour", 0.5, false)], 150);
        assert!(!board.answer("codex", vec![window("five_hour", 0.1, false)], 100, 200));
        assert_eq!(board.newest()[1].windows[0].used, 0.5);
        // A first answer has nothing to be older than.
        assert!(board.answer("mock", vec![window("five_hour", 0.1, false)], 100, 200));
    }

    #[test]
    fn a_spent_window_refuses_until_it_resets_or_is_lifted() {
        let board = LimitBoard::default();
        assert_eq!(board.refusing("claude", 0), None);
        board.report("claude", "s1", "a1", &[window("five_hour", 0.9, false)], 10);
        assert_eq!(board.refusing("claude", 20), None);
        // The window the runner named; its reset time when it said one.
        let windows = board.refuse("claude", Some("five_hour"), Some(5_000), 20);
        let spent = LimitWindow {
            name: "five_hour".into(),
            used: 1.0,
            resets_at: Some(5_000),
            refused: true,
        };
        assert_eq!(windows, std::slice::from_ref(&spent));
        assert_eq!(board.refusing("claude", 4_999), Some(spent));
        assert_eq!(board.refusing("claude", 5_000), None);
        assert_eq!(board.refusing("codex", 20), None);
        // A window nobody named, with no reset time, refuses until lifted.
        let windows = board.refuse("codex", None, None, 30);
        assert_eq!(windows[0].name, "plan");
        assert!(board.refusing("codex", i64::MAX - 1).is_some());
        board.lift("codex");
        assert_eq!(board.refusing("codex", 40), None);
        // A reset time already past refuses until lifted: no ping-pong between two runners.
        board.refuse("codex", Some("five_hour"), Some(1), 60);
        assert!(board.refusing("codex", 70).is_some());
        // A known window keeps its reset time when the runner gave none.
        board.refuse("claude", Some("five_hour"), None, 50);
        assert_eq!(board.refusing("claude", 60).unwrap().resets_at, Some(5_000));
    }
}
