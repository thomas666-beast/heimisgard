# Private relay and admission tokens

A private relay lets only approved nodes appear in its directory. Approval is an **admission token**:
a short text the relay operator signs for one specific node ID. The token only works for that node on
that relay. A node that lends or leaks its token gains nothing for others, because they cannot prove
they own that node's key.

## How it works in one minute

- The operator has a pair of keys: `admission.key` (secret, signs tokens) and `admission.pub`
  (public, given to the relay).
- The node owner sends the operator their **node ID**. The ID is public and safe to share.
- The operator creates a token for that ID and sends it back.
- The node owner saves the token in the node's `relay-tokens` file and restarts the node.
- When a token expires, the relay disconnects the node. The default lifetime is 365 days.
- Every issued token is written to a local ledger (`tokens.jsonl`). The ledger holds a fingerprint,
  never the token text. Only the command line reads it. The relay never serves it.

All operator files live in one folder, which this guide calls `relay-admin/`. Keep it on your own
machine, and keep `admission.key` offline if you can.

## Part 1: one-time setup (relay operator)

1. Create the keys.

```bash
./bin/heimisgard-relay token keygen -dir relay-admin
```

This creates `relay-admin/admission.key` (secret) and `relay-admin/admission.pub`.

2. Turn on token mode in `relay.conf`.

```
listen = 127.0.0.1:8080
APP_TOKEN = 1
admission-pub = relay-admin/admission.pub
banlist = relay-admin/bans.txt
```

The `banlist` line matters: it is how a removed node is disconnected quickly.

3. Start the relay.

```bash
./bin/heimisgard-relay
```

The log shows `token mode: only nodes with a valid admission token can join`.

## Part 2: admit a node

**Node owner:**

1. Print your node ID. This creates your key on first use.

```bash
./bin/heimisgard-node -print-id
```

2. Send the ID (52 characters) to the relay operator.

**Relay operator:**

3. Create a token for that ID. The `-audience` is the relay address exactly as nodes dial it:
`relay.example.org` in production, `127.0.0.1:8080` on your own computer.

```bash
./bin/heimisgard-relay token issue -dir relay-admin \
  -audience relay.example.org -node <node-id> -expires 365d
```

The token is printed on screen. The command also records it in `relay-admin/tokens.jsonl`.
Use `-expires 30d`, `-expires 720h` and so on for other lifetimes.

4. Send the token to the node owner.

**Node owner:**

5. Save the token. Each line is a relay address and its token.

```bash
echo "https://relay.example.org <token>" >> relay-tokens
```

By default the file is `<data>/relay-tokens`. For `data = /var/lib/heimisgard` that is
`/var/lib/heimisgard/relay-tokens`. You can also set `tokens = /path/to/file` in `node.conf`.

6. Restart the node. It joins and appears in the directory.

## Part 3: check tokens (relay operator)

```bash
./bin/heimisgard-relay token list  -dir relay-admin              # everything, with status
./bin/heimisgard-relay token list  -dir relay-admin -active      # only active tokens
./bin/heimisgard-relay token check -dir relay-admin -node <node-id>
./bin/heimisgard-relay token check -dir relay-admin -token <token>
```

A status is `active`, `expired` or `revoked`. `check` exits with an error when there is no active token,
so scripts can rely on it.

## Part 4: remove a node

```bash
./bin/heimisgard-relay token revoke -dir relay-admin -node <node-id>
```

This does two things:

- It records the revocation in the ledger.
- It adds the node ID to `relay-admin/bans.txt`. The relay reloads that file every 10 seconds, disconnects
  the node and refuses its next attempt.

`token remove` is another name for the same command. If your relay uses a different ban list, add
`-banlist /path/to/bans.txt`. Without any ban list file, the node stays connected until its token expires.

### Admit a removed node again

1. Delete its line from `bans.txt`. The line looks like `<node-id> # token revoked 2026-11-27`.
2. Issue a new token. A token issued after the revocation is active again.
3. The node owner saves the new token and restarts the node.

## Common situations

| Situation | What to do |
|---|---|
| Token lost | Issue a new one for the same node ID and send it. Nothing changes on the relay. |
| Token expired | Issue a new one. Expired nodes are disconnected at the moment of expiry. |
| Node key lost | The node gets a new ID. Issue a token for the new ID. The old ID expires or can be revoked. |
| Token leaked | Harmless to others. Revoke the node if you want it removed anyway. |
| Someone must leave now | `token revoke` (about 10 seconds with the default ban list reload). |
| Operator key suspected stolen | Run `token keygen` into a new folder, replace `admission.pub` on the relay, restart it, and issue all tokens again. Old tokens stop working at once. |

## Messages a node may see

| Message | Meaning |
|---|---|
| `admission_required` | The relay is private and the node sent no token. The message includes the node ID to send to the operator. |
| `admission_denied` | The token is for another node or relay, was signed by another key, or is damaged. |
| `admission_expired` | The token has expired. Ask for a new one. |
| `banned` | The node ID is on the relay's ban list. |

## Good habits

- Keep `relay-admin/admission.key` offline and make a backup of the whole `relay-admin/` folder.
- Use the shortest lifetime that is comfortable. Expiry cleans up forgotten nodes by itself.
- Never edit `tokens.jsonl` by hand. It is an append-only history.
- A private relay in this version hides nothing from visitors who know its address: the directory is still
  readable. Visitor login is planned as a separate step.
