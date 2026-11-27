package relay_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"

	"github.com/thomas666-beast/heimisgard/internal/identity"
	"github.com/thomas666-beast/heimisgard/internal/proto"
	"github.com/thomas666-beast/heimisgard/internal/registry"
	"github.com/thomas666-beast/heimisgard/internal/relay"
	"github.com/thomas666-beast/heimisgard/internal/tunnel"
)

type env struct {
	srv  *relay.Server
	reg  *registry.Registry
	url  string
	base string
}

func setup(t *testing.T, regCfg registry.Config, mutate func(*relay.Server)) *env {
	t.Helper()
	if regCfg.TTL == 0 {
		regCfg.TTL = 5 * time.Second
	}
	reg := registry.New(regCfg)
	srv := &relay.Server{
		Registry:          reg,
		HeartbeatInterval: 20 * time.Millisecond,
		HandshakeTimeout:  time.Second,
	}
	if mutate != nil {
		mutate(srv)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &env{srv: srv, reg: reg, url: "ws" + strings.TrimPrefix(ts.URL, "http") + relay.ConnectPath, base: ts.URL}
}

func newID(t *testing.T) *identity.Identity {
	t.Helper()
	i, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func ctx5(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func dial(t *testing.T, url string, id *identity.Identity, name string) *yamux.Session {
	t.Helper()
	ys, err := tunnel.Dial(ctx5(t), url, id, name, "desc")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = ys.Close() })
	return ys
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func TestNodeConnectsAndIsListed(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	n := newID(t)
	dial(t, e.url, n, "Odin's Hall")
	waitFor(t, "node listed", func() bool { return e.reg.Len() == 1 })
	got := e.reg.List()[0]
	if got.ID != n.ID() || got.Name != "Odin's Hall" {
		t.Fatalf("unexpected info: %+v", got)
	}
}

func TestHTTPOverTunnel(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	n := newID(t)
	ys := dial(t, e.url, n, "Node")

	mux := http.NewServeMux()
	mux.HandleFunc("/hi", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello from node")
	})
	go func() { _ = http.Serve(ys, mux) }()

	waitFor(t, "node listed", func() bool { return e.reg.Len() == 1 })
	_, sess, ok := e.reg.Lookup(n.ID())
	if !ok {
		t.Fatal("lookup failed")
	}
	op, ok := sess.(relay.Opener)
	if !ok {
		t.Fatal("session is not an Opener")
	}
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				return op.Open()
			},
		},
	}
	resp, err := client.Get("http://node/hi")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "hello from node" {
		t.Fatalf("unexpected body %q", body)
	}
}

func TestDisconnectUnregisters(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	ys := dial(t, e.url, newID(t), "Node")
	waitFor(t, "node listed", func() bool { return e.reg.Len() == 1 })
	_ = ys.Close()
	waitFor(t, "node removed", func() bool { return e.reg.Len() == 0 })
}

func TestReconnectReplacesOldSession(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	n := newID(t)
	first := dial(t, e.url, n, "Node")
	waitFor(t, "first listed", func() bool { return e.reg.Len() == 1 })
	dial(t, e.url, n, "Node v2")
	select {
	case <-first.CloseChan():
	case <-time.After(2 * time.Second):
		t.Fatal("old session was not closed")
	}
	waitFor(t, "replaced", func() bool {
		l := e.reg.List()
		return len(l) == 1 && l[0].Name == "Node v2"
	})
}

func TestHeartbeatKeepsNodeAlive(t *testing.T) {
	e := setup(t, registry.Config{TTL: 150 * time.Millisecond}, func(s *relay.Server) {
		s.HeartbeatInterval = 30 * time.Millisecond
	})
	dial(t, e.url, newID(t), "Node")
	waitFor(t, "node listed", func() bool { return e.reg.Len() == 1 })
	time.Sleep(500 * time.Millisecond)
	if e.reg.Len() != 1 {
		t.Fatal("heartbeat did not keep node alive past TTL")
	}
}

func TestMaxNodesClosesExtraSession(t *testing.T) {
	e := setup(t, registry.Config{Max: 1}, nil)
	dial(t, e.url, newID(t), "A")
	waitFor(t, "A listed", func() bool { return e.reg.Len() == 1 })
	b := dial(t, e.url, newID(t), "B")
	select {
	case <-b.CloseChan():
	case <-time.After(2 * time.Second):
		t.Fatal("extra node session was not closed")
	}
	if e.reg.Len() != 1 {
		t.Fatalf("want 1 node, got %d", e.reg.Len())
	}
}

func TestDialRejectedOnAudienceMismatch(t *testing.T) {
	e := setup(t, registry.Config{}, func(s *relay.Server) { s.Audience = "other.example" })
	_, err := tunnel.Dial(ctx5(t), e.url, newID(t), "Node", "")
	if !errors.Is(err, tunnel.ErrRejected) || !strings.Contains(err.Error(), "auth_failed") {
		t.Fatalf("want rejected/auth_failed, got %v", err)
	}
	if e.reg.Len() != 0 {
		t.Fatal("rejected node was registered")
	}
}

func TestDialRejectsBadURL(t *testing.T) {
	for _, u := range []string{"ftp://x", "ws://", "::bad"} {
		if _, err := tunnel.Dial(ctx5(t), u, newID(t), "N", ""); err == nil {
			t.Fatalf("expected error for %q", u)
		}
	}
}

func rawHandshake(t *testing.T, url string) (*websocket.Conn, proto.Challenge) {
	t.Helper()
	c, _, err := websocket.Dial(ctx5(t), url, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	_, data, err := c.Read(ctx5(t))
	if err != nil {
		t.Fatal(err)
	}
	ch, err := proto.DecodeChallenge(data)
	if err != nil {
		t.Fatal(err)
	}
	return c, ch
}

func TestRelayRejectsWrongSignature(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	c, ch := rawHandshake(t, e.url)
	h, err := proto.NewHello(newID(t), "wrong-audience", ch, "Evil", "")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := proto.Encode(h)
	if err := c.Write(ctx5(t), websocket.MessageText, raw); err != nil {
		t.Fatal(err)
	}
	_, data, err := c.Read(ctx5(t))
	if err != nil {
		t.Fatal(err)
	}
	em, err := proto.DecodeErrorMsg(data)
	if err != nil || em.Code != "auth_failed" {
		t.Fatalf("got %+v, %v", em, err)
	}
	if e.reg.Len() != 0 {
		t.Fatal("node registered despite bad signature")
	}
}

func TestRelayRejectsGarbageHello(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	c, _ := rawHandshake(t, e.url)
	if err := c.Write(ctx5(t), websocket.MessageText, []byte("nope")); err != nil {
		t.Fatal(err)
	}
	_, data, err := c.Read(ctx5(t))
	if err != nil {
		t.Fatal(err)
	}
	em, err := proto.DecodeErrorMsg(data)
	if err != nil || em.Code != "bad_hello" {
		t.Fatalf("got %+v, %v", em, err)
	}
}

func TestHandshakeTimeoutDropsSilentClient(t *testing.T) {
	e := setup(t, registry.Config{}, func(s *relay.Server) { s.HandshakeTimeout = 100 * time.Millisecond })
	c, _ := rawHandshake(t, e.url)
	start := time.Now()
	if _, _, err := c.Read(ctx5(t)); err == nil {
		t.Fatal("expected connection to be dropped")
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("silent client was kept too long")
	}
}
