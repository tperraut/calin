//! Private network mode (`docs/specs/2026-12-05-private-network.md`): the
//! addresses Calin also listens on, what marks a request that came through a
//! trusted private origin, and the lock that lets only paired browsers past.
//! Which origins are trusted is `calin-auth`'s to parse.

use std::net::SocketAddr;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use axum::http::Method;
use calin_auth::{Clock, FailureLimiter, PrivateConfig, PrivateOrigin};
use calin_proto::{PrivateListener, PrivateNetworkStatus};
use tokio::net::TcpListener;
use tokio_util::sync::CancellationToken;

use crate::API_ROOT;

/// Retries of an address that is on no interface yet: every few seconds at
/// first (the tailnet usually comes up soon after boot), then less often.
const RETRY_SOON: Duration = Duration::from_secs(5);
const RETRY_SOON_TIMES: u32 = 6;
const RETRY_LATER: Duration = Duration::from_secs(30);

/// The trusted private origins, the addresses Calin listens on for them,
/// and the limit on pairing attempts through them.
pub struct PrivateNetwork {
    config: PrivateConfig,
    listeners: Vec<Listening>,
    /// Failed pairings per client address (spec section 6).
    pub(crate) pair_attempts: FailureLimiter,
}

struct Listening {
    addr: SocketAddr,
    up: AtomicBool,
}

impl PrivateNetwork {
    pub fn new(config: PrivateConfig, clock: Arc<dyn Clock>) -> Self {
        let listeners = config
            .listen_addrs()
            .into_iter()
            .map(|addr| Listening {
                addr,
                up: AtomicBool::new(false),
            })
            .collect();
        Self {
            config,
            listeners,
            pair_attempts: FailureLimiter::new(clock),
        }
    }

    pub fn origins(&self) -> &[PrivateOrigin] {
        self.config.origins()
    }

    /// The addresses to listen on, each once.
    pub fn listen_addrs(&self) -> Vec<SocketAddr> {
        self.listeners
            .iter()
            .map(|listening| listening.addr)
            .collect()
    }

    fn mark_listening(&self, addr: SocketAddr, up: bool) {
        if let Some(listening) = self.listeners.iter().find(|l| l.addr == addr) {
            listening.up.store(up, Ordering::Relaxed);
        }
    }

    /// What `GET /health` says of this mode.
    pub(crate) fn status(&self) -> PrivateNetworkStatus {
        PrivateNetworkStatus {
            origins: self
                .origins()
                .iter()
                .map(|origin| origin.origin().to_owned())
                .collect(),
            listeners: self
                .listeners
                .iter()
                .map(|listening| PrivateListener {
                    address: listening.addr.to_string(),
                    listening: listening.up.load(Ordering::Relaxed),
                })
                .collect(),
        }
    }
}

impl std::fmt::Debug for PrivateNetwork {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("PrivateNetwork")
            .field("listen", &self.listen_addrs())
            .finish_non_exhaustive()
    }
}

/// On every request a private listener accepted: the router it serves adds
/// it, and no header can.
#[derive(Clone, Copy, Debug)]
pub(crate) struct PrivateArrival;

/// On every request the guard placed as through a trusted private origin.
#[derive(Clone, Copy, Debug)]
pub(crate) struct ThroughPrivateOrigin {
    /// The origin is `https`: its cookie gets `Secure`.
    pub(crate) https: bool,
}

/// The only routes that answer a browser that is not paired, through a
/// private origin: what it takes to pair with a code (spec section 4).
pub(crate) fn open_without_pairing(method: &Method, path: &str) -> bool {
    let Some(route) = path.strip_prefix(API_ROOT) else {
        return false;
    };
    matches!(
        (method.clone(), route),
        (Method::GET | Method::HEAD, "/browser") | (Method::POST, "/browser/pair")
    )
}

impl PrivateNetwork {
    /// A private address bound at start, or `None` when it is on no
    /// interface yet. Any other failure stops the server: the port is taken.
    pub(crate) async fn bind_at_start(
        &self,
        addr: SocketAddr,
    ) -> std::io::Result<Option<TcpListener>> {
        let bound = bind_or_wait(addr).await;
        if let Ok(Some(_)) = &bound {
            self.mark_listening(addr, true);
        }
        bound
    }
}

