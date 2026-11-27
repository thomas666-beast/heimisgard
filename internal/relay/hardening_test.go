package relay_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/ban"
	"github.com/thomas666-beast/heimisgard/internal/limit"
	"github.com/thomas666-beast/heimisgard/internal/registry"
	"github.com/thomas666-beast/heimisgard/internal/relay"
	"github.com/thomas666-beast/heimisgard/internal/tunnel"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func TestRequestRateLimitPerClientIP(t *testing.T) {
	clk := &fakeClock{t: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}
	e := setup(t, registry.Config{}, func(s *relay.Server) {
		s.TrustProxy = true
		s.RequestLimiter = limit.New(limit.Config{Rate: 1, Burst: 3, Now: clk.now})
	})
	hit := func(ip string) *http.Response {
		resp, _ := get(t, "GET", e.base+"/api/nodes", map[string]string{"X-Forwarded-For": ip})
		return resp
	}
	for i := 0; i < 3; i++ {
		if resp := hit("1.1.1.1"); resp.StatusCode != 200 {
			t.Fatalf("burst request %d: %d", i, resp.StatusCode)
		}
	}
	resp := hit("1.1.1.1")
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("over the limit: %d %v", resp.StatusCode, resp.Header)
	}
	if resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal("429 must carry CORS so browsers can read it")
	}
	if resp := hit("2.2.2.2"); resp.StatusCode != 200 {
		t.Fatalf("other client was limited: %d", resp.StatusCode)
	}
	clk.advance(time.Second)
	if resp := hit("1.1.1.1"); resp.StatusCode != 200 {
		t.Fatalf("after refill: %d", resp.StatusCode)
	}
	if resp := hit("1.1.1.1"); resp.StatusCode != 429 {
		t.Fatalf("second request after one token: %d", resp.StatusCode)
	}
}

func TestConnectRateLimit(t *testing.T) {
	e := setup(t, registry.Config{}, func(s *relay.Server) {
		s.ConnectLimiter = limit.New(limit.Config{Rate: 0.001, Burst: 1})
	})
	dial(t, e.url, newID(t), "First")
	_, err := tunnel.Dial(ctx5(t), e.url, newID(t), "Second", "")
	if err == nil || errors.Is(err, tunnel.ErrRejected) {
		t.Fatalf("second connect should be refused at the HTTP level, got %v", err)
	}
}

func TestNodeConcurrentStreamLimit(t *testing.T) {
	e := setup(t, registry.Config{}, func(s *relay.Server) { s.NodeStreams = 2 })
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	t.Cleanup(free)

	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			started <- struct{}{}
			<-release
		}
		_, _ = io.WriteString(w, "ok")
	})
	id, _ := serveNode(t, e, "Node", h)

	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if resp, err := http.Get(e.base + "/" + id + "/slow"); err == nil {
				resp.Body.Close()
			}
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("slow requests did not start")
		}
	}
	resp, _ := get(t, "GET", e.base+"/"+id+"/fast", nil)
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") == "" {
		t.Fatalf("third request: %d %v", resp.StatusCode, resp.Header)
	}
	free()
	wg.Wait()
	if resp, _ := get(t, "GET", e.base+"/"+id+"/fast", nil); resp.StatusCode != 200 {
		t.Fatalf("after release: %d", resp.StatusCode)
	}
}

func TestNodeBandwidthCap(t *testing.T) {
	e := setup(t, registry.Config{}, func(s *relay.Server) { s.NodeBytesPerSec = 200 << 10 })
	data := bytes.Repeat([]byte("x"), 300<<10)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "f.bin", time.Time{}, bytes.NewReader(data))
	})
	id, _ := serveNode(t, e, "Node", h)

	start := time.Now()
	resp, body := get(t, "GET", e.base+"/"+id+"/f.bin", nil)
	elapsed := time.Since(start)
	if resp.StatusCode != 200 || !bytes.Equal(body, data) {
		t.Fatalf("body mismatch: %d, %d bytes", resp.StatusCode, len(body))
	}
	// 200 KiB burst, then 100 KiB at 200 KiB/s is about 0.5s.
	if elapsed < 350*time.Millisecond {
		t.Fatalf("download finished in %v, the cap is not applied", elapsed)
	}
}

func TestBannedNodesAreEvictedAndRejected(t *testing.T) {
	list := ban.New()
	e := setup(t, registry.Config{}, func(s *relay.Server) { s.Ban = list })
	n := newID(t)
	ys := dial(t, e.url, n, "Spammer")
	waitFor(t, "node online", func() bool { return e.reg.Len() == 1 })

	path := filepath.Join(t.TempDir(), "ban.txt")
	if err := os.WriteFile(path, []byte("# spam\n"+n.ID()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := list.Reload(path); err != nil || !changed {
		t.Fatalf("reload: %v %v", changed, err)
	}
	if got := e.srv.EvictBanned(); got != 1 {
		t.Fatalf("evicted %d nodes, want 1", got)
	}
	waitFor(t, "node offline", func() bool { return e.reg.Len() == 0 })
	select {
	case <-ys.CloseChan():
	case <-time.After(2 * time.Second):
		t.Fatal("node tunnel was not closed")
	}

	_, err := tunnel.Dial(ctx5(t), e.url, n, "Spammer", "")
	if !errors.Is(err, tunnel.ErrRejected) || !strings.Contains(err.Error(), "banned") {
		t.Fatalf("banned node reconnect: %v", err)
	}
	if e.reg.Len() != 0 {
		t.Fatal("banned node was registered")
	}

	if err := os.WriteFile(path, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := list.Reload(path); err != nil {
		t.Fatal(err)
	}
	dial(t, e.url, n, "Spammer")
	waitFor(t, "unbanned node online", func() bool { return e.reg.Len() == 1 })
}

func TestNodeNamesAreSanitized(t *testing.T) {
	e := setup(t, registry.Config{}, func(s *relay.Server) {})
	n := newID(t)
	dial(t, e.url, n, "Evil\u202Eexe.txt")
	waitFor(t, "node online", func() bool { return e.reg.Len() == 1 })
	info, _, _ := e.reg.Lookup(n.ID())
	if info.Name != "Evilexe.txt" {
		t.Fatalf("name was not cleaned: %q", info.Name)
	}
}
