package relay

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/identity"
	"github.com/thomas666-beast/heimisgard/internal/registry"
)

const (
	defaultNodesLimit = 24
	maxNodesLimit     = 100
	maxQueryLen       = 100
)

func nodesPaging(r *http.Request) (limit, offset int, ok bool) {
	limit = defaultNodesLimit
	q := r.URL.Query()
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return 0, 0, false
		}
		limit = n
		if limit > maxNodesLimit {
			limit = maxNodesLimit
		}
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return 0, 0, false
		}
		offset = n
	}
	return limit, offset, true
}

func (s *Server) handleNodes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	limit, offset, ok := nodesPaging(r)
	query := r.URL.Query().Get("q")
	if !ok || len(query) > maxQueryLen {
		http.Error(w, "invalid paging or query", http.StatusBadRequest)
		return
	}
	items, total := s.Registry.Page(offset, limit, query)
	var next *int
	if end := offset + len(items); end < total {
		next = &end
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Nodes []registry.Info `json:"nodes"`
		Total int             `json:"total"`
		Next  *int            `json:"next"`
	}{Nodes: items, Total: total, Next: next})
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if a, ok := assets[r.URL.Path]; ok {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		serveAsset(w, r, a)
		return
	}
	id, rest, ok := splitNodePath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if rest == "" {
		target := "/" + id + "/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusTemporaryRedirect)
		return
	}
	_, sess, found := s.Registry.Lookup(id)
	if !found {
		http.Error(w, "node offline or unknown", http.StatusNotFound)
		return
	}
	op, ok := sess.(Opener)
	if !ok {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if s.gate != nil {
		release, ok := s.gate.Acquire(id)
		if !ok {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "node is busy", http.StatusServiceUnavailable)
			return
		}
		defer release()
	}
	s.newProxy(id, op, rest).ServeHTTP(w, r)
}

// splitNodePath splits "/<id>/rest" into the id and a cleaned "/rest".
// rest is "" when there is no slash after the id.
func splitNodePath(p string) (id, rest string, ok bool) {
	p = strings.TrimPrefix(p, "/")
	id, rest, hasRest := strings.Cut(p, "/")
	if !identity.ValidID(id) {
		return "", "", false
	}
	if !hasRest {
		return id, "", true
	}
	rest = "/" + rest
	trailing := strings.HasSuffix(rest, "/")
	rest = path.Clean(rest)
	if trailing && rest != "/" {
		rest += "/"
	}
	return id, rest, true
}

func (s *Server) newProxy(id string, op Opener, rest string) *httputil.ReverseProxy {
	tr := &http.Transport{
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: 15 * time.Second,
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return op.Open()
		},
	}
	return &httputil.ReverseProxy{
		Transport: tr,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&url.URL{Scheme: "http", Host: "node"})
			pr.Out.URL.Path = rest
			pr.Out.URL.RawPath = ""
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Authorization")
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Header.Del("Set-Cookie")
			resp.Header.Del("Access-Control-Allow-Credentials")
			resp.Header.Set("Access-Control-Allow-Origin", "*")
			resp.Header.Set("X-Content-Type-Options", "nosniff")
			resp.Header.Set("Content-Security-Policy", "sandbox")
			if s.bw != nil && resp.Request != nil {
				resp.Body = &throttledBody{
					rc:   resp.Body,
					ctx:  resp.Request.Context(),
					take: func(n int) time.Duration { return s.bw.Reserve(id, float64(n)) },
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "node unreachable", http.StatusBadGateway)
		},
	}
}