async fn bind_or_wait(addr: SocketAddr) -> std::io::Result<Option<TcpListener>> {
    match TcpListener::bind(addr).await {
        Ok(listener) => Ok(Some(listener)),
        Err(error) if error.kind() == std::io::ErrorKind::AddrNotAvailable => {
            tracing::warn!(
                %addr,
                "the private address is on no interface of this machine yet (is the tailnet up?); \
                 Calin serves loopback now and tries again"
            );
            Ok(None)
        }
        Err(error) => Err(std::io::Error::new(
            error.kind(),
            format!("cannot listen on the private address {addr}: {error}"),
        )),
    }
}

/// Binds `addr` once it exists, or gives up when `closing` is cancelled.
async fn bind_when_available(addr: SocketAddr, closing: &CancellationToken) -> Option<TcpListener> {
    let mut tries = 0u32;
    loop {
        let wait = if tries < RETRY_SOON_TIMES {
            RETRY_SOON
        } else {
            RETRY_LATER
        };
        tokio::select! {
            () = closing.cancelled() => return None,
            () = tokio::time::sleep(wait) => {}
        }
        tries = tries.saturating_add(1);
        match TcpListener::bind(addr).await {
            Ok(listener) => return Some(listener),
            Err(error) if error.kind() == std::io::ErrorKind::AddrNotAvailable => {}
            Err(error) => tracing::warn!(%addr, %error, "cannot listen on the private address yet"),
        }
    }
}

/// Serves `app` on the private address `addr` until `closing` is cancelled,
/// binding it first when it was not up at start.
pub(crate) async fn serve(
    network: Arc<PrivateNetwork>,
    addr: SocketAddr,
    bound: Option<TcpListener>,
    app: axum::Router,
    closing: CancellationToken,
) {
    let listener = match bound {
        Some(listener) => listener,
        None => match bind_when_available(addr, &closing).await {
            Some(listener) => {
                network.mark_listening(addr, true);
                listener
            }
            None => return,
        },
    };
    tracing::info!(%addr, "listening on the private address");
    let app = app
        .layer(axum::Extension(PrivateArrival))
        .into_make_service_with_connect_info::<SocketAddr>();
    let served = axum::serve(listener, app)
        .with_graceful_shutdown(async move { closing.cancelled().await })
        .await;
    if let Err(error) = served {
        tracing::error!(%addr, %error, "the private address stopped serving");
        network.mark_listening(addr, false);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_the_two_pairing_routes_answer_an_unpaired_browser() {
        for (method, path) in [
            (Method::GET, "/api/v1/browser"),
            (Method::HEAD, "/api/v1/browser"),
            (Method::POST, "/api/v1/browser/pair"),
        ] {
            assert!(open_without_pairing(&method, path), "{method} {path}");
        }
        for (method, path) in [
            (Method::POST, "/api/v1/browser"),
            (Method::GET, "/api/v1/browser/pair"),
            (Method::POST, "/api/v1/browser/codes"),
            (Method::GET, "/api/v1/browsers"),
            (Method::GET, "/api/v1/browser/"),
            (Method::GET, "/api/v1/browser?x=1"),
            (Method::GET, "/api/v1/health"),
            (Method::GET, "/api/v1/me"),
            (Method::GET, "/api/v1/ws"),
            (Method::GET, "/api/browser"),
            (Method::GET, "/browser"),
            (Method::GET, "/api/v1/browser/../sessions"),
        ] {
            assert!(!open_without_pairing(&method, path), "{method} {path}");
        }
    }

    #[test]
    fn the_status_lists_the_origins_and_which_addresses_listen() {
        let config =
            PrivateConfig::from_urls("http://calin.tail.example:4680,http://100.64.0.5:4680")
                .unwrap();
        let network = PrivateNetwork::new(config, Arc::new(calin_auth::SystemClock));
        let addr: SocketAddr = "100.64.0.5:4680".parse().unwrap();
        assert_eq!(network.listen_addrs(), vec![addr]);
        let before = network.status();
        assert_eq!(
            before.origins,
            vec!["http://calin.tail.example:4680", "http://100.64.0.5:4680"]
        );
        assert_eq!(
            before.listeners,
            vec![PrivateListener {
                address: "100.64.0.5:4680".to_owned(),
                listening: false
            }]
        );
        network.mark_listening(addr, true);
        assert!(network.status().listeners[0].listening);
    }

    #[tokio::test]
    async fn an_address_on_no_interface_waits_and_a_taken_port_stops_the_start() {
        // TEST-NET-1 is on no interface of a test machine.
        let absent: SocketAddr = "192.0.2.1:0".parse().unwrap();
        assert!(bind_or_wait(absent).await.unwrap().is_none());
        let taken = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let error = bind_or_wait(taken.local_addr().unwrap()).await.unwrap_err();
        assert!(error.to_string().contains("private address"), "{error}");
    }
}
