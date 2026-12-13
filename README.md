# Heimisgard

Heimisgard (Old Norse *Heimisgarðr*, "the home enclosure") is a small network of personal sites.

Each **node** is a home page you run yourself: a profile, read-only posts, videos and a downloadable
library. Nodes connect **outward** to one or more **relays**. A relay lists the nodes that are online and
proxies visitors to them, so a node needs no open port and no public IP. Content lives only on the
node. The relay stores nothing, and when a node goes offline its page disappears from the directory.

```
Browser --HTTP--> Relay (:8080) ==WebSocket + yamux tunnel== Node (behind NAT)
                  /                   directory and web UI
                  /api/nodes          paged, searchable list of online nodes
                  /<node-id>/...      proxied to that node
                  /_connect           where nodes dial in
```

A node's address is the base32 SHA-256 of its Ed25519 public key (52 characters). It is the same on every
relay and cannot be faked: a node proves it owns the key every time it connects.

## Who it is for

Heimisgard is for people who want to publish and share culture on their own terms: writing about films,
programming tutorials, music, books, old maps, anything. Anyone can run a node, and anyone can find
nodes through a relay. There are no accounts, no comments, no feeds to scroll and no tracking. The only
goal is a small, honest directory of personal sites that stay under the control of the people who run them.
Security matters here because these sites live on ordinary home connections and are run by people who are
not full-time administrators.

## Security

- Visitors can only read. There is no way for a visitor to write anything to a node or a relay.
- Content is rendered as text, never as HTML, and every page ships a strict Content-Security-Policy.
- Node identities are cryptographic. The address of a node is the hash of its public key, and the node
  proves it owns the key on every connection.
- The admin interface listens on loopback only and needs a secret token.
- Relays rate-limit abusive clients, cap what one node can consume, and can ban node IDs.
- Names and descriptions are cleaned of control characters and text-direction tricks, so a node cannot
  disguise itself as another.

Known limits, stated plainly:

- A relay sits in the middle. It can read the content that passes through it and sees IP addresses.
  Use relays you trust, or run your own.
- This is not an anonymity tool.
- Files in a node's library are provided by the node owner. Treat them like any download from the internet.

Report problems privately, see `SECURITY.md`.

## Verifying a download

Each release lists a SHA-256 checksum for every archive in `SHA256SUMS`. A checksum shows that a file arrived
intact, but only a signature shows who made it, so the checksum list itself is signed.

```bash
minisign -Vm SHA256SUMS -P 'REPLACE-WITH-YOUR-PUBLIC-KEY'
sha256sum -c SHA256SUMS --ignore-missing
```

Check the signature first. If it fails, stop and do not use the files.

## Features

- Many nodes per relay, and one node on many relays at once.
- The directory page can merge listings from several relays. You can add or remove relays in the top bar.
- Visitors only read. There are no comments and no accounts.
- Node admin UI with tabs: profile, posts, videos, library, system. It listens on loopback only.
- Terminal-style interface with four colour themes (green, amber, cyan, violet) and keyboard navigation.
- Videos load lazily and support HTTP Range requests (seeking works).
- Relay protections: per-IP rate limits, per-node concurrency and bandwidth caps, a hot-reloaded ban list.
- Pure Go, no cgo, single static binaries. SQLite comes from `modernc.org/sqlite`.

## Quick start

Requirements: Go (a recent release) and `make`. Node.js is only needed for the frontend tests.

```bash
make build
./bin/heimisgard-relay                       # terminal 1, listens on 127.0.0.1:8080
./bin/heimisgard-node -data ./node1 \
    -name "My Hall" -description "Tutorials and tools"   # terminal 2
```

The node prints its ID and an admin link such as `http://127.0.0.1:9090/#token=...`. Open that link to
edit the profile and add content, then open `http://127.0.0.1:8080/` to see the directory.

To see a relay with two demo nodes in one command:

```bash
./scripts/demo.sh
```

It starts a relay and two nodes with sample content and prints the admin links. Ctrl-C stops everything.

## Using the interface

Public site (served by the relay):

| Key | Action |
|---|---|
| `/` | focus the search box |
| `j` / `k` | move down / up through rows |
| `Enter` | open the focused row |
| `1`-`4` | node page tabs: posts, videos, library, about |
| `Esc` | leave the search box, or go back to the directory |
| `t` | next colour theme |

Admin UI (served by the node on loopback):

| Key | Action |
|---|---|
| `1`-`5` | profile, posts, videos, library, system |
| arrow keys | move along the tab bar |
| `t` | next colour theme |

Shortcuts are ignored while you type in a field. The theme is stored in your browser and shared by both UIs.

## Running a relay

```bash
heimisgard-relay -listen 127.0.0.1:8080 -trust-proxy -banlist /etc/heimisgard/bans.txt
```

Put it behind a TLS proxy (see `deploy/Caddyfile` and `deploy/heimisgard-relay.service`). Use
`-trust-proxy` only when the relay can be reached exclusively through your own proxy, otherwise clients
could fake their IP address and dodge the rate limit.

