#!/usr/bin/env bash
# Usage: scripts/demo.sh [open|private|stop]
#   open     a public relay with two nodes (default)
#   private  a relay that needs admission tokens: issue, join, remove
#   stop     stop every heimisgard relay/node process on this machine
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

MODE="${1:-open}"
case "$MODE" in
  open|private) ;;
  stop)
    if pkill -f 'bin/heimisgard-(relay|node)' 2>/dev/null; then
      echo "stopped heimisgard processes"
    else
      echo "no heimisgard processes were running"
    fi
    exit 0
    ;;
  *) echo "usage: $0 [open|private|stop]"; exit 1 ;;
esac

RELAY="$ROOT/bin/heimisgard-relay"
NODE="$ROOT/bin/heimisgard-node"
DEMO="$ROOT/.demo"

say() { printf '\n== %s\n' "$*"; }

pause() {
  printf '\n  press ENTER to continue... '
  read -r _ || true
}

port_busy() { (echo >"/dev/tcp/127.0.0.1/$1") >/dev/null 2>&1; }

free_port() {  # first free port at or after $1
  local p="$1"
  while port_busy "$p"; do p=$((p + 1)); done
  echo "$p"
}

make build >/dev/null
rm -rf "$DEMO"
mkdir -p "$DEMO/relay" "$DEMO/node1/data" "$DEMO/node2/data"

RELAY_PORT="$(free_port 8080)"
ADMIN1="$(free_port 9090)"
ADMIN2="$(free_port $((ADMIN1 + 1)))"
BASE="http://127.0.0.1:$RELAY_PORT"
AUDIENCE="127.0.0.1:$RELAY_PORT"
if [ "$RELAY_PORT" != "8080" ]; then
  echo "note: port 8080 is busy (an old relay still running?). Using $RELAY_PORT instead."
  echo "      To stop old processes: $0 stop"
fi

PIDS=""
cleanup() {
  for p in $PIDS; do kill "$p" 2>/dev/null || true; done
}
trap cleanup EXIT INT TERM

directory_json() { curl -s "$BASE/api/nodes" || true; }

show_nodes() {
  local names
  names="$(directory_json | grep -o '"name":"[^"]*"' | sed 's/"name"://' || true)"
  echo "  the directory lists:"
  if [ -z "$names" ]; then echo "    (nothing)"; else echo "$names" | sed 's/^/    /'; fi
}

wait_listed() {  # text  seconds
  local out
  for _ in $(seq 1 "$2"); do
    out="$(directory_json)"
    case "$out" in *"$1"*) return 0 ;; esac
    sleep 1
  done
  return 1
}

admin_of() {  # node folder
  grep -h '^admin' "$DEMO/$1/node.log" 2>/dev/null || echo "(see $DEMO/$1/node.log)"
}

node_log_tail() {  # node folder
  echo "  last lines of $DEMO/$1/node.log:"
  tail -n 8 "$DEMO/$1/node.log" 2>/dev/null | sed 's/^/    /' || true
}

write_node_conf() {  # folder  title  description  admin-port
  cat >"$DEMO/$1/node.conf" <<EOF
data = data
relay = $BASE
name = "$2"
description = "$3"
admin = 127.0.0.1:$4
demo = true
EOF
}

start_node() {  # folder; the node finds its own node.conf in that folder
  ( cd "$DEMO/$1" && exec "$NODE" ) >"$DEMO/$1/node.log" 2>&1 &
  echo $! >"$DEMO/$1/node.pid"
  PIDS="$PIDS $!"
}

stop_node() {  # folder
  kill "$(cat "$DEMO/$1/node.pid")" 2>/dev/null || true
  sleep 1
}

say "creating the demo environment in .demo/"
write_node_conf node1 "Odin's Hall"      "Runes, poems and old maps" "$ADMIN1"
write_node_conf node2 "Freya's Workshop" "Linux tutorials and tools" "$ADMIN2"

if [ "$MODE" = private ]; then
  "$RELAY" token keygen -dir "$DEMO/relay/admin" 2>/dev/null
  cat >"$DEMO/relay/relay.conf" <<EOF
listen = 127.0.0.1:$RELAY_PORT
APP_TOKEN = 1
admission-pub = admin/admission.pub
banlist = admin/bans.txt
EOF
else
  cat >"$DEMO/relay/relay.conf" <<EOF
listen = 127.0.0.1:$RELAY_PORT
EOF
fi
echo "  .demo/relay/relay.conf:"
sed 's/^/    /' "$DEMO/relay/relay.conf"
echo "  .demo/node1/node.conf:"
sed 's/^/    /' "$DEMO/node1/node.conf"

