# Private network mode: reaching Calin from the owner's other devices

Status: accepted · 2026-12-05 · extends `2026-11-27-remote-access.md` (section 1, the modes) and
`2026-11-29-github-work.md` (sections 7 to 7.2, paired browsers)

Calin runs on the owner's own machines: one personal Linux computer, one work Mac. The owner wants
to use each one from a phone and a laptop, over a private mesh network: Headscale (a self-hosted
control server) with the standard Tailscale clients. Each machine then has a private address
(`100.x.y.z`) and a MagicDNS name. Only the owner's devices are on that network, and the owner
wants "only trusted devices can reach Calin at the assigned address", with no sign-in provider.

Local mode answers loopback only, and lets any local process read. Public mode needs a domain, a
reverse proxy with TLS and an OpenID Connect provider. **Private network mode** is a third mode:
local mode, plus one or more **trusted private origins** that the operator names exactly, through
which every API route and both sockets need a **paired browser**.

| | Local | Private network | Public |
| --- | --- | --- | --- |
| Selected by | default | `CALIN_PRIVATE_URLS` is set | `CALIN_PUBLIC_URL` is set |
| Listens on | loopback | loopback, and each private address named in `CALIN_PRIVATE_URLS` | loopback, behind a reverse proxy |
| Through loopback | unchanged | unchanged (local mode) | sign-in |
| Through a trusted private origin | — | a paired browser for every `/api` route and both sockets; only `GET /browser` and `POST /browser/pair` answer an unpaired one | — |
| How a browser is trusted | the first pairs; others with a code | the same, but the first must pair through loopback | sign-in |

## 1. How traffic reaches Calin

Two ways were considered.

**(a) Calin also listens on the private address.** The operator names the address; Calin binds it
in addition to loopback.

