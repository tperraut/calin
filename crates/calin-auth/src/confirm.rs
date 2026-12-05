//! Confirmed actions (GitHub work spec, section 7): single-use tokens that
//! only a browser of the user's can get, and, in local mode, the paired
//! browsers that may ask for them.
//!
//! Nothing here knows HTTP or what an action is: a token is bound to an
//! opaque text the server builds from the action, and to the [`Holder`] it
//! was issued to. Every refusal is a [`Refusal`], and each has a test.

use std::collections::VecDeque;
use std::path::PathBuf;
use std::sync::{Arc, Mutex, MutexGuard, PoisonError};

use serde::{Deserialize, Serialize};

use crate::clock::Clock;
use crate::cookie::single_token_cookie;
use crate::json::parse_object;
use crate::secret::{
    RandomError, base64url, base64url_decode, constant_time_eq, has_token_shape, random_bytes,
    random_id, random_token, redacted_debug, sha256,
};
use crate::store::{MAX_USER_AGENT_CHARS, clean_text, write_atomically};

/// The cookie that holds a paired browser's secret, in local mode.
pub const BROWSER_COOKIE: &str = "calin_browser";
/// How long a confirmation token is good for: 10 minutes.
pub const CONFIRMATION_LIFETIME_SECS: u64 = 10 * 60;
/// How long a pairing code is good for: 10 minutes.
pub const PAIRING_CODE_LIFETIME_SECS: u64 = 10 * 60;
/// Tokens kept at once, in all and per holder; the oldest goes first.
const MAX_TOKENS: usize = 256;
const MAX_TOKENS_PER_HOLDER: usize = 16;
/// Wrong codes in a row that end every open code.
const MAX_CODE_FAILURES: u32 = 5;
/// Codes open at once; the oldest goes first.
const MAX_CODES: usize = 4;
/// Paired browsers kept; pairing one more is refused.
const MAX_BROWSERS: usize = 16;
/// The browser cookie lives as long as browsers let one: 400 days.
const BROWSER_COOKIE_MAX_AGE: u64 = 400 * 24 * 60 * 60;
/// 32 letters and digits that cannot be read as one another (no I, O, 0, 1),
/// so a byte maps to one of them without bias (`byte % 32`).
const CODE_ALPHABET: &[u8; 32] = b"ABCDEFGHJKLMNPQRSTUVWXYZ23456789";
const CODE_CHARS: usize = 8;
/// "Last seen" moves in steps of this many seconds: a minute is as precise as
/// anyone reads it, and the list does not churn on every request.
const SEEN_STEP_SECS: u64 = 60;

/// Why a token, a code or a browser was refused. The reasons are for logs
/// and tests; a client is told less.
#[derive(Clone, Copy, Debug, PartialEq, Eq, thiserror::Error)]
pub enum Refusal {
    #[error("no confirmation token was sent")]
    Missing,
    #[error("the confirmation token is not one this server issued, or it was used")]
    Unknown,
    #[error("the confirmation token expired")]
    Expired,
    #[error("the confirmation token was issued to another browser")]
    OtherHolder,
    #[error("the confirmation token was issued for another action")]
    OtherAction,
    #[error("this browser is not paired")]
    NotPaired,
    #[error("a browser is already paired: pairing another needs a code")]
    AlreadyPaired,
    #[error("this browser may only pair with a code")]
    CodeRequired,
    #[error("the pairing code is wrong or expired")]
    WrongCode,
    #[error("too many browsers are paired")]
    TooManyBrowsers,
    #[error("no paired browser has this id")]
    UnknownBrowser,
    #[error("the only paired browser cannot be revoked")]
    LastBrowser,
    #[error(transparent)]
    Random(#[from] RandomError),
    #[error("the paired browsers could not be saved")]
    NotSaved,
    #[error(
        "the file of paired browsers could not be read: nothing pairs until it is fixed or deleted"
    )]
    Locked,
}

/// Who a token was issued to: one browser session (public mode) or one
/// paired browser (local mode). Opaque; equal holders are the same browser.
#[derive(Clone, PartialEq, Eq)]
pub struct Holder(String);
redacted_debug!(Holder);

