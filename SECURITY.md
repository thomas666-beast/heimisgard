# Security policy

## Reporting a vulnerability

Please report security problems privately and do not open a public issue.

- Contact: REPLACE-WITH-YOUR-CONTACT (email or private advisory page)
- Include the version (`heimisgard-relay -version`), what you did and what you expected.
- You will get an answer within a few days. Please allow time for a fix before publishing details.

## What is in scope

- The relay and node programs, the tunnel protocol and the two web interfaces.
- Anything that lets one node read, change or impersonate another node.
- Anything that lets a visitor write data, run script in another origin, or reach the admin API.

Out of scope: problems on a relay operator's own server (operating system, TLS proxy configuration) and
content published by node owners.

## Threat model in short

What the design protects:

- **Node identity.** A node ID is the hash of its public key. Nodes prove ownership of the key in a
  signed handshake that includes the relay they are talking to.
- **Visitors.** Visitors only read. Node content is shown as text, never as HTML, and the pages carry a
  strict Content-Security-Policy. Cookies and credentials are stripped between visitors and nodes.
- **Node owners.** The admin API listens on loopback only, needs a bearer token and rejects
  non-loopback Host headers. The relay never receives the admin token.
- **Relay operators.** Per-IP rate limits, per-node concurrency and bandwidth caps, and a ban list.

What it does not protect (be honest with your users):

- The relay terminates TLS and forwards plain HTTP through the tunnel, so a relay operator can read and
  modify the content of the nodes that connect to it. Pick relays you trust.
- A relay operator sees visitor IP addresses and which nodes they open, and sees node IP addresses.
- Heimisgard is not an anonymity network.
- Files in a node's library come from the node owner, not from the relay. Check them before running them.
