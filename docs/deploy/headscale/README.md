# Headscale: a private network for Calin

This folder sets up a private network that joins the two Calin machines and your own devices. You
can then open each Calin from anywhere, phone included, without exposing Calin to the internet.

You run one Headscale server on your Dokploy host, at `https://network.p5t.fr`. Each device runs
the normal Tailscale app, pointed at that server.

| File | What it is |
| --- | --- |
| `compose.yml` | The Docker Compose services for Dokploy: Headscale v0.29.8 and its web interface, Headplane 0.8.2, both pinned by digest. |
| `config.yaml` | The Headscale configuration. Each choice is explained in a comment. |
| `policy.hujson` | Who may talk to whom (the starting access policy), with tests that prove it. |
| `headplane.yaml` | The Headplane configuration. It holds no secret. |
| `README.md` | This guide. |

Everything here was checked against Headscale v0.29.8 (released 2026-11-26), its docs and its
source. Items marked **NOT VERIFIED** could not be checked without the real server or devices.
Each one says how to check it.

The result:

| Device | Kind | Name on the network | Can open |
| --- | --- | --- | --- |
| Linux box (personal Calin) | tagged `tag:calin-perso` | `calin-perso.tail.p5t.fr` | nothing |
| Work Mac (work Calin) | tagged `tag:calin-pro` | `calin-pro.tail.p5t.fr` | nothing |
| Your phone, your laptop | personal, user `owner` | their device name + `.tail.p5t.fr` | both Calin machines, TCP port 4680 only |

## 1. Words to know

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

## 2. The choices made, and why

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
  that you control for HTTPS certificates (section 9); `tail.p5t.fr` is ready for that. Do not
  create public DNS records under `tail.p5t.fr`.
- **Local DNS is kept** (`override_local_dns: false`). Only names under `tail.p5t.fr` go to
  MagicDNS. The work Mac keeps its company DNS. Proton VPN keeps its DNS.