impl Holder {
    /// A browser session of public mode, by its session id.
    pub fn session(session_id: &str) -> Self {
        Self(format!("session:{session_id}"))
    }
}

/// A token as issued: the secret, once, and when it stops being good.
#[derive(Clone, PartialEq, Eq)]
pub struct IssuedToken {
    pub token: String,
    /// Seconds since the Unix epoch.
    pub expires_at: u64,
}
redacted_debug!(IssuedToken);

struct Pending {
    hash: [u8; 32],
    holder: Holder,
    bound_to: String,
    expires_at: u64,
}

/// The confirmation tokens issued and not used yet. In memory only: a
/// restart forgets them, and the user clicks again.
pub struct Confirmations {
    clock: Arc<dyn Clock>,
    pending: Mutex<VecDeque<Pending>>,
}

impl std::fmt::Debug for Confirmations {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("Confirmations").finish_non_exhaustive()
    }
}

impl Confirmations {
    pub fn new(clock: Arc<dyn Clock>) -> Self {
        Self {
            clock,
            pending: Mutex::new(VecDeque::new()),
        }
    }

    /// A token for one request of `holder`'s, bound to `bound_to`.
    pub fn issue(&self, holder: Holder, bound_to: String) -> Result<IssuedToken, Refusal> {
        let token = random_token()?;
        let now = self.clock.now();
        let expires_at = now + CONFIRMATION_LIFETIME_SECS;
        let mut pending = lock(&self.pending);
        pending.retain(|one| one.expires_at > now);
        // One holder cannot push out the tokens of another (public mode has several).
        let mine = pending.iter().filter(|one| one.holder == holder).count();
        if mine >= MAX_TOKENS_PER_HOLDER
            && let Some(at) = pending.iter().position(|one| one.holder == holder)
        {
            pending.remove(at);
        }
        while pending.len() >= MAX_TOKENS {
            pending.pop_front();
        }
        pending.push_back(Pending {
            hash: sha256(token.as_bytes()),
            holder,
            bound_to,
            expires_at,
        });
        Ok(IssuedToken { token, expires_at })
    }

    /// Uses up `token` and checks it was issued to `holder` for `bound_to`
    /// and is still good. A token that was found is gone whatever the answer.
    pub fn redeem(
        &self,
        token: Option<&str>,
        holder: &Holder,
        bound_to: &str,
    ) -> Result<(), Refusal> {
        let token = token.ok_or(Refusal::Missing)?;
        if !has_token_shape(token) {
            return Err(Refusal::Unknown);
        }
        let hash = sha256(token.as_bytes());
        let found = {
            let mut pending = lock(&self.pending);
            let at = pending
                .iter()
                .position(|one| constant_time_eq(&one.hash, &hash))
                .ok_or(Refusal::Unknown)?;
            pending.remove(at).ok_or(Refusal::Unknown)?
        };
        if found.expires_at <= self.clock.now() {
            return Err(Refusal::Expired);
        }
        if found.holder != *holder {
            return Err(Refusal::OtherHolder);
        }
        if found.bound_to != bound_to {
            return Err(Refusal::OtherAction);
        }
        Ok(())
    }
}

/// A paired browser's secret, in two halves that travel apart:
///
/// - the **cookie**, `HttpOnly`, which no script of the page can read;
/// - the **key**, which the page keeps in its own storage and sends in the
///   [`BROWSER_KEY_HEADER`] header. Storage is scoped to the origin, port
///   included; cookies are not, so a server on another port of the same host
///   can be sent the cookie but never the key.
///
/// Holding both proves nothing until [`PairedBrowsers::holder`] finds their hash.
#[derive(Clone, PartialEq, Eq)]
pub struct BrowserSecret {
    cookie: String,
    key: String,
}
redacted_debug!(BrowserSecret);

/// The header that carries a paired browser's key.
pub const BROWSER_KEY_HEADER: &str = "x-calin-browser-key";