| Flag | Default | Meaning |
|---|---|---|
| `-listen` | `127.0.0.1:8080` | listen address |
| `-audience` | request Host | host name nodes dial; set it only if your proxy rewrites Host |
| `-max-nodes` | `1000` | maximum online nodes (0 = unlimited) |
| `-rate`, `-burst` | `20`, `100` | requests per second and burst, per client IP |
| `-connects-per-minute` | `30` | node connection attempts per client IP |
| `-node-streams` | `32` | concurrent requests per node |
| `-node-bandwidth` | `20` | per-node bandwidth cap in MiB/s (0 = unlimited) |
| `-banlist` | none | file of banned node IDs, reloaded every 10 seconds |
| `-trust-proxy` | off | use the last `X-Forwarded-For` entry as the client IP |
| `-version` | | print the version |

### Ban list

One node ID per line, `#` starts a comment. When the file changes, banned nodes are disconnected at once
and cannot reconnect. A syntax error in the file is logged and the previous list stays active.

```
# spam
abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyz
```

## Running a node

```bash
heimisgard-node -data /var/lib/heimisgard -relay https://relay.example.org
```

Repeat `-relay` to join several relays at once.

| Flag | Default | Meaning |
|---|---|---|
| `-data` | `heimisgard-data` | data directory (key, database, files) |
| `-relay` | `http://127.0.0.1:8080` | relay base URL, repeatable |
| `-name`, `-description` | | set the profile from the command line |
| `-admin` | `127.0.0.1:9090` | loopback address of the admin UI (empty disables it) |
| `-max-upload` | `2048` | maximum upload size in MiB |
| `-demo` | off | create a demo post on an empty node |
| `-version` | | print the version |

**Back up the data directory.** `node.key` is the identity of your node; if you lose it you get a new
address. `admin.token` is the password for the admin UI; keep it private. Changing the profile in the admin
UI updates every relay within a second or two, with no restart.

To reach the admin UI of a remote node, forward the port and open the link on your own machine:

```bash
ssh -L 9090:127.0.0.1:9090 you@your-server
# then open http://127.0.0.1:9090/ and paste the token from the data directory
```

## Deploying

The `deploy/` directory has examples:

- `heimisgard-relay.service` and `heimisgard-node.service`: hardened systemd units.
- `Caddyfile`: TLS in front of the relay. Caddy gets certificates automatically and proxies WebSockets.
- `bans.txt.example`: an empty ban list.

Typical relay setup on a Linux server:

```bash
sudo install -m 755 heimisgard-relay /usr/local/bin/
sudo mkdir -p /etc/heimisgard && sudo touch /etc/heimisgard/bans.txt && sudo chmod 644 /etc/heimisgard/bans.txt
sudo cp deploy/heimisgard-relay.service /etc/systemd/system/
sudo systemctl enable --now heimisgard-relay
# then point your domain at the server and put deploy/Caddyfile into your Caddy configuration
```

Typical node setup:

```bash
sudo useradd --system --home /var/lib/heimisgard --shell /usr/sbin/nologin heimisgard
sudo install -m 755 heimisgard-node /usr/local/bin/
sudo cp deploy/heimisgard-node.service /etc/systemd/system/   # edit the -relay URL first
sudo systemctl enable --now heimisgard-node
sudo cat /var/lib/heimisgard/admin.token
```

## Safety model

- Visitors can only read: relay and node accept `GET` and `HEAD`.
- Node content is rendered as text, never as HTML. Pages ship a strict Content-Security-Policy.
- Cookies and credentials are stripped between visitors and nodes.
- Uploads are stored by content hash, and names never become file paths.
- The admin API listens on loopback only, needs a bearer token, and rejects non-loopback `Host` headers.
- The relay rate-limits per IP, caps per-node concurrency and bandwidth, and can ban node IDs.
- Nodes sign a challenge that includes the relay audience, so a handshake cannot be replayed on another relay.

## Development

```bash
make fmt vet test          # Go tests with the race detector
make test-js               # frontend merge-logic tests (Node 18+)
make crosscheck            # compile for every release target
make release VERSION=v0.1.0    # archives and SHA256SUMS in dist/
```

Layout:

| Path | Purpose |
|---|---|
| `cmd/relay`, `cmd/node` | the two programs |
| `internal/identity` | Ed25519 keys and node IDs |
| `internal/proto` | handshake messages and signing |
| `internal/tunnel` | WebSocket + yamux transport |
| `internal/registry` | online nodes and search |
| `internal/relay` | directory API, proxy, limits, web UI (`web/`) |
| `internal/store` | SQLite metadata and file blobs |
| `internal/nodeapi` | public API, admin API, admin UI (`adminweb/`) |
| `internal/node` | relay connections, reconnect, profile refresh |
| `internal/limit`, `internal/ban` | rate limits and ban list |
| `frontend-tests` | tests for the directory merge logic |

Release builds target linux (amd64, arm64, arm), darwin (amd64, arm64), windows (amd64, arm64) and
freebsd (amd64).

## Status

Early software. The protocol and database layout may still change between versions.