**(b) Calin stays on loopback and a relay forwards.** `tailscale serve --http=<port>
localhost:<port>` serves plain HTTP on the tailnet without a certificate: the Tailscale CLI checks
the HTTPS capability only for the HTTPS serve type (`cmd/tailscale/cli/serve_v2.go`,
`srvType == serveTypeHTTPS`), and a Headscale user reported `--http` working (headscale issue
#1921, 2024-05-02). HTTPS serve needs certificates, which Headscale adds in milestone v0.34; the
latest release is v0.29.8 (2026-11-26). The relay keeps the `Host` and sets `X-Forwarded-For` to
the tailnet peer (`ipn/ipnlocal/serve.go`).

**Decision: (a).** With (b) every request arrives from a loopback peer. Calin could tell a tailnet
request from a local one only by headers the client controls: a tailnet device can send
`Host: 127.0.0.1:4680` through the relay, and Calin would then serve it as a local process, with
open reads and, on a fresh home, the silent first pairing. With (a) the listener a connection
arrived on is the fact that decides, and no header can change it. (a) also gives the real peer
address for rate limiting, needs no command outside Calin, and works the same on Linux and macOS.

Rules of the private listener:

- **Only addresses the operator names.** Calin binds each `http` origin of `CALIN_PRIVATE_URLS`
  whose host is an IP address, on that address and port, and nothing else. A name (MagicDNS) is
  never resolved by Calin: it is only a `Host` value the private listener accepts, and its port
  must be the port of one of the named addresses.
- **Never `0.0.0.0` or `::`, never a public address.** An IP host must be in the Tailscale ranges,
  which Headscale also enforces for its prefixes (`docs/ref/config-example.yaml`: "Use the
  Tailscale ranges, `100.64.0.0/10` and `fd7a:115c:a1e0::/48`, or ranges inside them … headscale
  refuses other ranges"): `100.64.0.0/10` (CGNAT) and `fd7a:115c:a1e0::/48`. A loopback address
  is also accepted: it reaches nothing new, and the browser tests use `[::1]` as a stand-in
  tailnet. Refused, with the reason: unspecified, public, RFC 1918 (`10/8`, `172.16/12`,
  `192.168/16`), link-local, other ULA (`fc00::/7`), multicast. RFC 1918 is a LAN that anyone on
  the same Wi-Fi joins, which is not "only the owner's devices"; other ULA ranges are not
  Tailscale's.
- **CGNAT is ambiguous.** An ISP may give a machine a `100.64.0.0/10` address on its own WAN
  interface. Calin cannot tell; the operator copies the address from `tailscale ip -4`, and Doctor
  shows which addresses Calin listens on.
- **The interface may not be up yet.** At boot Calin can start before `tailscaled`. Binding an
  address that is on no interface fails with "address not available"; Calin then serves loopback
  at once and retries the private address every 5 seconds, then every 30, logging a warning once
  and an info line when it binds. Doctor shows the address as waiting. Any other bind error (the
  port is taken, permission denied) stops the server at start, naming the address.
- **Only tailnet peers.** Linux takes a packet for a local address on any interface (the "weak
  host" model), so a LAN neighbour that routes `100.64.0.5` to this machine's LAN address would
  reach a socket bound to it. The private listener therefore answers only peers in the Tailscale
  ranges or on this machine (loopback); any other peer gets 403 "this address answers the private
  network only", for the app's files too. (Security review, 2026-12-05.)
- **The agents' tool endpoint stays loopback-only.** It already needs a loopback peer, a loopback
  `Host` and no forwarding header; it now also refuses any request that came through a private
  origin, which covers a loopback stand-in such as `[::1]` or `127.0.0.2`.

## 2. Configuration

One variable, in the style of `CALIN_PUBLIC_URL` and `CALIN_ALLOWED_USERS`:

`CALIN_PRIVATE_URLS` — the exact origins users type on their other devices, comma-separated, for
example `http://calin-perso.tail.example:4680,http://100.64.0.5:4680`.

- Each entry is an origin only (`http` or `https`, a host, an optional port; no path, query,
  fragment or credentials), parsed with the same strict URL parser as the public URL. Case and a
  default port are normalized as a browser sends them.
- At least one `http` entry with an IP host gives the address to listen on (section 1). An `http`
  entry with a name needs such an address on the same port. A host named twice (same host and
  port) is an error.
- A name host may not be `localhost`: that would make this machine's own browser a private one.
- `https` entries are accepted for later: Calin never terminates TLS, so such an origin is served
  only by a TLS proxy on this machine that forwards to the loopback address, keeps the `Host` and
  adds `X-Forwarded-For` (section 3). Calin binds nothing for them. Such a proxy passes on the
  `Host` its client chose; section 3 is what keeps that from being a way into local mode.
- **Mutually exclusive with public mode.** Both set is an error at start. Public mode has its own
  credentials (sessions, device tokens) and no paired browsers; mixing the two would need rules
  for which credential holds where, for no use the owner has.
- Set but blank is an error, as for the public URL: an empty value must not silently mean local
  mode. Every problem is listed at once, and the server does not start.
- There is no `serve` flag: like public mode, the setting lives in the service's environment.

## 3. The guard

Each request is first placed:

1. Its `Host` equals (ASCII case aside) the authority of a configured private origin: it came
   **through that private origin**. On the private listener only `http` origins match.
2. Otherwise, on the private listener: refused, 403 "this server does not answer for that host".
   No loopback or other `Host` is ever served there.
3. Otherwise, on the loopback listener, when the request carries a forwarding header
   (`Forwarded`, `X-Forwarded-For`, `X-Forwarded-Host`, `X-Forwarded-Proto`, `X-Real-IP`):
   refused, 403 "a forwarded request must name a private origin". A proxy on this machine passes
   on whatever `Host` its client chose, and a tailnet device that sent `Host: 127.0.0.1:4680` would
   otherwise get local mode's rules, open reads and the silent first pairing included. This is the
   hole that ruled out relay (b) in section 1; it applies in private network mode only, so local
   and public mode are unchanged. A proxy that adds none of these headers is not supported.
4. Otherwise, on the loopback listener: the rules of local or public mode, unchanged.

A request through a private origin on the loopback listener is possible (a TLS proxy, later, or a
local process that chooses that `Host`); it gets the private rules, which are stricter.

**Origin.** Through a private origin, every `Origin` a request that can change state (any method
but `GET`, `HEAD`, `OPTIONS`) or a WebSocket handshake carries must equal exactly that private
origin, scheme and port included; any other `Origin`, loopback ones included, is refused. A
request with no `Origin` is not a browser's, as in the other modes; it still needs both halves of a
paired browser's secret, and pairing needs an `Origin` (`from_the_app`). Reads pass the Origin
check as in the other modes; they need a paired browser anyway (section 4).

**DNS rebinding** stays covered: the `Host` must be one of the configured authorities exactly,
never a wildcard or a suffix, so a hostile name pointed at the private address is refused. The
routes that hand out a token, a code or a pairing answer still need an `Origin` whose authority is
exactly the `Host` (`from_the_app`).

## 4. Who may do what through a private origin

**Every `/api` route needs a paired browser** (both halves: the `calin_browser` cookie and the
`x-calin-browser-key` header, or the socket subprotocol), whatever its level in the route list,
known or not: settings, the repo catalog, file reads and saves, worktree trees, attachments,
health details, terminals and both sockets included. The lock sits in the guard, before any
route, so a route added later cannot be forgotten; a test walks the whole route list through a
private origin. Refusal: 403 "this browser is not paired with Calin: pair it in Settings, This
browser", the answer the app already recognizes.

**An unpaired browser** loads the web app's files (they hold no data) and may call exactly:

- `GET /browser` (and `HEAD`): whether it is paired. Through a private origin `first` is always
  false and `private_origin` is true.
- `POST /browser/pair`, with a code.

**The first browser never pairs through a private origin.** The silent "first browser pairs" rule
(GitHub work spec, section 7) applies only to a request that is not through a private origin.
Through one, pairing always needs a code, even on a fresh home where no browser is paired; the
answer without one is 403 "this browser pairs with a code: make one in Settings, This browser, in
a browser that is paired already". So the owner pairs the first browser on the machine itself
(loopback), makes a code there, and pairs the phone with it.

Once paired, a browser through a private origin is a paired browser like any other: same rights,
listed and revocable in Settings, This browser (section 7.2), its sockets closing when revoked.

## 5. Cookies and headers

- The `calin_browser` cookie keeps `HttpOnly; SameSite=Strict; Path=/api`. It gets `Secure` when
  the private origin it was set through is `https`, and not over plain `http`, where a browser
  would drop it. Cookies are scoped by host name: a browser paired on `127.0.0.1` and the same
  browser on `100.64.0.5` or on the MagicDNS name are three pairings, which is how it should be.
- The Content-Security-Policy's `connect-src` names the socket origin of the private origin the
  page came through (`ws://<authority>`, `wss://` for `https`); for an IPv6 literal, which the
  policy syntax cannot name, `'self'` covers it as for `[::1]`.
- No HSTS through a private origin: over `http` it means nothing, and over `https` the proxy that
  terminates TLS owns that choice.
- No CORS header, as everywhere.

## 6. Guessing pairing codes from the network

A code is 8 characters from 32 (40 bits), lives 10 minutes, works once; at most 4 are open; 5
wrong tries in a row end every open code. An attacker gets at most 5 guesses against at most 4
codes per batch the owner makes: about 2^-35 per batch. That is enough against guessing.

What the network adds is pressure: a device on the tailnet can send wrong codes to end the
owner's codes, again and again. So pairing through a private origin also counts failed attempts
per client address, with the limiter of sign-in callbacks (`FailureLimiter`: 10 failures per 10
minutes, IPv6 per /64 except in `fd7a:115c:a1e0::/48`, where every device of a tailnet shares one
/64 and each address counts on its own; a success gives its slot back): beyond that, 429 before the code is looked
at. The address is the TCP peer on the private listener; `X-Forwarded-For` is read only when the
peer is loopback (a local TLS proxy, later), as for sign-in. A device that keeps ending codes can
still stop a new browser from pairing for a while; it can never pair itself.

## 7. Threat model

| Who | What they can do | What stops the rest |
| --- | --- | --- |
| Someone outside the tailnet | Nothing: Calin listens on the tailnet address only, which WireGuard and the Headscale ACL guard. | Bind validation and the peer check (section 1). |
| A LAN neighbour that routes the tailnet address to this machine | Nothing: its peer address is not a tailnet one. | The peer check (section 1). |
| A hostile network the paired phone joins with the VPN off | Answer for `100.64.0.5` (ordinary CGNAT space) or for a MagicDNS name that public DNS resolves, as that exact origin: read the key from storage, receive the cookie (not `Secure` over `http`), plant a cached page that later runs against the real Calin. | Nothing in Calin over plain `http`. Keep the VPN always on, use names in a domain you own or the IP origin, and move to `https` once Headscale issues certificates. |
| A local TLS proxy that passes a client's `Host: 127.0.0.1` (for an `https` origin) | Nothing: a forwarded request that names no private origin is refused. | Section 3, rule 3. |
| A device on the tailnet, owner's or not (ACL allowing) | Load the app's files; ask `GET /browser`; try codes, rate-limited. | Every other route needs a paired browser (256-bit secret in two halves); no first pairing through the private origin. |
| A compromised device of the owner that is paired | Everything a paired browser can: start agents, read every transcript, open a terminal. | Revoke it in Settings, This browser, from another paired browser. Out of Calin's reach otherwise. |
| A malicious web page in a paired browser | Nothing: it cannot read the key (origin storage), the cookie is `SameSite=Strict`, a custom header needs a CORS preflight Calin never answers, and the Origin guard refuses its writes and sockets. | Sections 3 and 5. |
| A page that rebinds its DNS name to the private address | Nothing: its `Host` is not a configured authority. | Exact-match `Host` list. |
| A process on the same machine | What it could already do in local mode (GitHub work spec, section 7, "what it does not protect against"). Choosing a private `Host` on loopback only makes its requests stricter. | — |

Headscale ACLs decide which devices reach the address; Calin does not read them. Plain HTTP inside
the tunnel is encrypted by WireGuard between devices; the transport is not Calin's.

## 8. The web app

- **The pairing link.** Settings, This browser builds the link of "Pair another browser" from
  the origins the server answers on (`Health.private_network.origins`): the page's own origin when
  it is a private one, else the first private origin; when there are several, the user picks one.
  The note "a phone cannot open this link" shows only when the chosen origin is loopback.
- **An unpaired browser through a private origin** sees one screen in place of the app, as a
  signed-out browser does in public mode: what this address is, and the code field (prefilled from
  a pairing link). After it pairs, the app loads.
- **Doctor** shows a **Network** check: local mode, public mode, or private network mode with each
  origin; a warning for each private address Calin is not listening on yet ("is Tailscale up?").

New wire fields, all optional with serde defaults: `BrowserStatus.private_origin`,
`Health.private_network` (`origins`, and per private address whether Calin listens on it).

## 9. Out of scope

- TLS termination by Calin. An `https` origin is accepted in the configuration and served through
  a local proxy only (section 2).
- Identity headers (`Tailscale-User-Login`): Calin does not trust a header for who someone is.
- Push notifications: none in this mode.
- LAN addresses (RFC 1918) and WireGuard set-ups outside the Tailscale ranges.
- Resolving names or reading interfaces: Calin binds what it is told and reports what it bound.

## 10. Testing

- Configuration: every accepted and refused form, mutual exclusion, everything listed at once.
- Bind validation: each address class.
- Guard: the Host and Origin matrix for private origins, on each listener.
- The route list walked through a private origin: every route refused to an unpaired browser
  except the two pairing routes, and reached by a paired one.
- The first-browser rule: refused through a private origin on a fresh home, allowed on loopback.
- The tool endpoint refuses a request through a private origin, even from a loopback peer.
- Sockets: both refused unpaired, accepted paired, with the private origin's `Origin`.
- Browser end to end (`make e2e`): the server also listens on `[::1]` (on Linux and macOS with no
  setup, unlike `127.0.0.2`), declared as the private origin; a phone-sized browser there sees the
  pairing screen and no data, pairs with a link made on loopback, then reads, and a task started
  on loopback reaches its open page over the event socket. Being IPv6, that origin's socket relies
  on `'self'` (section 5); the IPv4 `ws://` source is checked by the server's private network tests.
- A real Headscale network and a real phone need the owner (`docs/status.md`).
