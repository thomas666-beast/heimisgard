package nodeapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/thomas666-beast/heimisgard/internal/store"
)

const tok = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func adm(t *testing.T, max int64) http.Handler {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return New(s).Admin(tok, max)
}

func call(h http.Handler, method, path string, body []byte, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Host = "127.0.0.1:9090"
	req.Header.Set("Authorization", "Bearer "+tok)
	for k, v := range hdr {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func jb(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func pngBytes(tag string) []byte  { return append([]byte("\x89PNG\r\n\x1a\n"), tag...) }
func webmBytes(tag string) []byte { return append([]byte{0x1A, 0x45, 0xDF, 0xA3}, tag...) }

func upload(t *testing.T, h http.Handler, data []byte) (hash, mime string) {
	t.Helper()
	rec := call(h, "POST", "/admin/api/blobs", data, nil)
	if rec.Code != 201 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var out struct{ Hash, MIME string }
	decode(t, rec, &out)
	return out.Hash, out.MIME
}

func TestAdminRequiresToken(t *testing.T) {
	h := adm(t, 1<<20)
	cases := map[string]map[string]string{
		"missing":      {"Authorization": ""},
		"wrong":        {"Authorization": "Bearer nope"},
		"wrong scheme": {"Authorization": "Basic " + tok},
		"prefix only":  {"Authorization": "Bearer "},
	}
	for name, hdr := range cases {
		rec := call(h, "GET", "/admin/api/profile", nil, hdr)
		if rec.Code != 401 || rec.Header().Get("WWW-Authenticate") == "" {
			t.Errorf("%s: %d %v", name, rec.Code, rec.Header())
		}
	}
	if rec := call(h, "GET", "/admin/api/profile", nil, nil); rec.Code != 200 {
		t.Fatalf("valid token: %d", rec.Code)
	}
}

func TestAdminRejectsForeignHost(t *testing.T) {
	h := adm(t, 1<<20)
	for host, want := range map[string]int{
		"evil.example": 403, "127.0.0.1.evil.com": 403, "": 403,
		"127.0.0.1": 200, "127.0.0.1:9090": 200, "localhost:9090": 200, "[::1]:9090": 200, "[::1]": 200,
	} {
		req := httptest.NewRequest("GET", "/admin/api/profile", nil)
		req.Host = host
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("host %q: want %d, got %d", host, want, rec.Code)
		}
	}
}

func TestLoopbackHost(t *testing.T) {
	for h, want := range map[string]bool{
		"127.0.0.1:1": true, "localhost": true, "LOCALHOST:80": true, "[::1]:1": true,
		"10.0.0.1:1": false, "0.0.0.0:1": false, "example.com": false, "": false,
	} {
		if loopbackHost(h) != want {
			t.Errorf("loopbackHost(%q) = %v, want %v", h, !want, want)
		}
	}
}

func TestAdminServesPublicReadOnlyWithoutToken(t *testing.T) {
	h := adm(t, 1<<20)
	noAuth := map[string]string{"Authorization": ""}
	if rec := call(h, "GET", "/api/profile", nil, noAuth); rec.Code != 200 {
		t.Fatalf("public read: %d", rec.Code)
	}
	if rec := call(h, "POST", "/api/posts", nil, noAuth); rec.Code != 405 {
		t.Fatalf("public write: %d", rec.Code)
	}
}

func TestAdminPostLifecycle(t *testing.T) {
	h := adm(t, 1<<20)
	rec := call(h, "POST", "/admin/api/posts", jb(map[string]string{"title": "Hello", "body": "First"}), nil)
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var p struct{ ID int64 }
	decode(t, rec, &p)

	rec = call(h, "PUT", "/admin/api/posts/"+itoa(p.ID), jb(map[string]string{"title": "Renamed", "body": "B"}), nil)
	if rec.Code != 200 {
		t.Fatalf("update: %d", rec.Code)
	}
	var got struct{ Title string }
	decode(t, call(h, "GET", "/api/posts/"+itoa(p.ID), nil, nil), &got)
	if got.Title != "Renamed" {
		t.Fatalf("public view: %+v", got)
	}

	if rec := call(h, "DELETE", "/admin/api/posts/"+itoa(p.ID), nil, nil); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := call(h, "DELETE", "/admin/api/posts/"+itoa(p.ID), nil, nil); rec.Code != 404 {
		t.Fatalf("second delete: %d", rec.Code)
	}
	if rec := call(h, "PUT", "/admin/api/posts/999", jb(map[string]string{"title": "x", "body": ""}), nil); rec.Code != 404 {
		t.Fatalf("update missing: %d", rec.Code)
	}
}

func TestAdminValidation(t *testing.T) {
	h := adm(t, 1<<20)
	rec := call(h, "POST", "/admin/api/posts", jb(map[string]string{"title": "", "body": "x"}), nil)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "title") {
		t.Fatalf("empty title: %d %s", rec.Code, rec.Body.String())
	}
	for name, body := range map[string]string{
		"unknown field": `{"title":"t","body":"b","evil":1}`,
		"bad json":      `{nope`,
		"trailing":      `{"title":"t","body":"b"}{"x":1}`,
	} {
		if rec := call(h, "POST", "/admin/api/posts", []byte(body), nil); rec.Code != 400 {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	for path, want := range map[string]int{
		"/admin/api/posts/abc": 404, "/admin/api/nope": 404,
	} {
		if rec := call(h, "DELETE", path, nil, nil); rec.Code != want {
			t.Errorf("%s: want %d, got %d", path, want, rec.Code)
		}
	}
	if rec := call(h, "GET", "/admin/api/posts", nil, nil); rec.Code != 405 || rec.Header().Get("Allow") != "POST" {
		t.Fatalf("method: %d %v", rec.Code, rec.Header())
	}
}

func TestAdminVideoAndAvatarFlow(t *testing.T) {
	h := adm(t, 1<<20)
	vHash, vMIME := upload(t, h, webmBytes("0123456789"))
	aHash, aMIME := upload(t, h, pngBytes("avatar"))
	if vMIME != "video/webm" || aMIME != "image/png" {
		t.Fatalf("mime: %s %s", vMIME, aMIME)
	}

	rec := call(h, "POST", "/admin/api/videos", jb(map[string]string{
		"title": "Intro", "description": "d", "blob_hash": vHash, "thumb_hash": aHash,
	}), nil)
	if rec.Code != 201 {
		t.Fatalf("create video: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(h, "GET", "/media/"+vHash, nil, map[string]string{"Range": "bytes=4-7"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "0123" {
		t.Fatalf("range: %d %q", rec.Code, rec.Body.String())
	}

	rec = call(h, "PUT", "/admin/api/profile", jb(map[string]string{
		"name": "Odin's Hall", "description": "Tutorials", "avatar_hash": aHash,
	}), nil)
	var prof struct{ Name, Avatar string }
	decode(t, rec, &prof)
	if rec.Code != 200 || prof.Avatar != "media/"+aHash {
		t.Fatalf("profile: %d %+v", rec.Code, prof)
	}
	bad := call(h, "PUT", "/admin/api/profile", jb(map[string]string{"name": "N", "avatar_hash": vHash}), nil)
	if bad.Code != 400 {
		t.Fatalf("video as avatar: %d", bad.Code)
	}
	notVideo := call(h, "POST", "/admin/api/videos", jb(map[string]string{"title": "x", "blob_hash": aHash}), nil)
	if notVideo.Code != 400 {
		t.Fatalf("image as video: %d", notVideo.Code)
	}
	var v struct{ ID int64 }
	decode(t, rec2(h, "GET", "/api/videos"), &struct{}{})
	_ = v
}

func rec2(h http.Handler, method, path string) *httptest.ResponseRecorder {
	return call(h, method, path, nil, nil)
}

func TestAdminUploadLimits(t *testing.T) {
	h := adm(t, 10)
	if rec := call(h, "POST", "/admin/api/blobs", make([]byte, 11), nil); rec.Code != 413 {
		t.Fatalf("known length: %d", rec.Code)
	}
	req := httptest.NewRequest("POST", "/admin/api/blobs", bytes.NewReader(make([]byte, 11)))
	req.ContentLength = -1
	req.Host = "127.0.0.1:9090"
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 413 {
		t.Fatalf("unknown length: %d", rec.Code)
	}
	if rec := call(h, "POST", "/admin/api/blobs", make([]byte, 10), nil); rec.Code != 201 {
		t.Fatalf("exact limit: %d", rec.Code)
	}
}

func TestAdminLibraryFlow(t *testing.T) {
	h := adm(t, 1<<20)
	hash, _ := upload(t, h, []byte("notes"))
	body := map[string]string{"folder": "docs", "name": "a.txt", "blob_hash": hash}

	rec := call(h, "POST", "/admin/api/library", jb(body), nil)
	if rec.Code != 201 {
		t.Fatalf("add: %d %s", rec.Code, rec.Body.String())
	}
	var f struct{ ID int64 }
	decode(t, rec, &f)
	if rec := call(h, "POST", "/admin/api/library", jb(body), nil); rec.Code != 409 {
		t.Fatalf("duplicate: %d", rec.Code)
	}
	rec = call(h, "GET", "/files/"+itoa(f.ID), nil, nil)
	if rec.Code != 200 || rec.Body.String() != "notes" {
		t.Fatalf("download: %d %q", rec.Code, rec.Body.String())
	}
	for _, bad := range []map[string]string{
		{"folder": "../x", "name": "a", "blob_hash": hash},
		{"folder": "", "name": "../x", "blob_hash": hash},
		{"folder": "", "name": "ok", "blob_hash": "../../etc/passwd"},
	} {
		if rec := call(h, "POST", "/admin/api/library", jb(bad), nil); rec.Code != 400 {
			t.Errorf("%v: %d", bad, rec.Code)
		}
	}
	if rec := call(h, "DELETE", "/admin/api/library/"+itoa(f.ID), nil, nil); rec.Code != 204 {
		t.Fatalf("delete: %d", rec.Code)
	}
}

func TestAdminPrune(t *testing.T) {
	h := adm(t, 1<<20)
	upload(t, h, webmBytes("fresh"))
	rec := call(h, "POST", "/admin/api/prune", nil, nil)
	var out struct{ Removed int }
	decode(t, rec, &out)
	if rec.Code != 200 || out.Removed != 0 {
		t.Fatalf("fresh blob must survive the grace period: %d %+v", rec.Code, out)
	}
}

func TestLoadOrCreateToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "admin.token")
	a, err := LoadOrCreateToken(path)
	if err != nil || len(a) != 64 {
		t.Fatalf("create: %q, %v", a, err)
	}
	b, err := LoadOrCreateToken(path)
	if err != nil || a != b {
		t.Fatalf("reload: %q, %v", b, err)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", st.Mode().Perm())
		}
		_ = os.Chmod(path, 0o644)
		if _, err := LoadOrCreateToken(path); err == nil {
			t.Fatal("loose permissions accepted")
		}
	}
	short := filepath.Join(t.TempDir(), "short.token")
	_ = os.WriteFile(short, []byte("abc\n"), 0o600)
	if _, err := LoadOrCreateToken(short); err == nil {
		t.Fatal("short token accepted")
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
