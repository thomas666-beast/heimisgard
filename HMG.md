# hmg: command guide

`hmg` manages the Heimisgard relays and nodes on your machine. It remembers what you created, starts and stops it in the background, issues tokens, and shows what is running. Everything in this guide uses `hmg` only.

## Concepts

| Term | Meaning |
|---|---|
| Relay | A directory server. Nodes connect to it and become visible while online. |
| Node | Your own site: profile, files and identity key. It connects out to one or more relays. |
| Normal relay | Open mode. Any node can join, with no token. |
| VIP relay | Private mode (`--private`). Only nodes holding a token issued by the relay operator can join. |
| Node ID | The public identity of a node. The relay operator needs it to issue a token. |
| Token | A secret line, tied to one node ID and one relay, that lets a node join a VIP relay. It can expire and be revoked. |

All data lives in one workspace folder: `~/.heimisgard/` by default, or the folder in `HMG_HOME`, or the one given with `--home <dir>`.

```
<workspace>/
  registry.json              what hmg knows about
  relays/<name>/relay.conf   relay config (+ admin/ for VIP relays)
  nodes/<name>/node.conf     node config
  nodes/<name>/data/         node files, identity key, relay tokens
```

## Quick start

```bash
make build
./bin/hmg relay create main
./bin/hmg node create odin --relay main --title "Odin's Hall"
./bin/hmg node create freya --relay main
./bin/hmg up
./bin/hmg status
```

Open the relay address shown by `hmg relay list` in your browser. Stop everything with `./bin/hmg down`.

## Commands

### Relays

| Command | What it does |
|---|---|
| `hmg relay create <name> [--port N] [--private]` | Create a relay. The port defaults to the first free one from 8080. `--private` makes it a VIP relay. |
| `hmg relay list` | Name, mode, address, IP, port and status of every relay. |
| `hmg relay show <name>` | Details and the relay's config file. |
| `hmg relay start\|stop\|restart <name>...` | Control one or several relays. `all` means every relay. |
| `hmg relay logs <name> [-n 40] [-f]` | Show the last lines of the log. `-f` follows new output. |
| `hmg relay remove <name> [-y]` | Delete the relay and its folder. It must be stopped. |

### Nodes

| Command | What it does |
|---|---|
| `hmg node create <name> [--relay R]... [--title T] [--description D] [--admin-port N]` | Create a node. `--relay` takes a relay name or a full URL and can be repeated. |
| `hmg node list` | Name, title, ID, admin address, relays and status. |
| `hmg node show <name>` | Details and the node's config file. |
| `hmg node id <name>` | Print the node ID. Send it to the relay operator to get a token. |
| `hmg node start\|stop\|restart <name>...` | Control one or several nodes. `all` means every node. |
| `hmg node logs <name> [-n 40] [-f]` | Show the log. The admin link is printed there at startup. |
| `hmg node remove <name> [-y]` | Delete the node, including its identity key. This cannot be undone. |

### Tokens (VIP relays)

| Command | What it does |
|---|---|
| `hmg token issue <relay> <node> [--expires 30d]` | For a node on this machine: issue the token, save it in the node and restart the node if it runs. |
| `hmg token issue <relay> --id <node-id> --public <url> [--expires 30d]` | For a node on another machine: print the token line to send to its owner. |
| `hmg token add <node> <relay-name or url> <token>` | On the node's machine: save a token you received, and restart the node if it runs. |
| `hmg token list <relay>` | Show the tokens issued by a VIP relay: node ID, status and expiry. |
| `hmg token revoke <relay> <node>` | Remove a node from a VIP relay. Use `--id <node-id>` for a node on another machine. |

### Everything at once

| Command | What it does |
|---|---|
| `hmg status` | Table of all relays and nodes: state, PID, uptime, address. |
| `hmg up` | Start all relays, then all nodes. |
| `hmg down` | Stop all nodes, then all relays. |

States shown by `status`: `running`, `starting` (process is alive, port not open yet), `stopped`, `crashed` (it died; read the log), `port-busy` (another program is using the port).

## Normal relay (open)

Anyone can join. Good for public directories and for trying things out.

```bash
hmg relay create main
hmg node create odin --relay main
hmg up
hmg status
```

Nothing else is needed: the node connects and appears in the directory.

## VIP relay (private)

Only nodes with a token can join. The relay operator issues one token per node and per relay.

### A. The node is on the same machine

```bash
hmg relay create vip --private
hmg node create freya --relay vip
hmg up
hmg token issue vip freya
hmg status
```

Before `token issue`, the node runs but is not listed, and its log says admission is required (`hmg node logs freya`). `token issue` finds the node ID, creates the token, saves it into the node's `relay-tokens` file and restarts the node. After that the node appears in the VIP directory.

### B. The node is on another machine

Two people are involved: the relay operator and the node owner.

1. The node owner creates the node and reads its ID:

```bash
hmg node create mynode --relay https://relay.example.org
hmg node id mynode
```

2. The owner sends the ID to the relay operator. The ID is public, so any channel is fine.

3. The relay operator issues the token, using the public address of the relay:

```bash
hmg token issue vip --id <NODE_ID> --public https://relay.example.org --expires 30d
```

The command prints one line:

```
https://relay.example.org hmgadm1.xxxxxxxx...
```

4. The operator sends that line to the owner over a private channel. It is a secret.

5. The owner saves it and starts the node:

```bash
hmg token add mynode https://relay.example.org hmgadm1.xxxxxxxx...
hmg node start mynode
hmg status
```

Always paste plain text. `token add` refuses values with spaces or brackets, which is what you get when a chat window turns a URL into a link.

### See issued tokens

```bash
hmg token list vip
```

The relay's ledger stores node IDs and expiry, never the token text.

### Remove a node from the VIP relay

```bash
hmg token revoke vip freya
hmg token revoke vip --id <NODE_ID>      # node on another machine
```

The running relay applies this within about 10 seconds. The node is disconnected and refused from then on.

### Renew a token

Issue a new token for the same node and relay. On the node's machine `token add` (or `token issue` for a local node) replaces the old line for that relay.

## Normal vs VIP

| | Normal | VIP |
|---|---|---|
| Create | `hmg relay create main` | `hmg relay create vip --private` |
| Who can join | Any node | Nodes holding a valid token |
| Token needed | No | Yes, per node and per relay |
| Give access | Nothing to do | `hmg token issue` |
| Remove a node | Not available in `hmg` yet | `hmg token revoke` |
| Best for | Public directory, testing | Communities, friends, paid or invite-only groups |

`hmg token` commands refuse to run on a normal relay and tell you so.

Keep the VIP relay's `admin/` folder (inside `relays/<name>/`) private and backed up. It holds the signing key: whoever has it can issue tokens.

## One node on several relays

```bash
hmg node create odin --relay main --relay vip
hmg token issue vip odin
```

The node appears in both directories. On the VIP relay it needs its token; the token line is added next to the others, one line per relay.

## Troubleshooting

- **Node missing in the browser:** run `hmg status`, then `hmg node logs <name>`. Check that its relay is running (`hmg relay start <name>`).
- **`port-busy`:** another program uses that port. Stop it, or create the relay or node again with another port (`--port` or `--admin-port`).
- **`crashed`:** read the last log lines with `hmg relay logs <name>` or `hmg node logs <name>`.
- **VIP node not listed:** run `hmg token list <relay>` to check that a token exists for this node ID and has not expired. For a remote node, check that `--public` was the exact address the node connects to. If the token was issued with another address, issue a new one.
- **Start over:** `hmg down`, then `hmg node remove <name>` and `hmg relay remove <name>`.
