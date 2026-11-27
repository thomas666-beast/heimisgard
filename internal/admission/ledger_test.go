package admission

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func statusOf(t *testing.T, recs []Record, token string) string {
	t.Helper()
	fp := Fingerprint(token)
	for _, r := range recs {
		if r.Fingerprint == fp {
			return r.Status
		}
	}
	t.Fatalf("token %q not in ledger", token)
	return ""
}

func TestLedgerStatuses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tokens.jsonl")
	t0 := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	entry := func(node, tok string, issued time.Time, valid time.Duration) Entry {
		return Entry{Node: node, Audience: aud, IssuedAt: issued, ExpiresAt: issued.Add(valid), Fingerprint: Fingerprint(tok)}
	}
	for _, e := range []Entry{entry(nodeA, "A1", t0, 48*time.Hour), entry(nodeB, "B1", t0, time.Hour)} {
		if err := AppendIssued(path, e); err != nil {
			t.Fatal(err)
		}
	}
	read := func(at time.Time) []Record {
		recs, err := ReadLedger(path, at)
		if err != nil {
			t.Fatal(err)
		}
		return recs
	}

	recs := read(t0.Add(30 * time.Minute))
	if statusOf(t, recs, "A1") != StatusActive || statusOf(t, recs, "B1") != StatusActive {
		t.Fatal("fresh tokens should be active")
	}
	recs = read(t0.Add(2 * time.Hour))
	if statusOf(t, recs, "B1") != StatusExpired || statusOf(t, recs, "A1") != StatusActive {
		t.Fatal("only the short token should have expired")
	}

	if err := AppendRevoked(path, nodeA, t0.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if statusOf(t, read(t0.Add(4*time.Hour)), "A1") != StatusRevoked {
		t.Fatal("revoked token still active")
	}

	if err := AppendIssued(path, entry(nodeA, "A2", t0.Add(5*time.Hour), 100*time.Hour)); err != nil {
		t.Fatal(err)
	}
	recs = read(t0.Add(6 * time.Hour))
	if statusOf(t, recs, "A1") != StatusRevoked || statusOf(t, recs, "A2") != StatusActive {
		t.Fatal("a token issued after the revocation should be active, the old one stays revoked")
	}
}

func TestLedgerMissingAndCorrupt(t *testing.T) {
	dir := t.TempDir()
	if recs, err := ReadLedger(filepath.Join(dir, "none.jsonl"), time.Now()); err != nil || recs != nil {
		t.Fatalf("missing ledger: %v %v", recs, err)
	}
	bad := filepath.Join(dir, "bad.jsonl")
	if err := os.WriteFile(bad, []byte("not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadLedger(bad, time.Now()); err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Fatalf("corrupt ledger error: %v", err)
	}
}

func TestLedgerFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission bits are not meaningful on Windows")
	}
	path := filepath.Join(t.TempDir(), "tokens.jsonl")
	if err := AppendRevoked(path, nodeA, time.Now()); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm()&0o077 != 0 {
		t.Fatalf("ledger permissions too open: %v", st.Mode().Perm())
	}
}

func TestExpiresAtAndLooksLikeToken(t *testing.T) {
	s, _ := newPair(t)
	until := time.Now().Add(time.Hour)
	tok, _ := s.Issue(aud, nodeA, until)
	got, err := ExpiresAt(tok)
	if err != nil || got.Unix() != until.Unix() {
		t.Fatalf("ExpiresAt = %v, %v", got, err)
	}
	if !LooksLikeToken(tok) || LooksLikeToken("nope") || LooksLikeToken("") {
		t.Fatal("LooksLikeToken misclassifies")
	}
}
