package relay_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/yamux"

	"github.com/thomas666-beast/heimisgard/internal/registry"
)

func serveNode(t *testing.T, e *env, name string, h http.Handler) (string, *yamux.Session) {
	t.Helper()
	n := newID(t)
	ys := dial(t, e.url, n, name)
	go func() { _ = http.Serve(ys, h) }()
	waitFor(t, "node registered", func() bool {
		_, _, ok := e.reg.Lookup(n.ID())
		return ok
	})
	return n.ID(), ys
}

func get(t *testing.T, method, url string, hdr map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	c := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func TestProxyBasic(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/hello", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "hi") })
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.URL.RawQuery) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "root:"+r.URL.Path) })
	id, _ := serveNode(t, e, "Node", mux)

	if resp, body := get(t, "GET", e.base+"/"+id+"/hello", nil); resp.StatusCode != 200 || string(body) != "hi" {
		t.Fatalf("hello: %d %q", resp.StatusCode, body)
	}
	if _, body := get(t, "GET", e.base+"/"+id+"/", nil); string(body) != "root:/" {
		t.Fatalf("root: %q", body)
	}
	if _, body := get(t, "GET", e.base+"/"+id+"/echo?x=1&y=2", nil); string(body) != "x=1&y=2" {
		t.Fatalf("query: %q", body)
	}
	if resp, _ := get(t, "HEAD", e.base+"/"+id+"/hello", nil); resp.StatusCode != 200 {
		t.Fatalf("head: %d", resp.StatusCode)
	}
}

func TestProxyRange(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	data := make([]byte, 1000)
	for i := range data {
		data[i] = byte(i)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "v.bin", time.Time{}, bytes.NewReader(data))
	})
	id, _ := serveNode(t, e, "Node", h)

	resp, body := get(t, "GET", e.base+"/"+id+"/v.bin", map[string]string{"Range": "bytes=10-19"})
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("want 206, got %d", resp.StatusCode)
	}
	if cr := resp.Header.Get("Content-Range"); cr != "bytes 10-19/1000" {
		t.Fatalf("Content-Range = %q", cr)
	}
	if !bytes.Equal(body, data[10:20]) {
		t.Fatal("range body mismatch")
	}
}

func TestProxyLargeBody(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	big := make([]byte, 5<<20)
	for i := range big {
		big[i] = byte(i * 7)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "big.bin", time.Time{}, bytes.NewReader(big))
	})
	id, _ := serveNode(t, e, "Node", h)
	resp, body := get(t, "GET", e.base+"/"+id+"/big.bin", nil)
	if resp.StatusCode != 200 || !bytes.Equal(body, big) {
		t.Fatalf("large body mismatch: status %d, %d bytes", resp.StatusCode, len(body))
	}
}

func TestProxyUnknownAndOfflineNodes(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	unknown := strings.Repeat("a", 52)
	if resp, _ := get(t, "GET", e.base+"/"+unknown+"/x", nil); resp.StatusCode != 404 {
		t.Fatalf("unknown node: %d", resp.StatusCode)
	}
	if resp, _ := get(t, "GET", e.base+"/not-an-id/x", nil); resp.StatusCode != 404 {
		t.Fatalf("invalid id: %d", resp.StatusCode)
	}

	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "up") })
	id, ys := serveNode(t, e, "Node", h)
	if resp, _ := get(t, "GET", e.base+"/"+id+"/x", nil); resp.StatusCode != 200 {
		t.Fatalf("online node: %d", resp.StatusCode)
	}
	_ = ys.Close()
	waitFor(t, "node offline", func() bool { return e.reg.Len() == 0 })
	if resp, _ := get(t, "GET", e.base+"/"+id+"/x", nil); resp.StatusCode != 404 {
		t.Fatalf("offline node: %d", resp.StatusCode)
	}
}

func TestProxyIsReadOnly(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	var hits int32
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&hits, 1) })
	id, _ := serveNode(t, e, "Node", h)
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		resp, _ := get(t, m, e.base+"/"+id+"/x", nil)
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s: want 405, got %d", m, resp.StatusCode)
		}
		if resp.Header.Get("Allow") != "GET, HEAD" {
			t.Fatalf("%s: bad Allow header %q", m, resp.Header.Get("Allow"))
		}
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatal("write request reached the node")
	}
}

func TestProxyRedirectsMissingSlash(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	id := strings.Repeat("a", 52)
	resp, _ := get(t, "GET", e.base+"/"+id, nil)
	if resp.StatusCode != http.StatusTemporaryRedirect || resp.Header.Get("Location") != "/"+id+"/" {
		t.Fatalf("got %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, _ = get(t, "GET", e.base+"/"+id+"?a=b", nil)
	if resp.Header.Get("Location") != "/"+id+"/?a=b" {
		t.Fatalf("query lost: %q", resp.Header.Get("Location"))
	}
}

func TestProxyIsolatesCookiesAndHardensResponses(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	seen := make(chan [2]string, 1)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- [2]string{r.Header.Get("Cookie"), r.Header.Get("Authorization")}
		w.Header().Set("Set-Cookie", "s=1")
		_, _ = io.WriteString(w, "ok")
	})
	id, _ := serveNode(t, e, "Node", h)

	resp, _ := get(t, "GET", e.base+"/"+id+"/x", map[string]string{"Cookie": "a=b", "Authorization": "Bearer secret"})
	select {
	case got := <-seen:
		if got[0] != "" || got[1] != "" {
			t.Fatalf("node saw credentials: %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("node never saw the request")
	}
	if resp.Header.Get("Set-Cookie") != "" {
		t.Fatal("Set-Cookie leaked to visitor")
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff")
	}
	if resp.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Fatal("missing CSP sandbox")
	}
}

func TestNodesAPI(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	type payload struct {
		Nodes []registry.Info `json:"nodes"`
	}
	read := func() (*http.Response, payload) {
		resp, body := get(t, "GET", e.base+"/api/nodes", nil)
		var p payload
		if err := json.Unmarshal(body, &p); err != nil {
			t.Fatalf("bad json %q: %v", body, err)
		}
		return resp, p
	}

	resp, p := read()
	if p.Nodes == nil || len(p.Nodes) != 0 {
		t.Fatalf("want empty list, got %+v", p.Nodes)
	}
	if resp.Header.Get("Content-Type") != "application/json" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("bad headers: %v", resp.Header)
	}

	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	serveNode(t, e, "Zed", h)
	serveNode(t, e, "alpha", h)
	_, p = read()
	if len(p.Nodes) != 2 || p.Nodes[0].Name != "alpha" || p.Nodes[1].Name != "Zed" {
		t.Fatalf("unexpected order: %+v", p.Nodes)
	}

	if resp, _ := get(t, "POST", e.base+"/api/nodes", nil); resp.StatusCode != 405 {
		t.Fatalf("POST /api/nodes: %d", resp.StatusCode)
	}
}

func TestRootPage(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	resp, body := get(t, "GET", e.base+"/", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(body), "Heimisgard") {
		t.Fatalf("root: %d %q", resp.StatusCode, body)
	}
	_ = fmt.Sprint()
}