impl BrowserSecret {
    /// From the request's `Cookie` header values and its key header; none
    /// unless both are there and shaped like secrets, and the cookie is not
    /// sent twice with two values.
    pub fn from_request<'a>(
        cookie_headers: impl IntoIterator<Item = &'a str>,
        key: Option<&str>,
    ) -> Option<Self> {
        let key = key.filter(|key| has_token_shape(key))?.to_owned();
        let cookie = single_token_cookie(cookie_headers, BROWSER_COOKIE)?;
        Some(Self { cookie, key })
    }

    fn generate() -> Result<Self, RandomError> {
        Ok(Self {
            cookie: random_token()?,
            key: random_token()?,
        })
    }

    /// The `Set-Cookie` value of the cookie half: only to the API, never to a
    /// script, never on a request from another site.
    pub fn set_cookie(&self) -> String {
        format!(
            "{BROWSER_COOKIE}={}; Path=/api; Max-Age={BROWSER_COOKIE_MAX_AGE}; HttpOnly; SameSite=Strict",
            self.cookie
        )
    }

    /// [`BrowserSecret::set_cookie`] with `Secure`, for a browser that paired
    /// over `https` (private network spec, section 5). Over plain `http` a
    /// browser would drop a `Secure` cookie.
    pub fn set_secure_cookie(&self) -> String {
        format!("{}; Secure", self.set_cookie())
    }

    /// The `Set-Cookie` value that removes the cookie half, for a browser
    /// whose pairing was just revoked.
    pub fn clear_cookie() -> &'static str {
        "calin_browser=; Path=/api; Max-Age=0; HttpOnly; SameSite=Strict"
    }

    /// The key half, for the page to keep; given once, in the answer to the
    /// pairing, which only a page of the same origin can read.
    pub fn key(&self) -> &str {
        &self.key
    }

    fn hash(&self) -> [u8; 32] {
        // Both halves are token-shaped and hold no `.`: the join is unambiguous.
        sha256(format!("{}.{}", self.cookie, self.key).as_bytes())
    }
}

/// A pairing code as issued.
#[derive(Clone, PartialEq, Eq)]
pub struct IssuedCode {
    pub code: String,
    /// Seconds since the Unix epoch.
    pub expires_at: u64,
}
redacted_debug!(IssuedCode);

/// How a browser came to be paired (GitHub work spec, section 7).
#[derive(Serialize, Deserialize, Clone, Copy, Debug, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
pub enum PairedWith {
    /// It was the first: it paired without a code.
    First,
    /// A paired browser made the code it typed.
    Code,
}

#[derive(Serialize, Deserialize, Clone)]
struct PairedBrowser {
    id: String,
    /// SHA-256 of the secret, base64url: the file never holds a secret.
    hash: String,
    paired_at: u64,
    // What tells one browser from another in the list. Optional: a file
    // written before they existed lacks them and still loads.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    paired_with: Option<PairedWith>,
    /// Its `User-Agent` when it paired, without control characters, bounded.
    #[serde(default, skip_serializing_if = "Option::is_none")]
    user_agent: Option<String>,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    last_seen: Option<u64>,
}

/// A paired browser as listed: never its hash.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct PairedBrowserInfo {
    /// What [`PairedBrowsers::revoke`] takes. Not a secret.
    pub id: String,
    /// Seconds since the Unix epoch.
    pub paired_at: u64,
    /// `None` for a browser paired before Calin recorded it.
    pub paired_with: Option<PairedWith>,
    pub user_agent: Option<String>,
    /// When it was last seen by this server, to the minute; `None` when not
    /// since it was recorded.
    pub last_seen: Option<u64>,
    /// The browser the list was asked for.
    pub current: bool,
}

/// The holder a paired browser's requests are made by.
fn browser_holder(id: &str) -> Holder {
    Holder(format!("browser:{id}"))
}

#[derive(Serialize, Deserialize, Default)]
struct BrowsersFile {
    browsers: Vec<PairedBrowser>,
}

struct OpenCode {
    hash: [u8; 32],
    expires_at: u64,
    /// The paired browser that asked for it: its next code ends this one.
    holder: Holder,
}