- **Access policy: one grant.** User `owner` may open TCP 4680 (Calin's default port) on both
  Calin machines. Nothing else is allowed. So the two Calin machines cannot reach each other,
  and they cannot open a connection to your phone or laptop. The policy file holds tests that
  prove this each time it is checked.
- **Key expiry: 180 days for personal devices.** Tagged nodes never expire. A phone must log in
  again after 180 days.
- **A web interface: Headplane**, at `https://network.p5t.fr/admin` (section 3.9). You manage
  devices, keys and access rules there. The command line stays available. Three limits keep it
  safe on a public address:
  - It has no access to the Docker socket and reads Headscale's configuration read-only. So it
    shows the network settings (DNS, MagicDNS) but cannot change them: you change `config.yaml`.
  - A password asked by the reverse proxy comes before Headplane's own sign-in page.
  - You sign in with a Headscale API key that expires after 90 days.
- **Access rules live in the database** (`policy.mode: database`), so that the interface can
  change them. `policy.hujson` is the starting policy, loaded once (section 6.2). After that, the
  database is the truth, not the file.

Sources: [config-example.yaml at v0.29.8](https://github.com/juanfont/headscale/blob/v0.29.8/config-example.yaml),
the `isSafeServerURL` check in
[hscontrol/types/config.go at v0.29.8](https://github.com/juanfont/headscale/blob/v0.29.8/hscontrol/types/config.go),
[Headscale requirements and ports](https://headscale.net/stable/setup/requirements/).

## 3. Deploy on Dokploy

### 3.1 DNS record

At your DNS provider for `p5t.fr`, create:

| Type | Name | Value |
| --- | --- | --- |
| `A` | `network` | the public IPv4 of the Dokploy server |
| `AAAA` | `network` | the public IPv6 of the server, if it has one |

If `p5t.fr` is on Cloudflare, set these records to **DNS only** (grey cloud). Headscale does not
work behind the Cloudflare proxy or a Cloudflare Tunnel: they do not pass the WebSocket POST that
the Tailscale protocol needs.

Sources: [Dokploy domains](https://docs.dokploy.com/docs/core/domains),
[Headscale reverse proxy, Cloudflare](https://headscale.net/stable/ref/integration/reverse-proxy/#cloudflare).

### 3.2 Server firewall

| Port | Open to the internet? | Why |
| --- | --- | --- |
| TCP 443 | yes | HTTPS for the Tailscale clients, through Traefik. Dokploy already uses it. |
| TCP 80 | yes | Let's Encrypt and the redirect to HTTPS. Dokploy already uses it. |
| UDP 3478 | no | Only for the embedded DERP server, which is off. |
| TCP 8080, 9090, 50443 | no | Headscale's internal ports. `compose.yml` publishes none of them. |

Sources: [Headscale ports in use](https://headscale.net/stable/setup/requirements/#ports-in-use).

### 3.3 Create the service

These labels come from the Dokploy interface source (Dokploy v0.31). Your version can differ a
little.

1. In Dokploy, open a project (or create one). Click **Create Service**, then **Compose**.
2. **Name**: `headscale`. **Compose Type**: **Docker Compose** (not Stack). Click **Create**.
3. Open the service. In the **General** tab, choose the **Raw** provider. Paste the content of
   `compose.yml`. Save. Do not deploy yet.

Sources: [Dokploy Docker Compose](https://docs.dokploy.com/docs/core/docker-compose),
[Dokploy source: add-compose.tsx](https://github.com/Dokploy/dokploy/blob/canary/apps/dokploy/src/components/dashboard/project/add-compose.tsx).

### 3.4 Add the four configuration files

Open **Advanced**, then **Mounts**. Add four mounts of type **File Mount**:

| File Path | Content |
| --- | --- |
| `config.yaml` | paste `config.yaml` from this folder |
| `policy.hujson` | paste `policy.hujson` from this folder |
| `headplane.yaml` | paste `headplane.yaml` from this folder |
| `headplane-cookie-secret` | one line of exactly 32 characters, with no space. Make it with `openssl rand -hex 16`. |

The cookie secret signs the sessions of the web interface. It is a secret: keep it out of git.
**NOT VERIFIED**: that a line break added by Dokploy at the end of the file is accepted. If
Headplane's log complains about the secret's length, remove the line break.

Dokploy stores file mounts in the service's `files` folder. `compose.yml` mounts them from
`../files/`. They survive redeploys.

Sources: [Dokploy volumes and mounts](https://docs.dokploy.com/docs/core/troubleshooting/volumes-mounts),
[Dokploy source: add-volumes.tsx](https://github.com/Dokploy/dokploy/blob/canary/apps/dokploy/src/components/dashboard/application/advanced/volumes/add-volumes.tsx).

### 3.5 Add the two domains

Open the **Domains** tab and click **Add Domain**, twice:

| Field | Headscale | Web interface |
| --- | --- | --- |
| Service Name | `headscale` | `headplane` |
| Host | `network.p5t.fr` | `network.p5t.fr` |
| Path | `/` | `/admin` |
| Container Port | `8080` | `3000` |
| HTTPS | on | on |
| Certificate Provider | Let's Encrypt | Let's Encrypt |
| Middlewares | empty | `headplane-auth@file` (section 3.9) |

Leave **Custom Entrypoint**, **Strip Path** and **Internal Path** empty for both. Dokploy then
adds the Traefik labels, the `dokploy-network` and the redirect from HTTP to HTTPS when it
deploys. Use **Preview Compose** to see them.

Traefik sends a request to the route with the longest rule, so `/admin` goes to Headplane and
everything else to Headscale. Dokploy's source builds the second rule as
`Host(...) && PathPrefix(/admin)`. **NOT VERIFIED** on a live Dokploy: section 3.9 gives the
test.

Sources: [Dokploy Compose domains](https://docs.dokploy.com/docs/core/docker-compose/domains),
[Dokploy domains](https://docs.dokploy.com/docs/core/domains),
[Dokploy source: handle-domain.tsx](https://github.com/Dokploy/dokploy/blob/canary/apps/dokploy/src/components/dashboard/application/domains/handle-domain.tsx),
[Dokploy source: createDomainLabels](https://github.com/Dokploy/dokploy/blob/canary/packages/server/src/utils/docker/domain.ts),
[Traefik: rule priority](https://doc.traefik.io/traefik/routing/routers/#priority).

### 3.6 Deploy and check

Create the password of section 3.9 first: a route that names a middleware that does not exist
does not work.

1. Click **Deploy**.
2. Open the logs of `headscale`. You must see `listening and serving HTTP on: 0.0.0.0:8080`. The
   warning `listening without TLS but ServerURL does not start with http://` is expected:
   Traefik does TLS.
3. Open the logs of `headplane`. You must see `Connected to Headscale 0.29.8` and
   `Listening on http://0.0.0.0:3000`. The warning that the Headscale configuration file `is not
   writable` is expected: it is mounted read-only on purpose.
4. From any computer: `curl https://network.p5t.fr/health`. It must answer with HTTP 200.

### 3.7 What the reverse proxy must do

The Tailscale client opens its control connection with an HTTP **POST** that asks to upgrade the
connection, with the header `Upgrade: tailscale-control-protocol`. The proxy must pass this
upgrade. Some proxies do not (Cloudflare, for example).

Dokploy's Traefik forwards requests with Go's standard reverse proxy. That proxy passes any
`Upgrade` value, for any method. This was checked in the source code of
[Traefik](https://github.com/traefik/traefik/blob/master/pkg/proxy/httputil/proxy.go) and
[Go](https://github.com/golang/go/blob/master/src/net/http/httputil/reverseproxy.go).
**NOT VERIFIED** on a live Dokploy: the first device registration (section 5) is the test. If it
hangs, read section 13.

Other rules from the Headscale docs:

- Serve Headscale with HTTPS on port 443. The Tailscale client assumes 443 in some cases.
- Do not put Cloudflare's proxy in front (section 3.1).
- gRPC remote control does not pass through the proxy. This setup does not use it.

Sources: [Headscale reverse proxy](https://headscale.net/stable/ref/integration/reverse-proxy/),
[Headscale requirements](https://headscale.net/stable/setup/requirements/).

### 3.8 Run Headscale commands

You manage Headscale with the `headscale` command inside the container. Open an SSH session on
the Dokploy server, then:

```sh
# Find the container. Dokploy chooses its name.
docker ps --filter label=com.docker.compose.service=headscale --format '{{.Names}}'

# Make a short alias for this session. Replace <CONTAINER> with the name above.
alias hs='docker exec -it <CONTAINER> headscale'

hs users list
```

If another Compose service on the server is also called `headscale`, the filter shows two names.
Pick the one of this service.

Sources: [Headscale getting started, "Container" tabs](https://headscale.net/stable/usage/getting-started/).

### 3.9 The web interface (Headplane)

The interface is at `https://network.p5t.fr/admin`. Two locks protect it: a password asked by
Traefik, then a Headscale API key asked by Headplane. The password matters because no limit on
sign-in attempts was found in Headplane (**NOT VERIFIED**: its source was only searched for the
words "rate limit").

**1. Create the password (once).** On any computer, make a password line for the name `owner`.
The command asks for the password and prints `owner:$2y$...`:

```sh
htpasswd -nB owner            # from the package apache2-utils or httpd-tools
```

In Dokploy, open **Traefik File System** (side menu). Open `dynamic/middlewares.yml` and add
`headplane-auth` under the existing `middlewares:` key. Keep what is already there.

```yaml
http:
  middlewares:
    headplane-auth:
      basicAuth:
        removeHeader: true
        users:
          - "owner:$2y$05$REPLACE-WITH-YOUR-LINE"
```

Save. Traefik reads the file again by itself. The line holds a hash of the password, not the
password. Still, keep it out of git. **NOT VERIFIED**: the exact name and place of this file in
your Dokploy version. The name to put in the domain is `<name>@file`.

**2. Create an API key.** It is the second secret. It expires after 90 days; create a new one
the same way then.

```sh
hs apikeys create --expiration 90d
```

**3. Sign in.** Open `https://network.p5t.fr/admin`. The browser asks for the name `owner` and
the password. Then Headplane asks for the API key. The session lasts as long as the key.

This is also the test of the route: if you get a Headscale "not found" page, the `/admin`
domain is missing or wrong (section 3.5). If the browser does not ask for a password, the
middleware is not applied: do not use the interface until it is.

To close every session at once, expire the key: `hs apikeys list`, then
`hs apikeys expire --prefix <PREFIX>`.

| You can | Where |
| --- | --- |
| List, rename, tag, expire, remove a device | **Machines** |
| Create and revoke pre-auth keys, approve a device that shows a command | **Machines**, **Settings** |
| Create and remove users | **Users** |
| Change the access rules, with a visual editor or the file editor | **Access Control** |
| See the DNS settings (read-only) | **DNS** |

**NOT VERIFIED**: the page names above come from Headplane's docs. In the test run, the pages
Machines, Users, Access Control and Settings loaded after sign-in with the API key, and the
Machines page listed the test devices; nothing was clicked.

The visual editor of the access rules removes the comments of the policy. The file editor keeps
them. Each save runs the tests of the policy (section 6.2): a change that breaks a test is
refused.

Sources: [Headplane Docker install](https://github.com/tale/headplane/blob/v0.8.2/docs/install/docker.md),
[Headplane access control](https://github.com/tale/headplane/blob/v0.8.2/docs/features/acls.md),
[Traefik BasicAuth](https://doc.traefik.io/traefik/middlewares/http/basicauth/),
`headscale apikeys --help` in v0.29.8.

## 4. Create the user and the keys

```sh
hs users create owner
hs users list                # note the ID of owner, usually 1
```

The name `owner` is used in `policy.hujson` as `owner@`. If you choose another name, change it
there too.

Create one key per device. Each key works once and expires after one hour, unless you change
`--expiration`.

```sh
# Personal devices (phone, laptop): a key of user owner. Replace 1 with owner's ID.
hs preauthkeys create --user 1 --expiration 1h

# The Linux Calin machine: a tagged key. The device joins as tag:calin-perso.
hs preauthkeys create --tags tag:calin-perso --expiration 1h

# The work Mac: a tagged key. The device joins as tag:calin-pro.
hs preauthkeys create --tags tag:calin-pro --expiration 1h
```

A tagged key needs no user. The node belongs to the special user `tagged-devices`.

A key is a secret. Do not paste it into a chat, a ticket or a commit. To cancel an unused key:
`hs preauthkeys list`, then `hs preauthkeys expire -i <ID>`.

Sources: [Headscale registration with a pre-auth key](https://headscale.net/stable/ref/registration/#pre-authenticated-key);
the commands were run against v0.29.8 (section 14).

## 5. Register the devices

Tailscale clients must be version **v1.80.0 or newer** for Headscale v0.29.8.

Two ways to join:

- **With a pre-auth key** (section 4). Use it for the two Calin machines, so that they join
  tagged.
- **With a browser step.** The app opens a page on `network.p5t.fr` that shows a command such as
  `headscale auth register --user <USER> --auth-id <AUTH_ID>`. Run it as
  `hs auth register --user owner --auth-id <AUTH_ID>`. Use it for the phone, which has no
  convenient place to paste a long key.

Sources: [Headscale registration methods](https://headscale.net/stable/ref/registration/),
[Headscale v0.29.8 release notes](https://github.com/juanfont/headscale/releases/tag/v0.29.8).

### 5.1 The Linux machine (personal Calin)

1. Install Tailscale from <https://tailscale.com/download/linux>.
2. Join with the `tag:calin-perso` key:

   ```sh
   sudo tailscale up --login-server=https://network.p5t.fr --hostname=calin-perso --auth-key=<KEY>
   ```

   The key stays in your shell history. To avoid that, put it in a file readable only by root and
   use `--auth-key=file:/path/to/key`, then delete the file.

Sources: [Tailscale: custom control server, Linux](https://tailscale.com/docs/how-to/set-up-custom-control-server),
[Tailscale CLI](https://tailscale.com/kb/1080/cli), the flag list in
[tailscale/cmd/tailscale/cli/up.go](https://github.com/tailscale/tailscale/blob/main/cmd/tailscale/cli/up.go).

### 5.2 The work Mac (work Calin)

Tailscale has three macOS clients: the **Standalone** app (Tailscale recommends it), the
**App Store** app, and the command-line `tailscaled`. All three can use a custom control server.
Do not install the Standalone and App Store apps on the same Mac.

1. Check first that your employer allows a VPN client on the work Mac.
2. Install the Standalone app from <https://pkgs.tailscale.com/stable/Tailscale-latest-macos.pkg>.
3. Install its command-line tool: open Tailscale **Settings**, find the CLI integration, click
   **Show me how**, then **Install Now** (macOS 13 or newer).
4. Join with the `tag:calin-pro` key:

   ```sh
   tailscale up --login-server=https://network.p5t.fr --hostname=calin-pro --auth-key=<KEY>
   ```

You can also add the server in the app (**Settings**, **Accounts**, the arrow at the bottom left,
then the URL and **Add account**). Tailscale says this only works when another tailnet is already
signed in, so use the command line for the first one.

The Mac must stay awake and connected for its Calin to answer. **NOT VERIFIED**: whether the
Standalone app keeps the Mac in the tailnet when no user is logged in. Check it by locking the
session, then running `nc -vz -w 3 calin-pro.tail.p5t.fr 4680` from your phone or laptop once
Calin listens on the tailnet. Tailscale says the open source `tailscaled` is for unattended
installs by experienced Mac administrators.

Sources: [Tailscale macOS variants](https://tailscale.com/kb/1065/macos-variants),
[Tailscale: custom control server, macOS](https://tailscale.com/docs/how-to/set-up-custom-control-server),
[Headscale: connect an Apple client](https://headscale.net/stable/usage/connect/apple/),
[Tailscale CLI on macOS](https://tailscale.com/kb/1080/cli).

### 5.3 Android phone

1. Install Tailscale from Google Play or F-Droid.
2. Tap the profile icon at the top right to open **Settings**. Tap **Log in**.
3. Tap the menu at the top right and choose **Use an alternate server**.
4. Enter `https://network.p5t.fr` and tap **Log in**.
5. The browser shows a page with an `auth-id`. On the server run
   `hs auth register --user owner --auth-id <AUTH_ID>`. The phone connects by itself.

To use a pre-auth key instead: after step 4, close the login page, open **Accounts**, the menu
at the top right, **Use an auth key**, and paste the key.

Sources: [Tailscale: custom control server, Android](https://tailscale.com/docs/how-to/set-up-custom-control-server),
[Headscale: connect an Android client](https://headscale.net/stable/usage/connect/android/).

### 5.4 iPhone

1. Install Tailscale from the App Store.
2. Tap the profile icon at the top right to open **Settings**. Tap **Log in**.
3. Tap the menu at the top right and choose **Use a custom coordination server**.
4. Enter `https://network.p5t.fr` and tap **Log in**.
5. Approve the device on the server with `hs auth register --user owner --auth-id <AUTH_ID>`.

The Headscale docs name the menu item **Use custom coordination server**. The name can change
between app versions.

Sources: [Tailscale: custom control server, iOS](https://tailscale.com/docs/how-to/set-up-custom-control-server),
[Headscale: connect an Apple client](https://headscale.net/stable/usage/connect/apple/).

### 5.5 Check the list

```sh
hs nodes list
```

The phone and the laptop show user `owner`. The two Calin machines show user `tagged-devices`,
with their tag in the **Tags** column.

## 6. Tags and the access policy

### 6.1 Tags

The tagged keys put the tags on the Calin machines at registration. This works before any policy
is loaded.

If a Calin machine joined as a personal node, remove it (`hs nodes delete -i <ID>`) and register
it again with a tagged key. Headscale refuses `hs nodes tag` for a tag that the loaded policy
does not name, and no policy is loaded yet. After section 6.2, you can also change tags with
`hs nodes tag -i <ID> -t tag:calin-perso`, or on the **Machines** page of the web interface.

A tagged node belongs to `tagged-devices` and does not expire.

Sources: [Headscale tags](https://headscale.net/stable/ref/tags/).

### 6.2 Load the policy, then change it

Headscale keeps the policy in its database. A new server has none. **Load the starting policy as
soon as one personal device and both Calin machines are registered:**

```sh
hs policy set -f /etc/headscale/policy.hujson      # must print "Policy updated."
hs policy get                                      # shows what is live
```

Do not wait. **NOT VERIFIED**: what devices may do while no policy is loaded. Headscale's policy
page is the reference; assume that every device can reach every port of every other device.

Headscale runs the tests of the policy on each save and refuses a policy with a failing test. The
tests need user `owner`, one personal device, and both Calin machines. Before all of them exist,
`hs policy set` fails with `resolved to no IP addresses`. That is why the devices come first.

To change the policy later, use one of two ways:

- **The web interface**, page **Access Control** (section 3.9).
- **The file**: edit the **File Mount** `policy.hujson` in Dokploy, redeploy so that the
  container sees it, then run `hs policy check -f /etc/headscale/policy.hujson` (it must print
  `Policy is valid`) and `hs policy set -f /etc/headscale/policy.hujson`.

After a change in the web interface, the file in this folder is out of date. To bring it back in
line, save the output of `hs policy get` as `policy.hujson`.

Sources: [Headscale policy](https://headscale.net/stable/ref/policy/), and the run in section 14.

### 6.3 Prove the policy on the devices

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

## 7. Names and addresses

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
`http://calin-pro.tail.p5t.fr:4680`, with Calin in private network mode (section 10).

Sources: [config-example.yaml at v0.29.8, `dns` and `prefixes`](https://github.com/juanfont/headscale/blob/v0.29.8/config-example.yaml),
[Headscale CHANGELOG, hostname sanitising](https://github.com/juanfont/headscale/blob/v0.29.8/CHANGELOG.md).

## 8. Is it encrypted?

Yes. All traffic between devices is encrypted by WireGuard, also when a DERP relay carries it.
Plain HTTP to `http://calin-pro.tail.p5t.fr:4680` is therefore encrypted on the wire.

## 9. HTTPS status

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

1. Upgrade Headscale (section 12) and read the 0.30.0 release notes.
2. Check that your DNS host for `p5t.fr` is one of the supported providers. Configure it in
   Headscale as the 0.30 docs say. This guide does not name the keys: they are not released yet.
3. On each Calin machine, use `tailscale cert` or `tailscale serve`, then open
   `https://calin-pro.tail.p5t.fr`.
4. Change the port in `policy.hujson` (4680 to 443, if Calin is then served on 443).

Sources: [Headscale features](https://headscale.net/stable/about/features/),
[hscontrol/noise.go at v0.29.8](https://github.com/juanfont/headscale/blob/v0.29.8/hscontrol/noise.go),
[Headscale CHANGELOG on main, "TLS certificates for nodes"](https://github.com/juanfont/headscale/blob/main/CHANGELOG.md),
[MDN: features restricted to secure contexts](https://developer.mozilla.org/en-US/docs/Web/Security/Secure_Contexts/features_restricted_to_secure_contexts).

## 10. Calin side

Calin's **private network mode** makes it also listen on the machine's tailnet address. The
setting is `CALIN_PRIVATE_URLS`: the exact origins your phone and laptop type. It needs the
machine's tailnet IPv4 address, because Calin listens on an address, never on a name.

On the Linux machine (personal Calin):

```sh
tailscale ip -4      # say it prints 100.64.0.1
CALIN_PRIVATE_URLS=http://calin-perso.tail.p5t.fr:4680,http://100.64.0.1:4680 calin serve
```

On the work Mac, the same with `calin-pro.tail.p5t.fr` and the Mac's own address.

- Calin keeps `127.0.0.1:4680` and adds `100.64.0.1:4680`. It refuses a LAN, public or `0.0.0.0`
  address at start, and answers only tailnet devices on that address.
- If Tailscale is not up yet when Calin starts, Calin tries the address again every few seconds.
  Settings → Doctor → Network says whether it listens.
- Through these addresses **only a paired browser gets anything**. Pair the first browser on the
  machine itself (`http://127.0.0.1:4680`), then Settings → This browser → Make a pairing link,
  and open or scan it on the phone. The phone never pairs without a code.
- Keep the VPN always on on the phone and the laptop: over plain HTTP, a hostile Wi-Fi could
  answer for `100.x` or for the name while the VPN is off.
- The policy's `tcp:4680` matches this port. The machines are `calin-perso.tail.p5t.fr` and
  `calin-pro.tail.p5t.fr`.

Details and the threat model: `docs/guide.md` (section 9) and
`docs/specs/2026-12-05-private-network.md`. **NOT VERIFIED** on a real tailnet, a real phone or
macOS: see `docs/status.md`.

## 11. Proton VPN and Tailscale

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

## 12. Upgrades, backups and devices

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
  then asks you to log in again: approve it with `hs auth register` as in section 5.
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

## 13. Troubleshooting

**A device cannot register, or `tailscale up` hangs.**

- `curl https://network.p5t.fr/health` must answer. If not: check the DNS record, the Dokploy
  domain (port 8080, HTTPS on) and the service logs.
- Check that Cloudflare's proxy is off (section 3.1).
- Check that the Dokploy domain of `headscale` (path `/`) has no middleware. Only the `/admin`
  domain has one. The proxy must pass the POST upgrade
  `tailscale-control-protocol` (section 3.7). The Headscale log then shows the request; if
  nothing reaches Headscale, the proxy drops it.
- Check the client version: v1.80.0 or newer.
- Check that the pre-auth key is not used or expired: `hs preauthkeys list`.
- A tagged key with a tag missing from `tagOwners` fails. **NOT VERIFIED**: the exact message.

**Devices connect but only through a relay (slow).**

- Run `tailscale netcheck` on both devices. If it reports no UDP, a firewall blocks UDP, and only
  the relay works.
- `tailscale status` shows how each peer is reached. **NOT VERIFIED**: the exact wording for
  "direct" and "relay" in your client version.
- A VPN on the same device (section 11) or a strict company network can force the relay. It still
  works, only slower.

**MagicDNS names do not resolve.**

- MagicDNS needs `--accept-dns` on the client. It is on by default; check you did not turn it off.
- Test from the device: `tailscale status` must list the peer. A device only resolves the names
  of peers it knows. Between the two Calin machines, a missing name is expected (section 6.3).
- On Linux, Tailscale works with the system DNS manager, or rewrites `/etc/resolv.conf`. See
  [Tailscale: DNS and resolv.conf](https://tailscale.com/docs/reference/faq/dns-resolv-conf).
- Use the 100.x address as a fallback to tell a DNS problem from a network problem.

**Headscale does not start after a change.** Read the service logs: Headscale names the bad key.
Run the config check in a throwaway container as in section 14.

## 14. How these files were checked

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
