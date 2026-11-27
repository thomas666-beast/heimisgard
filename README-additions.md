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
