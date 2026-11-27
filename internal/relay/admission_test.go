package relay_test

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/admission"
	"github.com/thomas666-beast/heimisgard/internal/registry"
	"github.com/thomas666-beast/heimisgard/internal/relay"
	"github.com/thomas666-beast/heimisgard/internal/tunnel"
)

func hostOf(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Host
}

func privateRelay(t *testing.T) (*env, *admission.Signer, string) {
	t.Helper()
	signer, err := admission.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	e := setup(t, registry.Config{}, func(s *relay.Server) { s.Admission = signer.Verifier() })
	return e, signer, hostOf(t, e.url)
}

func wantRejected(t *testing.T, err error, code string) {
	t.Helper()
	if !errors.Is(err, tunnel.ErrRejected) || !strings.Contains(err.Error(), code) {
		t.Fatalf("want rejection %q, got %v", code, err)
	}
}

func TestPrivateRelayAdmission(t *testing.T) {
	e, signer, host := privateRelay(t)
	member := newID(t)
	other := newID(t)

	_, err := tunnel.Dial(ctx5(t), e.url, member, "Member", "")
	wantRejected(t, err, "admission_required")
	if !strings.Contains(err.Error(), member.ID()) {
		t.Fatalf("the rejection should tell the node its own ID: %v", err)
	}

	otherTok, _ := signer.Issue(host, other.ID(), time.Now().Add(time.Hour))
	_, err = tunnel.DialWithToken(ctx5(t), e.url, member, "Member", "", otherTok)
	wantRejected(t, err, "admission_denied")

	_, err = tunnel.DialWithToken(ctx5(t), e.url, member, "Member", "", "garbage")
	wantRejected(t, err, "admission_denied")

	wrongRelay, _ := signer.Issue("elsewhere.example.org", member.ID(), time.Now().Add(time.Hour))
	_, err = tunnel.DialWithToken(ctx5(t), e.url, member, "Member", "", wrongRelay)
	wantRejected(t, err, "admission_denied")

	if e.reg.Len() != 0 {
		t.Fatal("a rejected node was registered")
	}

	tok, _ := signer.Issue(host, member.ID(), time.Now().Add(time.Hour))
	ys, err := tunnel.DialWithToken(ctx5(t), e.url, member, "Member", "", tok)
	if err != nil {
		t.Fatalf("valid token rejected: %v", err)
	}
	t.Cleanup(func() { _ = ys.Close() })
	waitFor(t, "member online", func() bool { return e.reg.Len() == 1 })
}

func TestAdmissionExpiryDisconnectsNode(t *testing.T) {
	e, signer, host := privateRelay(t)
	n := newID(t)
	tok, err := signer.Issue(host, n.ID(), time.Now().Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	ys, err := tunnel.DialWithToken(ctx5(t), e.url, n, "Short", "", tok)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ys.Close() })
	waitFor(t, "node online", func() bool { return e.reg.Len() == 1 })
	waitFor(t, "node removed at token expiry", func() bool { return e.reg.Len() == 0 })

	_, err = tunnel.DialWithToken(ctx5(t), e.url, n, "Short", "", tok)
	wantRejected(t, err, "admission_expired")
}

func TestOpenRelayIgnoresTokens(t *testing.T) {
	e := setup(t, registry.Config{}, func(s *relay.Server) {})
	n := newID(t)
	ys, err := tunnel.DialWithToken(ctx5(t), e.url, n, "Open", "", "hmgadm1.whatever")
	if err != nil {
		t.Fatalf("open relay rejected a node: %v", err)
	}
	t.Cleanup(func() { _ = ys.Close() })
	waitFor(t, "node online", func() bool { return e.reg.Len() == 1 })
}
