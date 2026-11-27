package node

import (
	"context"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/admission"
	"github.com/thomas666-beast/heimisgard/internal/identity"
	"github.com/thomas666-beast/heimisgard/internal/nodeapi"
	"github.com/thomas666-beast/heimisgard/internal/registry"
	"github.com/thomas666-beast/heimisgard/internal/relay"
	"github.com/thomas666-beast/heimisgard/internal/store"
	"github.com/thomas666-beast/heimisgard/internal/tunnel"
)

func TestParseTokens(t *testing.T) {
	signer, _ := admission.GenerateKey()
	tok, err := signer.Issue("relay.example.org", strings.Repeat("a", 52), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	good := "# my relays\nhttps://relay.example.org  " + tok + "  # main\n\n"
	m, err := ParseTokens(strings.NewReader(good))
	if err != nil || m["wss://relay.example.org/_connect"] != tok {
		t.Fatalf("ParseTokens: %v %v", m, err)
	}
	for _, bad := range []string{
		"https://relay.example.org\n",
		"https://relay.example.org " + tok + " extra\n",
		"not-a-url " + tok + "\n",
		"https://relay.example.org not-a-token\n",
	} {
		if _, err := ParseTokens(strings.NewReader(bad)); err == nil {
			t.Errorf("ParseTokens accepted %q", bad)
		}
	}
}

func TestLoadTokensMissingFile(t *testing.T) {
	m, err := LoadTokens(filepath.Join(t.TempDir(), "relay-tokens"))
	if err != nil || len(m) != 0 {
		t.Fatalf("missing file: %v %v", m, err)
	}
	path := filepath.Join(t.TempDir(), "relay-tokens")
	if err := os.WriteFile(path, []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadTokens(path); err == nil {
		t.Fatal("corrupt token file accepted")
	}
}

func startPrivateRelay(t *testing.T, v *admission.Verifier) *relayEnv {
	t.Helper()
	reg := registry.New(registry.Config{TTL: 5 * time.Second})
	srv := &relay.Server{Registry: reg, HeartbeatInterval: 20 * time.Millisecond, Admission: v}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &relayEnv{reg: reg, base: ts.URL}
}

func startNodeWith(t *testing.T, id *identity.Identity, name string, tokens map[string]string, relays ...string) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SetProfile(name, "desc", ""); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = Run(ctx, Config{
			Relays: relays, Identity: id, Store: st, Handler: nodeapi.New(st).Handler(),
			RelayTokens: tokens,
			MinBackoff:  10 * time.Millisecond, MaxBackoff: 40 * time.Millisecond,
		})
	}()
	t.Cleanup(func() { cancel(); <-done })
}

func TestNodeUsesTokenForPrivateRelay(t *testing.T) {
	signer, err := admission.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	r := startPrivateRelay(t, signer.Verifier())
	u, _ := url.Parse(r.base)

	member, _ := identity.Generate()
	tok, err := signer.Issue(u.Host, member.ID(), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	connect, _ := tunnel.ConnectURL(r.base)
	startNodeWith(t, member, "Member", map[string]string{connect: tok}, r.base)

	outsider, _ := identity.Generate()
	startNodeWith(t, outsider, "Outsider", nil, r.base)

	waitFor(t, "member online", func() bool { return online(r, member.ID()) })
	time.Sleep(300 * time.Millisecond)
	if online(r, outsider.ID()) {
		t.Fatal("a node without a token joined a private relay")
	}
	var dir struct{ Nodes []struct{ ID string } }
	getJSON(t, r.base+"/api/nodes", &dir)
	if len(dir.Nodes) != 1 || dir.Nodes[0].ID != member.ID() {
		t.Fatalf("directory: %+v", dir)
	}
}
