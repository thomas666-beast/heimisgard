package relay_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/thomas666-beast/heimisgard/internal/registry"
)

type nodesPage struct {
	Nodes []registry.Info `json:"nodes"`
	Total int             `json:"total"`
	Next  *int            `json:"next"`
}

func TestNodesPaginationAndSearch(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})
	var firstID string
	for i := 1; i <= 5; i++ {
		id, _ := serveNode(t, e, fmt.Sprintf("node%d", i), h)
		if i == 1 {
			firstID = id
		}
	}
	fetch := func(q string) (*http.Response, nodesPage) {
		resp, body := get(t, "GET", e.base+"/api/nodes"+q, nil)
		var p nodesPage
		if resp.StatusCode == 200 {
			if err := json.Unmarshal(body, &p); err != nil {
				t.Fatalf("bad json %q: %v", body, err)
			}
		}
		return resp, p
	}

	_, p := fetch("?limit=2")
	if len(p.Nodes) != 2 || p.Total != 5 || p.Next == nil || *p.Next != 2 || p.Nodes[0].Name != "node1" {
		t.Fatalf("page 1: %+v", p)
	}
	_, p = fetch("?limit=2&offset=4")
	if len(p.Nodes) != 1 || p.Next != nil || p.Nodes[0].Name != "node5" {
		t.Fatalf("last page: %+v", p)
	}
	_, p = fetch("?q=NODE3")
	if len(p.Nodes) != 1 || p.Total != 1 || p.Nodes[0].Name != "node3" {
		t.Fatalf("search: %+v", p)
	}
	_, p = fetch("?limit=1000")
	if len(p.Nodes) != 5 || p.Next != nil {
		t.Fatalf("clamped limit: %+v", p)
	}
	_, p = fetch("?offset=99")
	if len(p.Nodes) != 0 || p.Total != 5 || p.Next != nil {
		t.Fatalf("offset past end: %+v", p)
	}
	for _, q := range []string{"?limit=0", "?limit=-1", "?limit=abc", "?offset=-1", "?offset=x"} {
		if resp, _ := fetch(q); resp.StatusCode != 400 {
			t.Errorf("%s: want 400, got %d", q, resp.StatusCode)
		}
	}

	resp, _ := fetch("")
	if resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal("directory is missing CORS header")
	}
	resp, _ = get(t, "GET", e.base+"/"+firstID+"/x", nil)
	if resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatal("proxied response is missing CORS header")
	}
}
