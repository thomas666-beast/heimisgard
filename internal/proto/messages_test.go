package proto

import (
	"bytes"
	"strings"
	"testing"

	"github.com/thomas666-beast/heimisgard/internal/identity"
)

const aud = "relay.example:8080"

func newID(t *testing.T) *identity.Identity {
	t.Helper()
	i, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func newChallenge(t *testing.T) Challenge {
	t.Helper()
	c, err := NewChallenge()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestChallengeUnique(t *testing.T) {
	a, b := newChallenge(t), newChallenge(t)
	if len(a.Nonce) != NonceSize || bytes.Equal(a.Nonce, b.Nonce) {
		t.Fatal("nonce wrong size or not unique")
	}
}

func TestHandshakeHappyPath(t *testing.T) {
	n := newID(t)
	ch := newChallenge(t)
	h, err := NewHello(n, aud, ch, "Odin's Hall", "Tutorials and videos")
	if err != nil {
		t.Fatal(err)
	}
	id, err := VerifyHello(aud, ch, h)
	if err != nil {
		t.Fatal(err)
	}
	if id != n.ID() {
		t.Fatalf("id mismatch: %s vs %s", id, n.ID())
	}
}

func TestHandshakeWireRoundTrip(t *testing.T) {
	n := newID(t)
	ch := newChallenge(t)
	raw, _ := Encode(ch)
	ch2, err := DecodeChallenge(raw)
	if err != nil {
		t.Fatal(err)
	}
	h, _ := NewHello(n, aud, ch2, "Node", "")
	raw, _ = Encode(h)
	h2, err := DecodeHello(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyHello(aud, ch, h2); err != nil {
		t.Fatal(err)
	}
}

func TestRejectWrongAudience(t *testing.T) {
	n := newID(t)
	ch := newChallenge(t)
	h, _ := NewHello(n, "other-relay:1", ch, "Node", "")
	if _, err := VerifyHello(aud, ch, h); err != ErrSignature {
		t.Fatalf("want ErrSignature, got %v", err)
	}
}

func TestRejectReplayWithNewChallenge(t *testing.T) {
	n := newID(t)
	old := newChallenge(t)
	h, _ := NewHello(n, aud, old, "Node", "")
	if _, err := VerifyHello(aud, newChallenge(t), h); err != ErrSignature {
		t.Fatalf("want ErrSignature, got %v", err)
	}
}

func TestRejectTamperedSignature(t *testing.T) {
	n := newID(t)
	ch := newChallenge(t)
	h, _ := NewHello(n, aud, ch, "Node", "")
	h.Signature[0] ^= 0xff
	if _, err := VerifyHello(aud, ch, h); err != ErrSignature {
		t.Fatalf("want ErrSignature, got %v", err)
	}
}

func TestRejectSignatureFromOtherKey(t *testing.T) {
	a, b := newID(t), newID(t)
	ch := newChallenge(t)
	h, _ := NewHello(a, aud, ch, "Node", "")
	h.PublicKey = b.PublicKey()
	if _, err := VerifyHello(aud, ch, h); err != ErrSignature {
		t.Fatalf("want ErrSignature, got %v", err)
	}
}

func TestRejectBadPublicKey(t *testing.T) {
	n := newID(t)
	ch := newChallenge(t)
	h, _ := NewHello(n, aud, ch, "Node", "")
	h.PublicKey = h.PublicKey[:5]
	if _, err := VerifyHello(aud, ch, h); err != ErrPublicKey {
		t.Fatalf("want ErrPublicKey, got %v", err)
	}
}

func TestRejectVersionAndType(t *testing.T) {
	n := newID(t)
	ch := newChallenge(t)
	h, _ := NewHello(n, aud, ch, "Node", "")
	bad := h
	bad.Version = 99
	if _, err := VerifyHello(aud, ch, bad); err != ErrVersion {
		t.Fatalf("want ErrVersion, got %v", err)
	}
	bad = h
	bad.Type = "nope"
	if _, err := VerifyHello(aud, ch, bad); err != ErrType {
		t.Fatalf("want ErrType, got %v", err)
	}
}

func TestNewHelloRejectsBadChallenge(t *testing.T) {
	n := newID(t)
	ch := newChallenge(t)
	ch.Nonce = ch.Nonce[:4]
	if _, err := NewHello(n, aud, ch, "Node", ""); err != ErrNonce {
		t.Fatalf("want ErrNonce, got %v", err)
	}
}

func TestValidateProfile(t *testing.T) {
	cases := []struct {
		name, desc string
		want       error
	}{
		{"Heimr", "ok", nil},
		{"Þórr's hall", "line1\nline2\ttab", nil},
		{"", "x", ErrName},
		{"   ", "x", ErrName},
		{strings.Repeat("a", MaxNameRunes+1), "", ErrName},
		{"bad\x00name", "", ErrName},
		{"bad\nname", "", ErrName},
		{"ok", strings.Repeat("d", MaxDescriptionRunes+1), ErrDescription},
		{"ok", "bad\x00desc", ErrDescription},
		{"\xff\xfe", "", ErrName},
	}
	for _, c := range cases {
		if got := ValidateProfile(c.name, c.desc); got != c.want {
			t.Errorf("ValidateProfile(%q,%q) = %v, want %v", c.name, c.desc, got, c.want)
		}
	}
}

func TestDecodeStrict(t *testing.T) {
	if _, err := DecodeHello([]byte(`{"type":"hello","evil":1}`)); err == nil {
		t.Fatal("unknown field accepted")
	}
	if _, err := DecodeHello([]byte(`{"type":"hello"}{"type":"hello"}`)); err == nil {
		t.Fatal("trailing data accepted")
	}
	if _, err := DecodeHello([]byte(`{"type":"welcome"}`)); err != ErrType {
		t.Fatalf("want ErrType, got %v", err)
	}
	if _, err := DecodeHello([]byte(`not json`)); err == nil {
		t.Fatal("garbage accepted")
	}
	big := bytes.Repeat([]byte("a"), MaxMessageSize+1)
	if _, err := DecodeHello(big); err != ErrTooLarge {
		t.Fatalf("want ErrTooLarge, got %v", err)
	}
}

func TestDecodeWelcome(t *testing.T) {
	raw, _ := Encode(Welcome{Type: TypeWelcome, ID: "abc"})
	w, err := DecodeWelcome(raw)
	if err != nil || w.ID != "abc" {
		t.Fatalf("got %+v, %v", w, err)
	}
}

func TestPeekType(t *testing.T) {
	if PeekType([]byte(`{"type":"welcome","id":"x"}`)) != TypeWelcome {
		t.Fatal("wrong type")
	}
	if PeekType([]byte(`garbage`)) != "" {
		t.Fatal("garbage should give empty type")
	}
}

func TestDecodeErrorMsg(t *testing.T) {
	raw, _ := Encode(ErrorMsg{Type: TypeError, Code: "c", Message: "m"})
	e, err := DecodeErrorMsg(raw)
	if err != nil || e.Code != "c" {
		t.Fatalf("got %+v, %v", e, err)
	}
	if _, err := DecodeErrorMsg([]byte(`{"type":"hello"}`)); err != ErrType {
		t.Fatalf("want ErrType, got %v", err)
	}
}
