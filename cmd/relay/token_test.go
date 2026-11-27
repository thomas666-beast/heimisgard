package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/ban"
)

var (
	nodeA = strings.Repeat("a", 52)
	nodeB = strings.Repeat("b", 52)
)

type runner struct {
	t         *testing.T
	out, errb bytes.Buffer
}

func (r *runner) run(args ...string) error {
	r.out.Reset()
	r.errb.Reset()
	return runToken(args, &r.out, &r.errb)
}

func TestTokenCommands(t *testing.T) {
	base := filepath.Join(t.TempDir(), "adm")
	r := &runner{t: t}

	if err := r.run("keygen", "-out", base); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{base + ".key", base + ".pub"} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("missing %s: %v", f, err)
		}
	}
	if err := r.run("keygen", "-out", base); err == nil {
		t.Fatal("keygen overwrote existing keys")
	}

	if err := r.run("issue", "-key", base+".key", "-audience", "relay.example.org", "-node", nodeA, "-expires", "30d"); err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(r.out.String())
	if !strings.HasPrefix(token, "hmgadm1.") {
		t.Fatalf("unexpected token output %q", token)
	}

	verify := func(node string) error {
		return r.run("verify", "-pub", base+".pub", "-audience", "relay.example.org", "-node", node, "-token", token)
	}
	if err := verify(nodeA); err != nil || strings.TrimSpace(r.out.String()) != "valid" {
		t.Fatalf("verify own node: %v %q", err, r.out.String())
	}
	if err := verify(nodeB); err == nil {
		t.Fatal("token accepted for a different node")
	}

	if err := r.run("issue", "-key", base+".key", "-audience", "relay.example.org", "-node", "bad"); err == nil {
		t.Fatal("bad node id accepted")
	}
	if err := r.run("issue", "-key", base+".key", "-node", nodeA); err == nil {
		t.Fatal("missing audience accepted")
	}
	if err := r.run("nonsense"); err == nil {
		t.Fatal("unknown command accepted")
	}
	if err := r.run(); err == nil {
		t.Fatal("empty command accepted")
	}
}

func TestTokenLedgerCommands(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "adm")
	ledger := filepath.Join(dir, "tokens.jsonl")
	banlist := filepath.Join(dir, "bans.txt")
	r := &runner{t: t}

	if err := r.run("keygen", "-out", base); err != nil {
		t.Fatal(err)
	}
	if err := r.run("issue", "-key", base+".key", "-audience", "relay.example.org", "-node", nodeA, "-expires", "30d"); err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(r.out.String())
	if raw, _ := os.ReadFile(ledger); strings.Contains(string(raw), token) {
		t.Fatal("the ledger must not contain the token text")
	}

	if err := r.run("list", "-ledger", ledger); err != nil || !strings.Contains(r.out.String(), nodeA) || !strings.Contains(r.out.String(), "active") {
		t.Fatalf("list: %v\n%s", err, r.out.String())
	}
	if err := r.run("check", "-ledger", ledger, "-token", token); err != nil || !strings.Contains(r.out.String(), "active") {
		t.Fatalf("check token: %v\n%s", err, r.out.String())
	}
	if err := r.run("check", "-ledger", ledger, "-node", nodeB); err == nil {
		t.Fatal("check found a node that was never issued a token")
	}
	if err := r.run("check", "-ledger", ledger); err == nil {
		t.Fatal("check without -token or -node accepted")
	}

	if err := r.run("revoke", "-ledger", ledger, "-node", nodeA, "-banlist", banlist); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(banlist)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := ban.Parse(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatalf("revoke wrote an invalid ban list: %v", err)
	}
	if _, ok := ids[nodeA]; !ok {
		t.Fatal("revoked node is not in the ban list")
	}
	if err := r.run("check", "-ledger", ledger, "-token", token); err == nil || !strings.Contains(r.out.String(), "revoked") {
		t.Fatalf("a revoked token should fail check: %v\n%s", err, r.out.String())
	}
	if err := r.run("list", "-ledger", ledger, "-active"); err != nil || strings.Contains(r.out.String(), nodeA) {
		t.Fatalf("revoked token listed as active:\n%s", r.out.String())
	}
	if err := r.run("revoke", "-ledger", ledger, "-node", "bad"); err == nil {
		t.Fatal("bad node id accepted")
	}
}

func TestTokenDirWorkflow(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "relay-admin")
	r := &runner{t: t}

	if err := r.run("keygen", "-dir", dir); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"admission.key", "admission.pub"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("keygen -dir did not create %s: %v", f, err)
		}
	}
	if err := r.run("issue", "-dir", dir, "-audience", "127.0.0.1:8080", "-node", nodeA, "-expires", "7d"); err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(r.out.String())
	if _, err := os.Stat(filepath.Join(dir, "tokens.jsonl")); err != nil {
		t.Fatalf("issue -dir did not write the ledger there: %v", err)
	}
	if err := r.run("verify", "-dir", dir, "-audience", "127.0.0.1:8080", "-node", nodeA, "-token", token); err != nil {
		t.Fatalf("verify -dir: %v", err)
	}
	if err := r.run("check", "-dir", dir, "-node", nodeA); err != nil {
		t.Fatalf("check -dir: %v", err)
	}

	if err := r.run("remove", "-dir", dir, "-node", nodeA); err != nil {
		t.Fatalf("remove (alias of revoke): %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "bans.txt"))
	if err != nil || !strings.Contains(string(raw), nodeA) {
		t.Fatalf("revoke -dir did not write <dir>/bans.txt: %v %q", err, raw)
	}
	if err := r.run("check", "-dir", dir, "-node", nodeA); err == nil {
		t.Fatal("a removed node still has an active token")
	}
	if err := r.run("list", "-dir", dir); err != nil || !strings.Contains(r.out.String(), "revoked") {
		t.Fatalf("list after revoke: %v\n%s", err, r.out.String())
	}
}

func TestParseExpiry(t *testing.T) {
	good := map[string]time.Duration{
		"1d": 24 * time.Hour, "365d": 365 * 24 * time.Hour, "720h": 720 * time.Hour,
	}
	for in, want := range good {
		if got, err := parseExpiry(in); err != nil || got != want {
			t.Errorf("parseExpiry(%q) = %v, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "0d", "-5d", "4000d", "abc", "-1h"} {
		if _, err := parseExpiry(bad); err == nil {
			t.Errorf("parseExpiry(%q) accepted", bad)
		}
	}
}