say "starting the relay ($MODE mode)"
( cd "$DEMO/relay" && exec "$RELAY" ) >"$DEMO/relay/relay.log" 2>&1 &
RELAY_PID=$!
PIDS="$PIDS $RELAY_PID"
up=0
for _ in $(seq 1 30); do
  kill -0 "$RELAY_PID" 2>/dev/null || break
  if curl -s -o /dev/null "$BASE/api/nodes"; then up=1; break; fi
  sleep 0.2
done
if [ "$up" != 1 ]; then
  echo "the relay did not start. Its log:"
  sed 's/^/    /' "$DEMO/relay/relay.log"
  exit 1
fi
echo "  relay is up at $BASE"

cheat_sheet() {
  echo
  echo "  Run it yourself later, from the repository folder (each program finds its own config file):"
  echo "    cd .demo/relay && ../../bin/heimisgard-relay"
  echo "    cd .demo/node1 && ../../bin/heimisgard-node"
  echo "    cd .demo/node2 && ../../bin/heimisgard-node"
  echo "  Stop everything: $0 stop"
}

# ---------------- open mode ----------------
if [ "$MODE" = open ]; then
  say "starting node1 and node2"
  start_node node1
  start_node node2
  if wait_listed "Odin" 15 && wait_listed "Freya" 15; then
    show_nodes
  else
    show_nodes
    echo "  a node did not appear."
    node_log_tail node1
    node_log_tail node2
  fi
  echo
  echo "  directory:    $BASE/"
  echo "  node1 admin:  $(admin_of node1)"
  echo "  node2 admin:  $(admin_of node2)"
  cheat_sheet
  echo
  echo "  Ctrl-C stops everything."
  wait
  exit 0
fi

# ---------------- private mode ----------------
id1="$(cd "$DEMO/node1" && "$NODE" -print-id)"
id2="$(cd "$DEMO/node2" && "$NODE" -print-id)"

say "step 1: the relay operator issues a token for node1 (Odin) only"
echo "  node1 ID: $id1"
echo "  command:  heimisgard-relay token issue -dir .demo/relay/admin -audience $AUDIENCE -node <node1-id>"
token1="$("$RELAY" token issue -dir "$DEMO/relay/admin" -audience "$AUDIENCE" -node "$id1" -expires 30d 2>/dev/null)"
echo "$BASE $token1" >"$DEMO/node1/data/relay-tokens"
echo "  Odin saved the token in .demo/node1/data/relay-tokens"

say "step 2: both nodes start, only Odin has a token"
start_node node1
start_node node2
if wait_listed "Odin" 15; then show_nodes; else show_nodes; node_log_tail node1; fi
echo "  what Freya's node reports:"
grep -h 'admission' "$DEMO/node2/node.log" | tail -n 1 | sed 's/^/    /' || true
echo
echo "  node1 admin: $(admin_of node1)"
pause

say "step 3: Freya sends her node ID to the operator and receives a token"
echo "  node2 ID: $id2"
token2="$("$RELAY" token issue -dir "$DEMO/relay/admin" -audience "$AUDIENCE" -node "$id2" -expires 30d 2>/dev/null)"
echo "$BASE $token2" >"$DEMO/node2/data/relay-tokens"
stop_node node2
start_node node2
if wait_listed "Freya" 15; then show_nodes; else show_nodes; node_log_tail node2; fi
echo
echo "  tokens on record (the ledger never stores the token text):"
"$RELAY" token list -dir "$DEMO/relay/admin" 2>/dev/null | sed 's/^/    /'
pause

say "step 4: the operator removes Odin"
echo "  command: heimisgard-relay token revoke -dir .demo/relay/admin -node <node1-id>"
"$RELAY" token revoke -dir "$DEMO/relay/admin" -node "$id1" 2>/dev/null
echo "  the relay reloads its ban list every 10 seconds, waiting..."
for _ in $(seq 1 25); do
  out="$(directory_json)"
  case "$out" in *Odin*) sleep 1 ;; *) break ;; esac
done
show_nodes
echo
"$RELAY" token list -dir "$DEMO/relay/admin" 2>/dev/null | sed 's/^/    /'
echo
echo "  node2 admin: $(admin_of node2)"
cheat_sheet
echo "  Token help: docs/TOKENS.md"
echo
echo "  Everything is still running. Ctrl-C stops it."
wait
