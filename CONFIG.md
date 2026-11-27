# Configuration

Heimisgard programs read an optional config file, so you do not have to type flags or export
variables every time. Without a config file everything still works with flags and defaults.

## Where the program looks

1. The file given with `-config /path/to/file`. If it does not exist, the program stops with an error.
2. `./relay.conf` (relay) or `./node.conf` (node) in the current directory.
3. `/etc/heimisgard/relay.conf` or `/etc/heimisgard/node.conf`.
4. No file: defaults and flags only.

At start-up the program prints which file it used.

## Format

One option per line: `name = value`.

```
# comment lines start with # or ;
listen = 127.0.0.1:8080        # text after " #" is a comment
name = "Odin's Hall"           # use quotes when the value contains " #" or leading/trailing spaces
description = C# tutorials     # a # that is not preceded by a space is part of the value
admin = ""                     # an empty value is allowed
relay = https://relay-one.example.org
relay = https://relay-two.example.org   # repeat a key for lists (nodes: relay)
```

- Option names are the same as the command-line flags without the dash: `max-nodes`, `trust-proxy`.
  Upper case and underscores also work, so `APP_TOKEN = 1` means the same as `app-token = 1`.
- Booleans accept `1`, `0`, `true`, `false`.
- A misspelt or unknown option stops the program with the line number, so typos never go unnoticed.

## Order of priority

1. Command-line flags (highest).
2. The config file.
3. The `APP_TOKEN` environment variable (relay only, as the default of `app-token`).
4. Built-in defaults.

## Relative paths

Paths written in a config file are relative to the folder that contains the config file, not to the
folder you start the program from. Paths given on the command line are relative to where you run the
program. In production, use absolute paths.

## Relay options (`relay.conf`)

| Option | Default | Meaning |
|---|---|---|
| `listen` | `127.0.0.1:8080` | listen address |
| `audience` | request Host | host name nodes dial; set it only if your proxy rewrites Host |
| `max-nodes` | `1000` | maximum online nodes (0 = unlimited) |
| `rate` | `20` | requests per second per client IP (0 = unlimited) |
| `burst` | `100` | request burst per client IP |
| `connects-per-minute` | `30` | node connection attempts per client IP (0 = unlimited) |
| `node-streams` | `32` | concurrent requests per node (0 = unlimited) |
| `node-bandwidth` | `20` | per-node bandwidth cap in MiB/s (0 = unlimited) |
| `banlist` | none | file of banned node IDs, reloaded every 10 seconds (path) |
| `trust-proxy` | `false` | use the last `X-Forwarded-For` entry as client IP (only behind your own proxy) |
| `app-token` | `false` | private relay: only nodes with a valid admission token can join |
| `admission-pub` | `admission.pub` | operator public key used when `app-token` is on (path) |

## Node options (`node.conf`)

| Option | Default | Meaning |
|---|---|---|
| `data` | `heimisgard-data` | data directory: key, database, files (path) |
| `relay` | `http://127.0.0.1:8080` | relay base URL; repeat the line to join several relays |
| `name` | | node name, used the first time only (see below) |
| `description` | | node description, used the first time only (see below) |
| `admin` | `127.0.0.1:9090` | loopback address of the admin UI (`""` disables it) |
| `max-upload` | `2048` | maximum upload size in MiB |
| `insecure-relay` | `false` | allow plain `http://` relays that are not on this machine |
| `tokens` | `<data>/relay-tokens` | file with `<relay-url> <token>` lines for private relays (path) |
| `demo` | `false` | create a demo post when the node has no posts |

### Name and description

In a config file, `name` and `description` only fill in the profile the first time the node starts.
After that, change them in the admin UI. This stops a restart from overwriting your edits. The node
remembers that it did this with a small file called `profile.seeded` in its data directory. To force a
value, pass `-name` or `-description` on the command line, which always applies.

## Examples

`relay.conf`

```
listen = 127.0.0.1:8080
banlist = /etc/heimisgard/bans.txt
trust-proxy = true
```

Private relay:

```
listen = 127.0.0.1:8080
banlist = /etc/heimisgard/bans.txt
trust-proxy = true
APP_TOKEN = 1
admission-pub = /etc/heimisgard/admission.pub
```

`node.conf`

```
data = /var/lib/heimisgard
relay = https://relay.example.org
name = "My Hall"
description = "Films and code"
admin = 127.0.0.1:9090
```

## Running

```bash
./bin/heimisgard-relay                       # uses ./relay.conf if it exists
./bin/heimisgard-relay -config /etc/heimisgard/relay.conf
./bin/heimisgard-node -config ./node.conf
```

With systemd, point `ExecStart` at the file, for example
`/usr/local/bin/heimisgard-relay -config /etc/heimisgard/relay.conf`. No environment file is needed.
