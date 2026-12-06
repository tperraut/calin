# Headscale for Calin: reference

The steps to install are in `README.md`. This file explains the choices, and covers HTTPS, Proton
VPN, upgrades, backups and problems. Items marked **NOT VERIFIED** could not be checked without
the real server or devices. Each one says how to check it.

## Words to know

- **Headscale.** A server you host yourself. It replaces Tailscale's own control server. It tells
  each device who the other devices are and which keys they use. Your traffic does not pass
  through it.
- **Tailnet.** The private network that Headscale manages. Each device in it gets an address in
  `100.64.0.0/10` and `fd7a:115c:a1e0::/48`. Traffic between devices is encrypted with WireGuard.
- **Node.** One device in the tailnet: a computer, a phone. A node is either **personal** (it
  belongs to a user) or **tagged** (it belongs to a tag, like a server).
- **Pre-auth key.** A one-time password that you create on the server. A device logs in with it
  and joins without a browser step. A key can carry tags: the device then joins as a tagged node.
- **DERP.** A relay. When two devices cannot reach each other directly (strict NAT, blocked UDP),
  they send their encrypted packets through a DERP server. The relay cannot read them.
- **MagicDNS.** Each device gets a name such as `calin-pro.tail.p5t.fr`. The Tailscale app answers
  these names itself. They work only inside the tailnet.
- **ACLs and grants.** The access policy. With no policy, every device can reach every device. With
  a policy, only what a rule allows can pass. This setup uses "grants", the current Tailscale
  format.

