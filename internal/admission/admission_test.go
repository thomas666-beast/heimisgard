package admission

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var (
	nodeA = strings.Repeat("a", 52)
	nodeB = strings.Repeat("b", 52)
	aud   = "relay.example.org"
)

func newPair(t *testing.T) (*Signer, *Verifier) {
	t.Helper()
	s, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	return s, s.Verifier()
}

func TestIssueAndVerify(t *testing.T) {
	s, v := newPair(t)
	tok, err := s.Issue(aud, nodeA, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Verify(tok, aud, nodeA, time.Now()); err != nil {
		t.Fatalf("valid token rejected: %v", err)
	}
}

func TestVerifyRejects(t *testing.T) {
	s, v := newPair(t)
	_, otherV := newPair(t)
	tok, _ := s.Issue(aud, nodeA, time.Now().Add(time.Hour))

	cases := []struct {
		name string
		v    *Verifier
		tok  string
		aud  string
		node string
		now  time.Time
		want error
	}{
		{"other node", v, tok, aud, nodeB, time.Now(), ErrSignature},
		{"other relay", v, tok, "evil.example.org", nodeA, time.Now(), ErrSignature},
		{"other operator", otherV, tok, aud, nodeA, time.Now(), ErrSignature},
		{"expired", v, tok, aud, nodeA, time.Now().Add(2 * time.Hour), ErrExpired},
		{"empty", v, "", aud, nodeA, time.Now(), ErrFormat},
		{"no prefix", v, "garbage", aud, nodeA, time.Now(), ErrFormat},
		{"bad base64", v, tokenPrefix + "!!!", aud, nodeA, time.Now(), ErrFormat},
		{"too short", v, tokenPrefix + "AAAA", aud, nodeA, time.Now(), ErrFormat},
		{"too long", v, tokenPrefix + strings.Repeat("A", 500), aud, nodeA, time.Now(), ErrFormat},
	}
	for _, c := range cases {
		if err := c.v.Verify(c.tok, c.aud, c.node, c.now); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}

func TestExtendingExpiryBreaksSignature(t *testing.T) {
	s, v := newPair(t)
	tok, _ := s.Issue(aud, nodeA, time.Now().Add(time.Hour))
	raw, err := enc.DecodeString(strings.TrimPrefix(tok, tokenPrefix))
	if err != nil {
		t.Fatal(err)
	}
	binary.BigEndian.PutUint64(raw[:8], uint64(time.Now().Add(1000*time.Hour).Unix()))
	forged := tokenPrefix + enc.EncodeToString(raw)
	if err := v.Verify(forged, aud, nodeA, time.Now()); !errors.Is(err, ErrSignature) {
		t.Fatalf("forged expiry accepted: %v", err)
	}
}

func TestIssueValidatesInputs(t *testing.T) {
	s, _ := newPair(t)
	future := time.Now().Add(time.Hour)
	if _, err := s.Issue(aud, "not-an-id", future); err == nil {
		t.Error("bad node id accepted")
	}
	for _, bad := range []string{"", "has space", "new\nline"} {
		if _, err := s.Issue(bad, nodeA, future); err == nil {
			t.Errorf("audience %q accepted", bad)
		}
	}
	if _, err := s.Issue(aud, nodeA, time.Now().Add(-time.Hour)); err == nil {
		t.Error("past expiry accepted")
	}
}

func TestKeySerialisation(t *testing.T) {
	s, v := newPair(t)
	s2, err := ParseSigner(s.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	v2, err := ParseVerifier(v.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	tok, _ := s2.Issue(aud, nodeA, time.Now().Add(time.Hour))
	if err := v2.Verify(tok, aud, nodeA, time.Now()); err != nil {
		t.Fatalf("round-tripped keys do not work together: %v", err)
	}
	for _, bad := range []string{"", "x", secretPrefix + "!!", secretPrefix + "AAAA"} {
		if _, err := ParseSigner(bad); err == nil {
			t.Errorf("ParseSigner(%q) accepted", bad)
		}
	}
	if _, err := ParseVerifier(s.Marshal()); err == nil {
		t.Error("a secret key was accepted as a public key")
	}
}

func TestSignerNeverPrintsSecret(t *testing.T) {
	s, _ := newPair(t)
	out := fmt.Sprintf("%v %+v %s", s, s, s)
	if strings.Contains(out, secretPrefix) || strings.Contains(out, s.Marshal()[len(secretPrefix):]) {
		t.Fatalf("secret leaked in formatted output: %s", out)
	}
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	s, v := newPair(t)
	keyPath, pubPath := filepath.Join(dir, "a.key"), filepath.Join(dir, "a.pub")
	if err := SaveSigner(keyPath, s); err != nil {
		t.Fatal(err)
	}
	if err := SaveVerifier(pubPath, v); err != nil {
		t.Fatal(err)
	}
	if err := SaveSigner(keyPath, s); err == nil {
		t.Fatal("existing key file was overwritten")
	}
	if _, err := LoadSigner(keyPath); err != nil {
		t.Fatalf("LoadSigner: %v", err)
	}
	if _, err := LoadVerifier(pubPath); err != nil {
		t.Fatalf("LoadVerifier: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(keyPath, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSigner(keyPath); err == nil {
			t.Fatal("world-readable secret key was accepted")
		}
	}
}
