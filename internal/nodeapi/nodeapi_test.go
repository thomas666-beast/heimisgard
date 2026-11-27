package nodeapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/store"
)

type fixture struct {
	h                       http.Handler
	avatar, video, lib, orp store.Blob
	fileID                  int64
}

func put(t *testing.T, s *store.Store, data []byte) store.Blob {
	t.Helper()
	b, err := s.PutBlob(bytes.NewReader(data), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func setup(t *testing.T) *fixture {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	f := &fixture{}
	f.avatar = put(t, s, append([]byte("\x89PNG\r\n\x1a\n"), "avatar"...))
	f.video = put(t, s, append([]byte{0x1A, 0x45, 0xDF, 0xA3}, "0123456789"...))
	f.lib = put(t, s, []byte("pdf-bytes"))
	f.orp = put(t, s, append([]byte("\x89PNG\r\n\x1a\n"), "orphan"...))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.SetProfile("Heimr Hall", "Tutorials and videos", f.avatar.Hash))
	_, err = s.CreatePost("First", "hello")
	must(err)
	time.Sleep(1100 * time.Millisecond)
	_, err = s.CreatePost("Second", "world")
	must(err)
	_, err = s.CreateVideo("Intro", "desc", f.video.Hash, f.avatar.Hash)
	must(err)
	lf, err := s.AddLibraryFile("docs", "Guía.pdf", f.lib.Hash)
	must(err)
	f.fileID = lf.ID
	f.h = New(s).Handler()
	return f
}

func do(h http.Handler, method, target string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("bad json %q: %v", rec.Body.String(), err)
	}
}

func TestProfileAndPosts(t *testing.T) {
	f := setup(t)
	var prof struct{ Name, Avatar string }
	rec := do(f.h, "GET", "/api/profile", nil)
	decode(t, rec, &prof)
	if prof.Name != "Heimr Hall" || prof.Avatar != "media/"+f.avatar.Hash {
		t.Fatalf("profile: %+v", prof)
	}

	var list struct {
		Posts []struct {
			ID    int64
			Title string
		}
	}
	decode(t, do(f.h, "GET", "/api/posts", nil), &list)
	if len(list.Posts) != 2 || list.Posts[0].Title != "Second" {
		t.Fatalf("posts: %+v", list.Posts)
	}
	decode(t, do(f.h, "GET", "/api/posts?limit=1", nil), &list)
	if len(list.Posts) != 1 {
		t.Fatalf("limit ignored: %+v", list.Posts)
	}
	if rec := do(f.h, "GET", fmt.Sprintf("/api/posts/%d", list.Posts[0].ID), nil); rec.Code != 200 {
		t.Fatalf("get post: %d", rec.Code)
	}
	for path, want := range map[string]int{
		"/api/posts/999": 404, "/api/posts/abc": 404, "/api/posts?limit=abc": 400, "/nope": 404,
	} {
		if rec := do(f.h, "GET", path, nil); rec.Code != want {
			t.Errorf("%s: want %d, got %d", path, want, rec.Code)
		}
	}
}

func TestVideosAndLibrary(t *testing.T) {
	f := setup(t)
	var vids struct {
		Videos []struct{ Title, Video, Thumb string }
		Next   *int
	}
	decode(t, do(f.h, "GET", "/api/videos", nil), &vids)
	if len(vids.Videos) != 1 || vids.Next != nil ||
		vids.Videos[0].Video != "media/"+f.video.Hash || vids.Videos[0].Thumb != "media/"+f.avatar.Hash {
		t.Fatalf("videos: %+v", vids)
	}

	var folders struct {
		Folders []string
		Next    *int
	}
	decode(t, do(f.h, "GET", "/api/library/folders", nil), &folders)
	if strings.Join(folders.Folders, ",") != "docs" || folders.Next != nil {
		t.Fatalf("folders: %+v", folders)
	}

	var files struct {
		Folder string
		Files  []struct{ Name, URL string }
		Next   *int
	}
	decode(t, do(f.h, "GET", "/api/library", nil), &files)
	if len(files.Files) != 0 {
		t.Fatalf("root files: %+v", files)
	}
	decode(t, do(f.h, "GET", "/api/library?folder=docs", nil), &files)
	if files.Folder != "docs" || len(files.Files) != 1 || files.Files[0].URL != fmt.Sprintf("files/%d", f.fileID) {
		t.Fatalf("docs: %+v", files)
	}
	for _, p := range []string{"/api/library?folder=../x", "/api/library/folders?folder=../x", "/api/library?limit=0"} {
		if rec := do(f.h, "GET", p, nil); rec.Code != 400 {
			t.Errorf("%s: want 400, got %d", p, rec.Code)
		}
	}
}

func TestMediaRangeAndCaching(t *testing.T) {
	f := setup(t)
	rec := do(f.h, "GET", "/media/"+f.video.Hash, map[string]string{"Range": "bytes=4-7"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "0123" {
		t.Fatalf("range: %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "video/webm" || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("headers: %v", rec.Header())
	}
	etag := rec.Header().Get("ETag")
	if rec := do(f.h, "GET", "/media/"+f.video.Hash, map[string]string{"If-None-Match": etag}); rec.Code != 304 {
		t.Fatalf("etag: %d", rec.Code)
	}
}

func TestMediaOnlyServesPublicBlobs(t *testing.T) {
	f := setup(t)
	for _, h := range []string{f.lib.Hash, f.orp.Hash, "../../etc/passwd", strings.Repeat("a", 64)} {
		if rec := do(f.h, "GET", "/media/"+h, nil); rec.Code != 404 {
			t.Errorf("/media/%s: want 404, got %d", h, rec.Code)
		}
	}
	if rec := do(f.h, "GET", "/media/a/b", nil); rec.Code != 404 {
		t.Fatalf("nested path: %d", rec.Code)
	}
}

func TestFileDownload(t *testing.T) {
	f := setup(t)
	rec := do(f.h, "GET", fmt.Sprintf("/files/%d", f.fileID), nil)
	if rec.Code != 200 || rec.Body.String() != "pdf-bytes" {
		t.Fatalf("download: %d %q", rec.Code, rec.Body.String())
	}
	h := rec.Header()
	if h.Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(h.Get("Content-Disposition"), "attachment") ||
		h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers: %v", h)
	}
	for _, p := range []string{"/files/9999", "/files/x", "/files/1/2"} {
		if rec := do(f.h, "GET", p, nil); rec.Code != 404 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
}

func TestReadOnly(t *testing.T) {
	f := setup(t)
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		rec := do(f.h, m, "/api/posts", nil)
		if rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: %d %v", m, rec.Code, rec.Header())
		}
	}

	srv := httptest.NewServer(f.h)
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodHead, srv.URL+"/api/profile", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || len(body) != 0 {
		t.Fatalf("HEAD: %d, %d body bytes", resp.StatusCode, len(body))
	}
}