#[derive(Default)]
struct Pairing {
    browsers: Vec<PairedBrowser>,
    codes: Vec<OpenCode>,
    failures: u32,
    /// The file could not be read: refusing beats starting empty.
    locked: bool,
    /// The file is behind memory: a "last seen" moved, or a revocation's
    /// write failed. The next write, or [`PairedBrowsers::flush`], catches up.
    unsaved: bool,
}

/// The browsers paired with a local-mode server (`<home>/browsers.json`),
/// and the pairing codes open now (in memory).
pub struct PairedBrowsers {
    /// `None` keeps the pairing in memory only (tests).
    path: Option<PathBuf>,
    clock: Arc<dyn Clock>,
    state: Mutex<Pairing>,
}

impl std::fmt::Debug for PairedBrowsers {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("PairedBrowsers")
            .field("path", &self.path)
            .finish_non_exhaustive()
    }
}

/// How the file of paired browsers was found on opening.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum BrowsersLoaded {
    /// No file: the first browser to open Calin pairs.
    Absent,
    Read {
        browsers: usize,
    },
    /// Unreadable or not ours: nothing pairs until the file is fixed or
    /// deleted and the server started again.
    Corrupt,
}

impl PairedBrowsers {
    /// Reads `path` (blocking: call it from a blocking context or at startup).
    pub fn open(path: PathBuf, clock: Arc<dyn Clock>) -> (Self, BrowsersLoaded) {
        let (browsers, loaded) = match std::fs::read(&path) {
            Err(error) if error.kind() == std::io::ErrorKind::NotFound => {
                (Vec::new(), BrowsersLoaded::Absent)
            }
            Err(_) => (Vec::new(), BrowsersLoaded::Corrupt),
            Ok(bytes) => match parse_object::<BrowsersFile>(&bytes) {
                Ok(file)
                    if file.browsers.iter().all(valid_entry) && distinct_ids(&file.browsers) =>
                {
                    let count = file.browsers.len();
                    (file.browsers, BrowsersLoaded::Read { browsers: count })
                }
                _ => (Vec::new(), BrowsersLoaded::Corrupt),
            },
        };
        let paired = Self {
            path: Some(path),
            clock,
            state: Mutex::new(Pairing {
                browsers,
                locked: loaded == BrowsersLoaded::Corrupt,
                ..Pairing::default()
            }),
        };
        (paired, loaded)
    }

    /// Paired browsers kept in memory only: a restart forgets them.
    pub fn in_memory(clock: Arc<dyn Clock>) -> Self {
        Self {
            path: None,
            clock,
            state: Mutex::new(Pairing::default()),
        }
    }

    /// No browser is paired yet: the next to ask pairs without a code.
    pub fn none_paired(&self) -> bool {
        let state = lock(&self.state);
        state.browsers.is_empty() && !state.locked
    }

    /// The holder `secret` stands for, when it is a paired browser's. Marks
    /// that browser seen now (in memory; see [`PairedBrowsers::flush`]).
    pub fn holder(&self, secret: Option<&BrowserSecret>) -> Option<Holder> {
        seen_holder(&mut lock(&self.state), secret?, self.clock.now())
    }

    /// Whether `holder` is still a paired browser: an open socket asks, so
    /// that it ends with a revocation.
    pub fn still_paired(&self, holder: &Holder) -> bool {
        lock(&self.state)
            .browsers
            .iter()
            .any(|browser| browser_holder(&browser.id) == *holder)
    }

    /// Pairs a new browser: the first one without a code, any other with a
    /// code a paired browser asked for. The secret goes to the browser, half
    /// in its cookie and half in its storage. `user_agent` is kept, cleaned,
    /// so the list can tell this browser from the others.
    /// Blocking: the file is written before this returns.
    pub fn pair(
        &self,
        code: Option<&str>,
        user_agent: Option<&str>,
    ) -> Result<BrowserSecret, Refusal> {
        self.pair_as(code, user_agent, true)
    }

    /// Pairs a new browser with a code only, even when none is paired yet:
    /// a request through a private origin is never the first (private
    /// network spec, section 4). Blocking, like [`PairedBrowsers::pair`].
    pub fn pair_with_code(
        &self,
        code: Option<&str>,
        user_agent: Option<&str>,
    ) -> Result<BrowserSecret, Refusal> {
        self.pair_as(code, user_agent, false)
    }

