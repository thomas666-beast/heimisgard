package relay_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/thomas666-beast/heimisgard/internal/registry"
)

func TestWebAssets(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	files := map[string]string{
		"/":                    "text/html",
		"/assets/app.js":       "text/javascript",
		"/assets/directory.js": "text/javascript",
		"/assets/style.css":    "text/css",
	}
	for path, ctype := range files {
		resp, body := get(t, "GET", e.base+path, nil)
		if resp.StatusCode != 200 || len(body) == 0 || !strings.HasPrefix(resp.Header.Get("Content-Type"), ctype) {
			t.Fatalf("%s: %d %q (%d bytes)", path, resp.StatusCode, resp.Header.Get("Content-Type"), len(body))
		}
		etag := resp.Header.Get("ETag")
		if etag == "" {
			t.Fatalf("%s: no ETag", path)
		}
		again, _ := get(t, "GET", e.base+path, map[string]string{"If-None-Match": etag})
		if again.StatusCode != http.StatusNotModified {
			t.Fatalf("%s: want 304, got %d", path, again.StatusCode)
		}
	}

	resp, _ := get(t, "GET", e.base+"/", nil)
	csp := resp.Header.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP is missing %q: %s", want, csp)
		}
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("missing security headers: %v", resp.Header)
	}
	if resp, _ := get(t, "POST", e.base+"/", nil); resp.StatusCode != 405 {
		t.Fatalf("POST /: %d", resp.StatusCode)
	}
	if resp, _ := get(t, "GET", e.base+"/assets/nope.js", nil); resp.StatusCode != 404 {
		t.Fatalf("unknown asset: %d", resp.StatusCode)
	}
}

func TestWebScriptsAvoidDangerousSinks(t *testing.T) {
	e := setup(t, registry.Config{}, nil)
	banned := []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function", "javascript:"}
	for _, path := range []string{"/assets/app.js", "/assets/directory.js"} {
		_, body := get(t, "GET", e.base+path, nil)
		for _, bad := range banned {
			if strings.Contains(string(body), bad) {
				t.Errorf("%s contains %q", path, bad)
			}
		}
	}
}
