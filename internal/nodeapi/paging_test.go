package nodeapi

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/thomas666-beast/heimisgard/internal/store"
)

func TestExcerpt(t *testing.T) {
	if got, tr := excerpt("short", 280); got != "short" || tr {
		t.Fatalf("short text changed: %q %v", got, tr)
	}
	got, tr := excerpt(strings.Repeat("x", 1000), 280)
	if !tr || utf8.RuneCountInString(got) != 281 || !strings.HasSuffix(got, "…") {
		t.Fatalf("ascii: %d runes, %v", utf8.RuneCountInString(got), tr)
	}
	got, tr = excerpt(strings.Repeat("ñ", 400), 280)
	if !tr || !utf8.ValidString(got) {
		t.Fatal("multi-byte text cut mid-character")
	}
}

func TestPostsPagination(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < 7; i++ {
		if _, err := s.CreatePost(fmt.Sprintf("p%d", i), strings.Repeat("x", 1000)); err != nil {
			t.Fatal(err)
		}
	}
	h := New(s).Handler()

	type page struct {
		Posts []struct {
			ID        int64
			Excerpt   string
			Truncated bool
		}
		Next *int
	}
	get := func(q string) (page, string) {
		t.Helper()
		rec := do(h, "GET", "/api/posts"+q, nil)
		if rec.Code != 200 {
			t.Fatalf("%s: %d", q, rec.Code)
		}
		var p page
		decode(t, rec, &p)
		return p, rec.Body.String()
	}

	seen := map[int64]bool{}
	pages, offset := 0, 0
	for {
		p, raw := get(fmt.Sprintf("?limit=3&offset=%d", offset))
		pages++
		if strings.Contains(raw, `"body"`) {
			t.Fatal("list leaked full post bodies")
		}
		for _, it := range p.Posts {
			if seen[it.ID] {
				t.Fatalf("duplicate post %d across pages", it.ID)
			}
			seen[it.ID] = true
			if !it.Truncated || utf8.RuneCountInString(it.Excerpt) > excerptRunes+1 {
				t.Fatalf("excerpt not truncated: %d runes", utf8.RuneCountInString(it.Excerpt))
			}
		}
		if p.Next == nil {
			break
		}
		offset = *p.Next
		if pages > 10 {
			t.Fatal("pagination never ends")
		}
	}
	if len(seen) != 7 || pages != 3 {
		t.Fatalf("saw %d posts in %d pages", len(seen), pages)
	}

	if p, _ := get("?limit=1000"); len(p.Posts) != 7 || p.Next != nil {
		t.Fatalf("large limit: %d posts, next %v", len(p.Posts), p.Next)
	}
	if p, _ := get("?offset=100"); len(p.Posts) != 0 || p.Next != nil {
		t.Fatalf("offset past end: %+v", p)
	}
	for _, q := range []string{"?limit=0", "?limit=-1", "?limit=abc", "?offset=-1", "?offset=x"} {
		if rec := do(h, "GET", "/api/posts"+q, nil); rec.Code != 400 {
			t.Errorf("%s: want 400, got %d", q, rec.Code)
		}
	}

	var full struct{ Body string }
	decode(t, do(h, "GET", "/api/posts/1", nil), &full)
	if len(full.Body) != 1000 {
		t.Fatalf("detail should carry the full body, got %d bytes", len(full.Body))
	}
}

func TestLibraryPagination(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	b, err := s.PutBlob(bytes.NewReader([]byte("x")), 10)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 25; i++ {
		if _, err := s.AddLibraryFile("bulk", fmt.Sprintf("f%02d", i), b.Hash); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 12; i++ {
		if _, err := s.AddLibraryFile(fmt.Sprintf("dir%02d", i), "x", b.Hash); err != nil {
			t.Fatal(err)
		}
	}
	h := New(s).Handler()

	walk := func(path, key string) (items, pages int) {
		offset := 0
		for {
			rec := do(h, "GET", fmt.Sprintf("%s&limit=10&offset=%d", path, offset), nil)
			if rec.Code != 200 {
				t.Fatalf("%s: %d", path, rec.Code)
			}
			var p map[string]any
			decode(t, rec, &p)
			items += len(p[key].([]any))
			pages++
			if p["next"] == nil {
				return
			}
			offset = int(p["next"].(float64))
			if pages > 10 {
				t.Fatal("pagination never ends")
			}
		}
	}
	if items, pages := walk("/api/library?folder=bulk", "files"); items != 25 || pages != 3 {
		t.Fatalf("files: %d items, %d pages", items, pages)
	}
	if items, pages := walk("/api/library/folders?folder=", "folders"); items != 13 || pages != 2 {
		t.Fatalf("folders: %d items, %d pages", items, pages)
	}
}