    fn pair_as(
        &self,
        code: Option<&str>,
        user_agent: Option<&str>,
        may_be_first: bool,
    ) -> Result<BrowserSecret, Refusal> {
        let mut state = lock(&self.state);
        if state.locked {
            return Err(Refusal::Locked);
        }
        let paired_with = if may_be_first && state.browsers.is_empty() {
            PairedWith::First
        } else {
            // Without a code, a browser that may not be first is not told
            // whether another is paired.
            let missing = if may_be_first {
                Refusal::AlreadyPaired
            } else {
                Refusal::CodeRequired
            };
            let code = code.ok_or(missing)?;
            use_code(&mut state, code, self.clock.now())?;
            PairedWith::Code
        };
        if state.browsers.len() >= MAX_BROWSERS {
            return Err(Refusal::TooManyBrowsers);
        }
        let secret = BrowserSecret::generate()?;
        let now = self.clock.now();
        let mut browsers = state.browsers.clone();
        browsers.push(PairedBrowser {
            id: random_id()?,
            hash: base64url(&secret.hash()),
            paired_at: now,
            paired_with: Some(paired_with),
            user_agent: user_agent
                .map(|agent| clean_text(agent.trim(), MAX_USER_AGENT_CHARS))
                .filter(|agent| !agent.is_empty()),
            last_seen: Some(now),
        });
        self.save(&browsers)?;
        state.browsers = browsers;
        state.unsaved = false;
        Ok(secret)
    }

    /// The paired browsers, `current` (the asking one) first, then in the
    /// order they paired.
    pub fn list(&self, current: Option<&Holder>) -> Vec<PairedBrowserInfo> {
        let mut listed: Vec<PairedBrowserInfo> = lock(&self.state)
            .browsers
            .iter()
            .map(|browser| PairedBrowserInfo {
                id: browser.id.clone(),
                paired_at: browser.paired_at,
                paired_with: browser.paired_with,
                user_agent: browser.user_agent.clone(),
                last_seen: browser.last_seen,
                current: current.is_some_and(|holder| *holder == browser_holder(&browser.id)),
            })
            .collect();
        listed.sort_by_key(|browser| !browser.current);
        listed
    }

    /// Unpairs the browser `id`: its secret stops working at once, and so do
    /// the pairing codes it made. The last paired browser stays: without
    /// one, the next browser to open Calin would pair with no code and
    /// nobody told (GitHub work spec, section 7.2). Answers whether `asking`
    /// revoked itself.
    ///
    /// Blocking: the file is written before this returns. When that write
    /// fails the browser is still revoked in memory, and the error says the
    /// file is behind; the next write or [`PairedBrowsers::flush`] retries.
    pub fn revoke(&self, id: &str, asking: Option<&Holder>) -> Result<bool, Refusal> {
        let mut state = lock(&self.state);
        let at = state
            .browsers
            .iter()
            .position(|browser| browser.id == id)
            .ok_or(Refusal::UnknownBrowser)?;
        if state.browsers.len() == 1 {
            return Err(Refusal::LastBrowser);
        }
        let revoked = browser_holder(&state.browsers.remove(at).id);
        state.codes.retain(|open| open.holder != revoked);
        state.unsaved = true;
        self.save(&state.browsers)?;
        state.unsaved = false;
        Ok(asking == Some(&revoked))
    }

    /// Writes what the file is behind on: "last seen" times, and a
    /// revocation whose write failed. Call it on shutdown.
    /// Blocking: the file is written before this returns.
    pub fn flush(&self) -> Result<(), Refusal> {
        let mut state = lock(&self.state);
        if !state.unsaved || state.locked {
            return Ok(());
        }
        self.save(&state.browsers)?;
        state.unsaved = false;
        Ok(())
    }