Sources: [Headscale registration and identity model](https://headscale.net/stable/ref/registration/),
[Headscale DERP](https://headscale.net/stable/ref/derp/),
[Tailscale DERP servers](https://tailscale.com/kb/1232/derp-servers),
[Headscale policy](https://headscale.net/stable/ref/policy/).

## The choices made, and why

- **DERP: Tailscale's public relays only.** The embedded DERP server of Headscale is off. It
  would need UDP 3478 published on the host, the public IPv4 and IPv6 of the server in the
  config, and its own traffic through Traefik. One embedded relay is also one point of failure.
  Tailscale runs relays in many regions, and clients fail over between them. Relayed traffic stays
  encrypted end to end. **NOT VERIFIED**: what a relay can see (very likely which devices exchange
  packets, and when); Tailscale's DERP page only says it cannot decrypt. To add
  the embedded relay later, follow [Headscale DERP](https://headscale.net/stable/ref/derp/) (set
  `derp.server.enabled: true`, its `ipv4`/`ipv6`, publish `3478:3478/udp` in `compose.yml`, open
  UDP 3478 on the firewall).
- **MagicDNS suffix: `tail.p5t.fr`.** Headscale refuses a suffix equal to the server's domain, and
  a suffix that the server's domain sits under (so `p5t.fr` is refused). `tail.p5t.fr` is a
  sibling of `network.p5t.fr`, so it is accepted. The next Headscale release needs a public domain
  that you control for HTTPS certificates ("HTTPS status"); `tail.p5t.fr` is ready for that. Do not
  create public DNS records under `tail.p5t.fr`.
- **Local DNS is kept** (`override_local_dns: false`). Only names under `tail.p5t.fr` go to
  MagicDNS. The work Mac keeps its company DNS. Proton VPN keeps its DNS.
- **Access policy: one grant.** User `owner` may open TCP 4680 (Calin's default port) on both
  Calin machines. Nothing else is allowed. So the two Calin machines cannot reach each other,
  and they cannot open a connection to your phone or laptop. The policy file holds tests that
  prove this each time it is checked.
- **Key expiry: 180 days for personal devices.** Tagged nodes never expire. A phone must log in
  again after 180 days.
- **A web interface: Headplane**, at `https://network.p5t.fr/admin` (README, steps 3 and 9). You manage
  devices, keys and access rules there. The command line stays available. Three limits keep it
  safe on a public address:
  - It has no access to the Docker socket and reads Headscale's configuration read-only. So it
    shows the network settings (DNS, MagicDNS) but cannot change them: you change `config.yaml`.
  - A password asked by the reverse proxy comes before Headplane's own sign-in page.
  - You sign in with a Headscale API key that expires after 90 days.
- **Access rules live in the database** (`policy.mode: database`), so that the interface can
  change them. `policy.hujson` is the starting policy, loaded once (README, step 8). After that, the
  database is the truth, not the file.

Sources: [config-example.yaml at v0.29.8](https://github.com/juanfont/headscale/blob/v0.29.8/config-example.yaml),
the `isSafeServerURL` check in
[hscontrol/types/config.go at v0.29.8](https://github.com/juanfont/headscale/blob/v0.29.8/hscontrol/types/config.go),
[Headscale requirements and ports](https://headscale.net/stable/setup/requirements/).

## What the reverse proxy must do

The Tailscale client opens its control connection with an HTTP **POST** that asks to upgrade the
connection, with the header `Upgrade: tailscale-control-protocol`. The proxy must pass this
upgrade. Some proxies do not (Cloudflare, for example).

Dokploy's Traefik forwards requests with Go's standard reverse proxy. That proxy passes any
`Upgrade` value, for any method. This was checked in the source code of
[Traefik](https://github.com/traefik/traefik/blob/master/pkg/proxy/httputil/proxy.go) and
[Go](https://github.com/golang/go/blob/master/src/net/http/httputil/reverseproxy.go).
**NOT VERIFIED** on a live Dokploy: the first device registration (README, step 7) is the test. If it
hangs, read "Troubleshooting".

Other rules from the Headscale docs:

- Serve Headscale with HTTPS on port 443. The Tailscale client assumes 443 in some cases.
- Do not put Cloudflare's proxy in front (README, "Before you start").
- gRPC remote control does not pass through the proxy. This setup does not use it.

Sources: [Headscale reverse proxy](https://headscale.net/stable/ref/integration/reverse-proxy/),
[Headscale requirements](https://headscale.net/stable/setup/requirements/).

## The web interface and the access policy

- **Two locks.** Traefik asks for a password, then Headplane asks for a Headscale API key. The
  password matters because no limit on sign-in attempts was found in Headplane (**NOT
  VERIFIED**: its source was only searched for the words "rate limit").
- **Sessions.** A session lasts as long as the API key. To close every session at once, expire
  the key: `hs apikeys list`, then `hs apikeys expire --prefix <PREFIX>`.
- **What you can do there**: list, rename, tag, expire and remove devices; create and revoke
  pre-auth keys; create and remove users; change the access rules. The DNS settings are shown
  read-only. **NOT VERIFIED**: in the test run the pages loaded, but nothing was clicked.
- **The tests guard every save.** Headscale runs the tests of the policy on each save, from the
  interface or from `hs policy set`, and refuses a policy with a failing test.
- **Comments.** The visual editor of the access rules removes the comments of the policy. The
  file editor keeps them.
- **Change the policy from the file instead**: edit the File Mount `policy.hujson` in Dokploy,
  redeploy, run `hs policy check -f /etc/headscale/policy.hujson` (it must print `Policy is
  valid`), then `hs policy set -f /etc/headscale/policy.hujson`.
- **Keep the file in line.** After a change in the interface, `policy.hujson` in git is out of
  date. Save the output of `hs policy get` as `policy.hujson`.
- **Tags.** Headscale refuses `hs nodes tag` for a tag that the loaded policy does not name. So
  before the policy is loaded, a device gets its tag only from a tagged pre-auth key.
- **The Mac.** Do not install the Standalone and App Store apps of Tailscale on the same Mac. The
  Mac must stay awake and connected for its Calin to answer. **NOT VERIFIED**: whether the
  Standalone app keeps the Mac in the tailnet when no user is logged in. Check it by locking the
  session, then running `nc -vz -w 3 calin-pro.tail.p5t.fr 4680` from your laptop.

Sources: [Headplane Docker install](https://github.com/tale/headplane/blob/v0.8.2/docs/install/docker.md),
[Headplane access control](https://github.com/tale/headplane/blob/v0.8.2/docs/features/acls.md),
[Traefik BasicAuth](https://doc.traefik.io/traefik/middlewares/http/basicauth/),
[Dokploy Compose domains](https://docs.dokploy.com/docs/core/docker-compose/domains),
[Tailscale: custom control server](https://tailscale.com/docs/how-to/set-up-custom-control-server),
[Tailscale macOS variants](https://tailscale.com/kb/1065/macos-variants).

## Prove the policy on the devices

`tailscale ping` ignores the policy, so it proves nothing here. Use a TCP test. These commands use
`nc` (netcat). On a phone, use the browser instead.

| From | Command | Expected |
| --- | --- | --- |
| laptop | `nc -vz -w 3 calin-perso.tail.p5t.fr 4680` | connects, or "connection refused" while Calin does not listen on the tailnet yet |
| laptop | `nc -vz -w 3 calin-perso.tail.p5t.fr 22` | times out |
| Linux Calin | `nc -vz -w 3 calin-pro.tail.p5t.fr 4680` | fails (no name, or times out) |
| Linux Calin | `nc -vz -w 3 <laptop name>.tail.p5t.fr 22` | times out |
| work Mac | `nc -vz -w 3 calin-perso.tail.p5t.fr 4680` | fails (no name, or times out) |

**NOT VERIFIED**: that a blocked port times out and is not refused. A refusal would come from the
target machine, which means the packet got through. If a "blocked" line answers "refused", the
policy is not applied: check 6.2.

`tailscale status` on a Calin machine lists the phone and the laptop: when traffic may flow one
way, both ends see each other. That is normal. **NOT VERIFIED**: that the two Calin machines do
not list each other (no traffic is allowed in either direction).

Sources: [Headscale FAQ: why two nodes see each other](https://headscale.net/stable/about/faq/).

## Names and addresses

Each device has:

- a **MagicDNS name**: its node name plus `.tail.p5t.fr`, for example `calin-perso.tail.p5t.fr`.
  The node name comes from `--hostname` or the device name. Headscale cleans it to a valid DNS
  name.
- an **IPv4 address** in `100.64.0.0/10` (the first device gets `100.64.0.1`), and an **IPv6
  address** in `fd7a:115c:a1e0::/48`. Headscale gives them in order of registration. They stay
  with the node until you delete it.

See both with `hs nodes list` on the server, or `tailscale status` on a device. To rename a node:
`hs nodes rename -i <ID> <new-name>`.

Calin's address in a browser, today: `http://calin-perso.tail.p5t.fr:4680` and
`http://calin-pro.tail.p5t.fr:4680`, with Calin in private network mode (README, step 10).

Sources: [config-example.yaml at v0.29.8, `dns` and `prefixes`](https://github.com/juanfont/headscale/blob/v0.29.8/config-example.yaml),
[Headscale CHANGELOG, hostname sanitising](https://github.com/juanfont/headscale/blob/v0.29.8/CHANGELOG.md).

## Is it encrypted?

Yes. All traffic between devices is encrypted by WireGuard, also when a DERP relay carries it.
Plain HTTP to `http://calin-pro.tail.p5t.fr:4680` is therefore encrypted on the wire.

## HTTPS status

**Today, with Headscale v0.29.8 (latest release): no HTTPS certificates for devices.**

- `tailscale serve` (HTTPS) is not supported: the Headscale feature list leaves it unchecked.
- `tailscale cert` does not work: the client asks the server to publish a DNS challenge, and
  v0.29.8 answers that request with "not implemented" (`/set-dns` in `hscontrol/noise.go`).

**In the next release, 0.30.0 (not released on 2026-12-05):** the CHANGELOG on `main` says
`tailscale cert` and HTTPS with `tailscale serve` work. Headscale publishes the ACME DNS-01
challenge through a built-in DNS provider (`acmedns`, `cloudflare`, `gigahost`,
`googleclouddns`, `hetzner`, `powerdns` or `rfc2136`). `dns.base_domain` must be a public domain
that you control: `tail.p5t.fr` is chosen for that.

What works today: plain HTTP inside the WireGuard tunnel. The browser shows "Not secure", even
though the traffic is encrypted. Browsers keep some features for secure (HTTPS) pages only:
service workers, the Push API and notifications. So a Calin page opened over
`http://calin-pro.tail.p5t.fr:4680` cannot use Web Push or install as an app.

What to change after 0.30.0 is released:

1. Upgrade Headscale ("Upgrades, backups and devices") and read the 0.30.0 release notes.
2. Check that your DNS host for `p5t.fr` is one of the supported providers. Configure it in
   Headscale as the 0.30 docs say. This guide does not name the keys: they are not released yet.
3. On each Calin machine, use `tailscale cert` or `tailscale serve`, then open
   `https://calin-pro.tail.p5t.fr`.
4. Change the port in `policy.hujson` (4680 to 443, if Calin is then served on 443).

Sources: [Headscale features](https://headscale.net/stable/about/features/),
[hscontrol/noise.go at v0.29.8](https://github.com/juanfont/headscale/blob/v0.29.8/hscontrol/noise.go),
[Headscale CHANGELOG on main, "TLS certificates for nodes"](https://github.com/juanfont/headscale/blob/main/CHANGELOG.md),
[MDN: features restricted to secure contexts](https://developer.mozilla.org/en-US/docs/Web/Security/Secure_Contexts/features_restricted_to_secure_contexts).

## Proton VPN and Tailscale

Two VPNs on one device can clash. Three facts decide what works:

- iOS and Android run **one VPN at a time**. Tailscale and Proton VPN cannot both be on.
- Tailscale uses `100.64.0.0/10`. A VPN that uses the same range conflicts with it.
  **NOT VERIFIED**: which internal range Proton VPN uses. Check on a computer with Proton
  connected: `ip addr` (Linux) or `ifconfig` (macOS), and look for a `100.` address.
- A VPN kill switch blocks traffic that does not go through that VPN. It can block Tailscale.

| Platform | What happens | What to do |
| --- | --- | --- |
| Android | One VPN at a time. Proton's kill switch on Android is Android's **Always-on VPN** with **Block connections without VPN**. A community report says Tailscale then cannot connect (**NOT VERIFIED**). | Turn Proton off, turn Tailscale on to use Calin, then switch back. If the switch fails, turn off "Always-on VPN" for Proton. |
| iPhone | One VPN at a time. | Switch between the two apps, as on Android. |
| macOS (work Mac) | Both apps can be installed. Proton's kill switch on macOS blocks devices on the local network. Proton's split tunnelling on macOS is experimental and only excludes apps, not IP ranges. | Leave Proton's kill switch off on a Mac that must stay reachable for Calin. **NOT VERIFIED**: that Tailscale works with Proton connected; test with section 6.3 while Proton is on. |
| Linux | Both can run. A community write-up runs them side by side by keeping Tailscale's routing rules ahead of Proton's. Proton's Linux app split tunnelling excludes apps only. | **NOT VERIFIED**: whether Proton's Linux app and kill switch let Tailscale through. Test with section 6.3 while Proton is on. If it fails, leave the kill switch off on this machine, or do not run Proton on the Calin server. |

The Tailscale documentation also says: the split-tunnel workaround does not work on a device that
uses an exit node. This setup uses no exit node.

Sources: [Tailscale: other VPNs](https://tailscale.com/docs/reference/faq/other-vpns),
[Proton VPN: kill switch](https://protonvpn.com/support/what-is-kill-switch),
[Proton VPN: split tunnelling](https://protonvpn.com/support/protonvpn-split-tunneling),
[Tailscale and Proton VPN side by side on Linux (community write-up)](https://dev.to/frdmp/using-tailscale-and-protonvpn-side-by-side-on-linux-i3j).

## Upgrades, backups and devices

### Upgrade

Headscale must go up **one minor version at a time** (0.29 to 0.30 to 0.31), on the latest patch
of each. To upgrade:

1. Read the release notes on <https://github.com/juanfont/headscale/releases>.
2. Back up (below).
3. Get the new digest. With `skopeo`:
   `skopeo inspect --format '{{.Digest}}' docker://docker.io/headscale/headscale:vX.Y.Z`.
4. In Dokploy, change the tag and the digest in the compose file. Compare `config.yaml` with the
   new version's `config-example.yaml`. Deploy.

The 0.30.0 release (not yet out) changes the command line. Its CHANGELOG says, among others:
`headscale health` becomes `headscale debug health` (change the `healthcheck` in `compose.yml`),
`headscale configtest` becomes `headscale check config`, and `headscale nodes tag -i 13 -t …`
becomes `headscale nodes tags set 13 …`. The commands in this guide are for 0.29.

Upgrade Headplane on its own, not in the same deploy as Headscale. Read its release notes on
<https://github.com/tale/headplane/releases>: they say which Headscale versions it supports.
Before a Headscale upgrade, check that a Headplane release supports the new version. Get the
digest with `skopeo inspect --format '{{.Digest}}' docker://ghcr.io/tale/headplane:X.Y.Z`.
Compare `headplane.yaml` with the new version's `config.example.yaml`.

Sources: [Headscale upgrade](https://headscale.net/stable/setup/upgrade/),
[Headscale CHANGELOG on main](https://github.com/juanfont/headscale/blob/main/CHANGELOG.md).

### Back up

What to keep:

| What | Where | Why |
| --- | --- | --- |
| `db.sqlite` (and `db.sqlite-wal`, `db.sqlite-shm`) | volume `headscale-data` | users, devices, keys, addresses |
| `noise_private.key` | volume `headscale-data` | the server's identity. If you lose it, every device must log in again. |
| the access policy | inside `db.sqlite` | the rules that are live. `policy.hujson` is only the starting policy. |
| `config.yaml`, `policy.hujson`, `headplane.yaml` | Dokploy file mounts, and this folder in git | the configuration |

The volume `headplane-data` and the cookie secret need no backup. If you lose them, create a new
secret and sign in again with the API key.

In Dokploy, open **Volume Backups** and create one for service `headscale`, volume
`headscale-data`, with an S3 destination. Turn on **Turn off Container**: SQLite files copied
while the server writes can be damaged. Headscale's own guide also says to stop it before a
backup. The volume backup holds the private key: protect the S3 bucket.

Sources: [Dokploy volume backups](https://docs.dokploy.com/docs/core/volume-backups),
[Headscale backup](https://headscale.net/stable/setup/upgrade/#backup).

### Key expiry

- Personal devices expire 180 days after they log in (`node.expiry` in `config.yaml`). The app
  then asks you to log in again: approve it with `hs auth register` as in the README, step 7.
- To force one device to log in again now: `hs nodes expire -i <ID>`.
- To make one device never expire: `hs nodes expire -i <ID> --disable`.
- Tagged devices never expire.

### Remove a lost or stolen device

```sh
hs nodes list
hs nodes delete -i <ID>
```

Headscale forgets the node and its keys. Also cancel any unused pre-auth key
(`hs preauthkeys expire -i <ID>`). **NOT VERIFIED**: how fast the other devices drop it. Check with
`tailscale status` on your laptop.

Sources: `headscale nodes --help` and `headscale preauthkeys --help` in v0.29.8,
[config-example.yaml at v0.29.8, `node.expiry`](https://github.com/juanfont/headscale/blob/v0.29.8/config-example.yaml).

## Troubleshooting

**A device cannot register, or `tailscale up` hangs.**

- `curl https://network.p5t.fr/health` must answer. If not: check the DNS record, the Dokploy
  domain (port 8080, HTTPS on) and the service logs.
- Check that Cloudflare's proxy is off (README, "Before you start").
- Check that the Dokploy domain of `headscale` (path `/`) has no middleware. Only the `/admin`
  domain has one. The proxy must pass the POST upgrade
  `tailscale-control-protocol` ("What the reverse proxy must do"). The Headscale log then shows the request; if
  nothing reaches Headscale, the proxy drops it.
- Check the client version: v1.80.0 or newer.
- Check that the pre-auth key is not used or expired: `hs preauthkeys list`.
- A tagged key with a tag missing from `tagOwners` fails. **NOT VERIFIED**: the exact message.

**Devices connect but only through a relay (slow).**

- Run `tailscale netcheck` on both devices. If it reports no UDP, a firewall blocks UDP, and only
  the relay works.
- `tailscale status` shows how each peer is reached. **NOT VERIFIED**: the exact wording for
  "direct" and "relay" in your client version.
- A VPN on the same device ("Proton VPN and Tailscale") or a strict company network can force the relay. It still
  works, only slower.

**MagicDNS names do not resolve.**

- MagicDNS needs `--accept-dns` on the client. It is on by default; check you did not turn it off.
- Test from the device: `tailscale status` must list the peer. A device only resolves the names
  of peers it knows. Between the two Calin machines, a missing name is expected ("Prove the policy on the devices").
- On Linux, Tailscale works with the system DNS manager, or rewrites `/etc/resolv.conf`. See
  [Tailscale: DNS and resolv.conf](https://tailscale.com/docs/reference/faq/dns-resolv-conf).
- Use the 100.x address as a fallback to tell a DNS problem from a network problem.

**Headscale does not start after a change.** Read the service logs: Headscale names the bad key.
Run the config check in a throwaway container as in "How these files were checked".

## How these files were checked

On 2026-12-05, with rootless Podman (Docker was not available), on the pinned image:

- `headscale configtest` with `config.yaml` and `policy.hujson`: exit 0.
- `headscale serve` in a container with no published port: it started,
  `headscale health` returned 0.
- With user `owner`, one personal node and two nodes tagged `tag:calin-perso` and
  `tag:calin-pro` (made with `headscale debug create-node` and `headscale auth register`):
  `headscale policy check` printed `Policy is valid`.
- A broken copy of the policy (`tag:calin-perso` added to the grant) failed the check with
  `tag:calin-perso -> tag:calin-pro:4680: expected DENIED, got ALLOWED`. The same copy, loaded with
  SIGHUP, was refused with an `ERR` log line.
- `headscale preauthkeys create --tags tag:calin-perso` (no user) and `--user 1` both worked.
- The digest was read from Docker Hub and ghcr.io with `skopeo inspect`.

On 2026-12-06, after Headplane and the database policy mode were added, with rootless Podman on
both pinned images and the files of this folder:

- Headscale started with `policy.mode: database`. Headplane started with a read-only root file
  system, logged `Connected to Headscale 0.29.8`, and served its sign-in page at `/admin/login`.
- A sign-in with a key from `headscale apikeys create --expiration 90d` was accepted. The pages
  Machines, Users, Access Control and Settings then answered with HTTP 200, and the Machines page
  named the test devices. A wrong key was not accepted.
- Three real Tailscale clients (image `tailscale/tailscale:stable`) registered with pre-auth
  keys while no policy was loaded: two with tagged keys, one with a key of user `owner`.
- `headscale policy set -f /etc/headscale/policy.hujson` was refused before these devices
  existed, and printed `Policy updated.` after. `headscale nodes tag` was refused while no policy
  was loaded.
- The digest of Headplane was read from the ghcr.io registry. Its index lists linux/amd64 and
  linux/arm64.

Not checked: a deploy on Dokploy, the `/admin` route and the password through Traefik, the
buttons of the web interface, traffic between devices (a test between the client containers
gave no result either way), and Proton VPN.
