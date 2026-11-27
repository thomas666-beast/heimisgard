package node

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/identity"
	"github.com/thomas666-beast/heimisgard/internal/nodeapi"
	"github.com/thomas666-beast/heimisgard/internal/registry"
	"github.com/thomas666-beast/heimisgard/internal/relay"
	"github.com/thomas666-beast/heimisgard/internal/store"
)

type relayEnv struct {
	reg  *registry.Registry
	base string
}

func startRelay(t *testing.T) *relayEnv {
	t.Helper()
	reg := registry.New(registry.Config{TTL: 5 * time.Second})
	srv := &relay.Server{Registry: reg, HeartbeatInterval: 20 * time.Millisecond}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &relayEnv{reg: reg, base: ts.URL}
}

type nodeEnv struct {
	id   *identity.Identity
	st   *store.Store
	stop func()
	sig  *Signal
}

func startNode(t *testing.T, name string, relays ...string) *nodeEnv {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SetProfile(name, "desc", ""); err != nil {
		t.Fatal(err)
	}
	id, err := identity.Generate()
	if err != nil {
		t.Fatal(err)
	}
	sig := NewSignal()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Config{
			Relays: relays, Identity: id, Store: st, Handler: nodeapi.New(st).Handler(),
			Refresh:    sig,
			MinBackoff: 10 * time.Millisecond, MaxBackoff: 40 * time.Millisecond,
		})
	}()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Error("Run did not stop")
			}
		})
	}
	t.Cleanup(stop)
	return &nodeEnv{id: id, st: st, stop: stop, sig: sig}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func getJSON(t *testing.T, url string, v any) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("%s: %d %s", url, resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, v); err != nil {
		t.Fatalf("bad json %q: %v", body, err)
	}
}

func online(r *relayEnv, id string) bool {
	_, _, ok := r.reg.Lookup(id)
	return ok
}

func TestNodeServesAPIThroughRelay(t *testing.T) {
	r := startRelay(t)
	n := startNode(t, "Heimr Hall", r.base)
	waitFor(t, "node online", func() bool { return online(r, n.id.ID()) })

	var prof struct{ Name string }
	getJSON(t, r.base+"/"+n.id.ID()+"/api/profile", &prof)
	if prof.Name != "Heimr Hall" {
		t.Fatalf("profile via relay: %+v", prof)
	}
	var dir struct{ Nodes []struct{ ID, Name string } }
	getJSON(t, r.base+"/api/nodes", &dir)
	if len(dir.Nodes) != 1 || dir.Nodes[0].Name != "Heimr Hall" {
		t.Fatalf("directory: %+v", dir)
	}
}

func TestNodeJoinsMultipleRelays(t *testing.T) {
	r1, r2 := startRelay(t), startRelay(t)
	n := startNode(t, "Multi", r1.base, r2.base, r1.base)
	waitFor(t, "online on both", func() bool { return online(r1, n.id.ID()) && online(r2, n.id.ID()) })
	for _, r := range []*relayEnv{r1, r2} {
		var prof struct{ Name string }
		getJSON(t, r.base+"/"+n.id.ID()+"/api/profile", &prof)
		if prof.Name != "Multi" {
			t.Fatalf("profile via %s: %+v", r.base, prof)
		}
	}
}

func TestNodeReconnectsAndRefreshesProfile(t *testing.T) {
	r := startRelay(t)
	n := startNode(t, "Before", r.base)
	waitFor(t, "node online", func() bool { return online(r, n.id.ID()) })
	first, sess, _ := r.reg.Lookup(n.id.ID())

	if err := n.st.SetProfile("After", "desc", ""); err != nil {
		t.Fatal(err)
	}
	_ = sess.Close()
	waitFor(t, "reconnected with new profile", func() bool {
		info, _, ok := r.reg.Lookup(n.id.ID())
		return ok && info.Name == "After" && !info.Since.Equal(first.Since)
	})
	var prof struct{ Name string }
	getJSON(t, r.base+"/"+n.id.ID()+"/api/profile", &prof)
	if prof.Name != "After" {
		t.Fatalf("after reconnect: %+v", prof)
	}
}

func TestProfileRefreshReconnectsImmediately(t *testing.T) {
	r := startRelay(t)
	n := startNode(t, "Before", r.base)
	waitFor(t, "node online", func() bool { return online(r, n.id.ID()) })

	if err := n.st.SetProfile("After", "desc", ""); err != nil {
		t.Fatal(err)
	}
	n.sig.Trigger()
	waitFor(t, "directory shows the new name", func() bool {
		info, _, ok := r.reg.Lookup(n.id.ID())
		return ok && info.Name == "After"
	})
}

func TestRunStopsOnCancelAndNodeGoesOffline(t *testing.T) {
	r := startRelay(t)
	n := startNode(t, "Stopper", r.base)
	waitFor(t, "node online", func() bool { return online(r, n.id.ID()) })
	n.stop()
	waitFor(t, "node offline", func() bool { return r.reg.Len() == 0 })
}

func TestRunRejectsBadConfig(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, _ := identity.Generate()
	h := nodeapi.New(st).Handler()
	bad := []Config{
		{Identity: id, Store: st, Handler: h},
		{Relays: []string{"ftp://x"}, Identity: id, Store: st, Handler: h},
		{Relays: []string{"127.0.0.1:8080"}, Identity: id, Store: st, Handler: h},
		{Relays: []string{"http://127.0.0.1:1"}, Store: st, Handler: h},
		{Relays: []string{"http://127.0.0.1:1"}, Identity: id, Handler: h},
		{Relays: []string{"http://127.0.0.1:1"}, Identity: id, Store: st},
	}
	for i, c := range bad {
		if err := Run(context.Background(), c); err == nil {
			t.Errorf("config %d: expected error", i)
		}
	}
}

func TestBackoffHelpers(t *testing.T) {
	d := 10 * time.Millisecond
	max := 50 * time.Millisecond
	for _, want := range []time.Duration{20, 40, 50, 50} {
		d = nextBackoff(d, max)
		if d != want*time.Millisecond {
			t.Fatalf("nextBackoff = %v, want %v", d, want*time.Millisecond)
		}
	}
	for i := 0; i < 200; i++ {
		j := jitter(100 * time.Millisecond)
		if j < 50*time.Millisecond || j > 100*time.Millisecond {
			t.Fatalf("jitter out of range: %v", j)
		}
	}
}