    /// A code for another browser to pair with, asked by a paired one. It
    /// ends the codes that browser asked for before: one shown on a screen
    /// and replaced is dead, not open for the rest of its life.
    pub fn new_code(&self, asking: Option<&BrowserSecret>) -> Result<IssuedCode, Refusal> {
        let asking = asking.ok_or(Refusal::NotPaired)?;
        let bytes = random_bytes::<CODE_CHARS>()?;
        let code: String = bytes
            .iter()
            .map(|byte| char::from(CODE_ALPHABET[usize::from(byte % 32)]))
            .collect();
        let now = self.clock.now();
        let expires_at = now + PAIRING_CODE_LIFETIME_SECS;
        // Looked up under the lock the code is added under: a revocation
        // cannot fall between and leave the revoked browser a live code.
        let mut state = lock(&self.state);
        let holder = seen_holder(&mut state, asking, now).ok_or(Refusal::NotPaired)?;
        state
            .codes
            .retain(|open| open.expires_at > now && open.holder != holder);
        while state.codes.len() >= MAX_CODES {
            state.codes.remove(0);
        }
        state.codes.push(OpenCode {
            hash: sha256(code.as_bytes()),
            expires_at,
            holder,
        });
        Ok(IssuedCode { code, expires_at })
    }

    fn save(&self, browsers: &[PairedBrowser]) -> Result<(), Refusal> {
        let Some(path) = &self.path else {
            return Ok(());
        };
        let file = BrowsersFile {
            browsers: browsers.to_vec(),
        };
        let bytes = serde_json::to_vec_pretty(&file).map_err(|_| Refusal::NotSaved)?;
        write_atomically(path, &bytes).map_err(|_| Refusal::NotSaved)
    }
}

/// Uses up the open code that matches `typed` (spaces, dashes and case
/// aside). Wrong codes count; after [`MAX_CODE_FAILURES`] in a row, every
/// open code is gone.
fn use_code(state: &mut Pairing, typed: &str, now: u64) -> Result<(), Refusal> {
    let normalized: String = typed
        .chars()
        .filter(|c| !matches!(c, ' ' | '-'))
        .map(|c| c.to_ascii_uppercase())
        .collect();
    state.codes.retain(|open| open.expires_at > now);
    let hash = sha256(normalized.as_bytes());
    let found = (normalized.len() == CODE_CHARS)
        .then(|| {
            state
                .codes
                .iter()
                .position(|open| constant_time_eq(&open.hash, &hash))
        })
        .flatten();
    match found {
        Some(at) => {
            state.codes.remove(at);
            state.failures = 0;
            Ok(())
        }
        None => {
            state.failures += 1;
            if state.failures >= MAX_CODE_FAILURES {
                state.codes.clear();
                state.failures = 0;
            }
            Err(Refusal::WrongCode)
        }
    }
}

/// The holder `secret` stands for in `state`, which marks that browser seen
/// at `now`.
fn seen_holder(state: &mut Pairing, secret: &BrowserSecret, now: u64) -> Option<Holder> {
    let hash = base64url(&secret.hash());
    let browser = state
        .browsers
        .iter_mut()
        .find(|browser| constant_time_eq(browser.hash.as_bytes(), hash.as_bytes()))?;
    // A clock that stepped back moves it too, so it never stays in the future.
    let due = browser
        .last_seen
        .is_none_or(|seen| now >= seen.saturating_add(SEEN_STEP_SECS) || now < seen);
    let holder = browser_holder(&browser.id);
    if due {
        browser.last_seen = Some(now);
        state.unsaved = true;
    }
    Some(holder)
}

/// Two entries under one id: revoking it would end only one of them.
fn distinct_ids(browsers: &[PairedBrowser]) -> bool {
    let mut ids: Vec<&str> = browsers.iter().map(|browser| browser.id.as_str()).collect();
    ids.sort_unstable();
    ids.windows(2).all(|pair| pair[0] != pair[1])
}

fn valid_entry(browser: &PairedBrowser) -> bool {
    base64url_decode(&browser.hash).is_some_and(|hash| hash.len() == 32) && !browser.id.is_empty()
}

/// A poisoned lock still holds consistent data here: every change is made
/// in one step after the checks.
fn lock<T>(mutex: &Mutex<T>) -> MutexGuard<'_, T> {
    mutex.lock().unwrap_or_else(PoisonError::into_inner)
}

#[cfg(test)]
mod tests;
