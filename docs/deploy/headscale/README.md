# Headscale: a private network for Calin

Ten steps to open both Calin machines from your phone and laptop, from anywhere, without exposing
Calin to the internet. You run Headscale and its web interface (Headplane) on your Dokploy
server. Each device runs the normal Tailscale app.

The why, HTTPS, Proton VPN, upgrades, backups and problems are in [`reference.md`](reference.md).

| Device | Name on the network | Can open |
| --- | --- | --- |
| Linux box (personal Calin) | `calin-perso.tail.p5t.fr` | nothing |
| Work Mac (work Calin) | `calin-pro.tail.p5t.fr` | nothing |
| Your phone, your laptop | their device name + `.tail.p5t.fr` | both Calin machines, TCP port 4680 only |

## Before you start

- **DNS**: an `A` record `network.p5t.fr` to the Dokploy server (and `AAAA` if it has IPv6). On
  Cloudflare, set it to **DNS only**: Headscale does not work behind the Cloudflare proxy.
- **Firewall**: TCP 80 and 443 open, as Dokploy already needs. Nothing else.
- **Tailscale clients**: version 1.80.0 or newer.

## 1. Create the service

In Dokploy: **Create Service**, **Compose**, name `headscale`, type **Docker Compose**. In
**General**, choose the **Raw** provider and paste `compose.yml`. Save. Do not deploy yet.

## 2. Add four files

In **Advanced**, **Mounts**, add four mounts of type **File Mount**:

| File Path | Content |
| --- | --- |
| `config.yaml` | paste `config.yaml` |
| `policy.hujson` | paste `policy.hujson` |
| `headplane.yaml` | paste `headplane.yaml` |
| `headplane-cookie-secret` | the output of `openssl rand -hex 16`: 32 characters, one line, no space |

The cookie secret is a secret: keep it out of git.

## 3. Create the password of the web interface

On any computer, run `htpasswd -nB owner` (package `apache2-utils` or `httpd-tools`). It asks for
a password and prints a line `owner:$2y$...`.

In Dokploy, open **Traefik File System**, then `dynamic/middlewares.yml`. Add `headplane-auth`
under the existing `middlewares:` key, and keep what is already there:

```yaml
http:
  middlewares:
    headplane-auth:
      basicAuth:
        removeHeader: true
        users:
          - "owner:$2y$05$REPLACE-WITH-YOUR-LINE"
```

## 4. Add two domains

In the **Domains** tab, click **Add Domain** twice:

| Field | Headscale | Web interface |
| --- | --- | --- |
| Service Name | `headscale` | `headplane` |
| Host | `network.p5t.fr` | `network.p5t.fr` |
| Path | `/` | `/admin` |
| Container Port | `8080` | `3000` |
| HTTPS | on, Let's Encrypt | on, Let's Encrypt |
| Middlewares | empty | `headplane-auth@file` |

Leave the other fields empty.

## 5. Deploy and check

Click **Deploy**. Then check:

| Check | Expected |
| --- | --- |
| Logs of `headscale` | `listening and serving HTTP on: 0.0.0.0:8080` |
| Logs of `headplane` | `Connected to Headscale 0.29.8` |
| `curl https://network.p5t.fr/health` | HTTP 200 |
| `https://network.p5t.fr/admin` in a browser | asks for the name `owner` and the password of step 3 |

If the browser does not ask for the password, stop: the web interface is not protected. Check
steps 3 and 4.

Two warnings in the logs are expected: `listening without TLS` (Traefik does TLS) and the
Headscale configuration file `is not writable` (it is read-only on purpose).

## 6. Create the user and the keys

Open an SSH session on the Dokploy server:

```sh
docker ps --filter label=com.docker.compose.service=headscale --format '{{.Names}}'
alias hs='docker exec -it <CONTAINER> headscale'     # the name printed above

hs users create owner
hs users list                                        # note the ID of owner, usually 1
hs apikeys create --expiration 90d                   # the key to sign in to the web interface

hs preauthkeys create --tags tag:calin-perso --expiration 1h    # for the Linux machine
hs preauthkeys create --tags tag:calin-pro --expiration 1h      # for the work Mac
```

Each device key works once and expires after one hour. All these keys are secrets.

## 7. Register the devices

**Linux machine.** Install Tailscale from <https://tailscale.com/download/linux>, then:

```sh
sudo tailscale up --login-server=https://network.p5t.fr --hostname=calin-perso --auth-key=<KEY>
```

**Work Mac.** Check first that your employer allows a VPN client. Install the Standalone app
from <https://pkgs.tailscale.com/stable/Tailscale-latest-macos.pkg>, and its command-line tool
(Tailscale **Settings**, CLI integration, **Install Now**). Then:

```sh
tailscale up --login-server=https://network.p5t.fr --hostname=calin-pro --auth-key=<KEY>
```

**Phone (Android or iPhone).** Install Tailscale. Open **Settings**, tap **Log in**, open the
menu at the top right, choose **Use an alternate server** (Android) or **Use a custom
coordination server** (iPhone), and enter `https://network.p5t.fr`. The browser shows a page with
an `auth-id`. On the server, run:

```sh
hs auth register --user owner --auth-id <AUTH_ID>
```

**Laptop.** As the Linux machine or the Mac, but without `--hostname` and `--auth-key`: the
command prints a link, and you approve it with `hs auth register` as for the phone.

Check with `hs nodes list`: the phone and the laptop show user `owner`, the two Calin machines
show `tagged-devices` with their tag.

## 8. Load the access policy

Do it as soon as the phone and both Calin machines are registered:

```sh
hs policy set -f /etc/headscale/policy.hujson      # must print "Policy updated."
```

Before this command, no rule limits what the devices may open on each other. If it fails with
`resolved to no IP addresses`, a device is missing or a Calin machine has no tag: remove that
machine (`hs nodes delete -i <ID>`) and register it again with its tagged key.

## 9. Sign in to the web interface

Open `https://network.p5t.fr/admin`. Enter `owner` and the password of step 3, then the API key
of step 6. From here you can manage devices, keys and access rules in the browser. The API key
expires after 90 days: create a new one with the command of step 6.

## 10. Start Calin on the network

On each Calin machine, with its own name and address:

```sh
tailscale ip -4      # say it prints 100.64.0.1
CALIN_PRIVATE_URLS=http://calin-perso.tail.p5t.fr:4680,http://100.64.0.1:4680 calin serve
```

Pair the first browser on the machine itself (`http://127.0.0.1:4680`). Then open **Settings**,
**This browser**, **Make a pairing link**, and open or scan it on the phone. On the phone, Calin
is at `http://calin-perso.tail.p5t.fr:4680`. Keep the VPN always on.

## Not verified yet

These points were checked in the source code or in test containers, not on a real server. Note
the log line if one fails.

- The `/admin` route and the password through Dokploy's Traefik, and the place of
  `middlewares.yml` in your Dokploy version.
- A line break at the end of `headplane-cookie-secret`. If Headplane's log complains about the
  secret's length, remove it.
- What devices may do before step 8. Assume everything.
- Calin's private network mode on a real phone and on macOS, and Proton VPN next to Tailscale
  ([`reference.md`](reference.md), "Proton VPN and Tailscale").
