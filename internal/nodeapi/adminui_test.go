package nodeapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminUIAssets(t *testing.T) {
	h := adm(t, 1<<20)
	noAuth := map[string]string{"Authorization": ""}
	for path, ctype := range map[string]string{"/": "text/html", "/admin.js": "text/javascript", "/admin.css": "text/css"} {
		rec := call(h, "GET", path, nil, noAuth)
		if rec.Code != 200 || rec.Body.Len() == 0 || !strings.HasPrefix(rec.Header().Get("Content-Type"), ctype) {
			t.Fatalf("%s: %d %q", path, rec.Code, rec.Header().Get("Content-Type"))
		}
		etag := rec.Header().Get("ETag")
		again := call(h, "GET", path, nil, map[string]string{"Authorization": "", "If-None-Match": etag})
		if etag == "" || again.Code != 304 {
			t.Fatalf("%s: etag %q, revalidation %d", path, etag, again.Code)
		}
	}

	csp := call(h, "GET", "/", nil, noAuth).Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "connect-src 'self'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP is missing %q: %s", want, csp)
		}
	}
	if rec := call(h, "POST", "/", nil, noAuth); rec.Code != 405 {
		t.Fatalf("POST /: %d", rec.Code)
	}

	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "evil.example"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("foreign host must not get the UI: %d", rec.Code)
	}
}

func TestAdminScriptHasNoDangerousSinks(t *testing.T) {
	body := string(adminAssets["/admin.js"].body)
	if body == "" {
		t.Fatal("admin.js is empty")
	}
	for _, bad := range []string{
		"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write",
		"eval(", "new Function", "javascript:", `setAttribute('style'`,
	} {
		if strings.Contains(body, bad) {
			t.Errorf("admin.js contains %q", bad)
		}
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.Contains(line, "localStorage") &&
			(strings.Contains(line, "KEY") || strings.Contains(strings.ToLower(line), "token")) {
			t.Errorf("the token must never touch localStorage: %q", line)
		}
	}
}
