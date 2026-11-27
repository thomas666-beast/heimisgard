package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }
func (c *clock) tick()          { c.t = c.t.Add(time.Second) }

func newStore(t *testing.T) (*Store, *clock) {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)}
	s.now = c.now
	t.Cleanup(func() { _ = s.Close() })
	return s, c
}

func pngData(tag string) []byte  { return append([]byte("\x89PNG\r\n\x1a\n"), tag...) }
func webmData(tag string) []byte { return append([]byte{0x1A, 0x45, 0xDF, 0xA3}, tag...) }

func put(t *testing.T, s *Store, data []byte) Blob {
	t.Helper()
	b, err := s.PutBlob(bytes.NewReader(data), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func countFiles(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func countRows(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func mustInvalid(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("%s: want ErrInvalid, got %v", what, err)
	}
}

// ---- open / migrate ----

func TestOpenCreatesLayoutAndVersion(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, p := range []string{"blobs", "tmp", "node.db"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Fatalf("missing %s: %v", p, err)
		}
	}
	var v int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != len(migrations) {
		t.Fatalf("user_version = %d, %v", v, err)
	}
}

func TestReopenKeepsData(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.CreatePost("hello", "world")
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	got, err := s2.GetPost(p.ID)
	if err != nil || got.Title != "hello" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestRejectsNewerSchema(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if _, err := Open(dir); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("want ErrNewerSchema, got %v", err)
	}
}

func TestForeignKeysEnforcedOnEveryConnection(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	var conns []*sql.Conn
	for i := 0; i < 4; i++ {
		c, err := s.db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	bogus := strings.Repeat("0", 64)
	for i, c := range conns {
		_, err := c.ExecContext(ctx, `INSERT INTO videos(title, description, blob_hash, created_at) VALUES ('t','d',?,0)`, bogus)
		if err == nil {
			t.Fatalf("connection %d accepted a dangling foreign key", i)
		}
		_ = c.Close()
	}
}

// ---- profile ----

func TestProfile(t *testing.T) {
	s, c := newStore(t)
	p, err := s.GetProfile()
	if err != nil || p.Name != "Unnamed node" || p.AvatarHash != "" {
		t.Fatalf("default profile: %+v, %v", p, err)
	}

	av := put(t, s, pngData("avatar"))
	c.tick()
	if err := s.SetProfile("Odin's Hall", "Tutorials", av.Hash); err != nil {
		t.Fatal(err)
	}
	p, _ = s.GetProfile()
	if p.Name != "Odin's Hall" || p.Description != "Tutorials" || p.AvatarHash != av.Hash || !p.UpdatedAt.Equal(c.t) {
		t.Fatalf("unexpected profile: %+v", p)
	}

	if err := s.SetProfile("Odin's Hall", "Tutorials", ""); err != nil {
		t.Fatal(err)
	}
	if p, _ = s.GetProfile(); p.AvatarHash != "" {
		t.Fatal("avatar not cleared")
	}
}

func TestProfileValidation(t *testing.T) {
	s, _ := newStore(t)
	video := put(t, s, webmData("v"))
	mustInvalid(t, "empty name", s.SetProfile("", "d", ""))
	mustInvalid(t, "long name", s.SetProfile(strings.Repeat("a", 65), "d", ""))
	mustInvalid(t, "video as avatar", s.SetProfile("N", "d", video.Hash))
	mustInvalid(t, "unknown avatar", s.SetProfile("N", "d", strings.Repeat("a", 64)))
	mustInvalid(t, "malformed avatar", s.SetProfile("N", "d", "../../etc/passwd"))
}

// ---- posts ----

func TestPostsCRUDAndOrder(t *testing.T) {
	s, c := newStore(t)
	var ids []int64
	for i := 0; i < 5; i++ {
		c.tick()
		p, err := s.CreatePost(fmt.Sprintf("post %d", i), "body")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	page1, _ := s.ListPosts(3, 0)
	page2, _ := s.ListPosts(3, 3)
	if len(page1) != 3 || page1[0].Title != "post 4" || page1[2].Title != "post 2" {
		t.Fatalf("page1: %+v", page1)
	}
	if len(page2) != 2 || page2[0].Title != "post 1" || page2[1].Title != "post 0" {
		t.Fatalf("page2: %+v", page2)
	}

	before, _ := s.GetPost(ids[0])
	c.tick()
	up, err := s.UpdatePost(ids[0], "renamed", "new body")
	if err != nil || up.Title != "renamed" || !up.CreatedAt.Equal(before.CreatedAt) {
		t.Fatalf("update: %+v, %v", up, err)
	}

	if err := s.DeletePost(ids[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePost(ids[0]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := s.GetPost(ids[0]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get deleted: %v", err)
	}
	if _, err := s.UpdatePost(9999, "t", "b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing: %v", err)
	}
}

func TestPostValidation(t *testing.T) {
	s, _ := newStore(t)
	_, err := s.CreatePost("", "b")
	mustInvalid(t, "empty title", err)
	_, err = s.CreatePost(strings.Repeat("x", MaxTitleRunes+1), "b")
	mustInvalid(t, "long title", err)
	_, err = s.CreatePost("bad\x00title", "b")
	mustInvalid(t, "control char", err)
	_, err = s.CreatePost("t", strings.Repeat("x", MaxBodyRunes+1))
	mustInvalid(t, "long body", err)
	_, err = s.CreatePost("\xff\xfe", "b")
	mustInvalid(t, "bad utf8", err)
	if _, err := s.CreatePost("ok", "line1\nline2\ttab"); err != nil {
		t.Fatalf("newlines in body should be allowed: %v", err)
	}
}

// ---- blobs ----

func TestPutBlobBasics(t *testing.T) {
	s, _ := newStore(t)
	data := pngData("hello")
	b := put(t, s, data)
	sum := sha256.Sum256(data)
	want := hex.EncodeToString(sum[:])
	if b.Hash != want || b.Size != int64(len(data)) || b.MIME != "image/png" {
		t.Fatalf("unexpected blob: %+v", b)
	}
	if filepath.Base(filepath.Dir(s.blobPath(b.Hash))) != want[:2] {
		t.Fatal("blob not sharded by hash prefix")
	}
	f, _, err := s.OpenBlob(b.Hash)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, _ := io.ReadAll(f)
	if !bytes.Equal(got, data) {
		t.Fatal("content mismatch")
	}
}

func TestPutBlobDeduplicates(t *testing.T) {
	s, _ := newStore(t)
	a := put(t, s, webmData("same"))
	b := put(t, s, webmData("same"))
	if a.Hash != b.Hash || countRows(t, s, "blobs") != 1 || countFiles(t, s.blobs) != 1 {
		t.Fatal("identical content was stored twice")
	}
}

func TestPutBlobLimits(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.PutBlob(bytes.NewReader(make([]byte, 11)), 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("want ErrTooLarge, got %v", err)
	}
	if countRows(t, s, "blobs") != 0 || countFiles(t, s.blobs) != 0 || countFiles(t, s.tmp) != 0 {
		t.Fatal("oversized upload left files behind")
	}
	if _, err := s.PutBlob(bytes.NewReader(make([]byte, 10)), 10); err != nil {
		t.Fatalf("exact limit rejected: %v", err)
	}
	if _, err := s.PutBlob(bytes.NewReader(nil), 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("zero limit: %v", err)
	}
}

func TestPutBlobReaderError(t *testing.T) {
	s, _ := newStore(t)
	_, err := s.PutBlob(iotest.ErrReader(errors.New("boom")), 100)
	if err == nil || errors.Is(err, ErrTooLarge) {
		t.Fatalf("want read error, got %v", err)
	}
	if countFiles(t, s.tmp) != 0 {
		t.Fatal("failed upload left a temp file")
	}
}

func TestPutBlobConcurrentSameContent(t *testing.T) {
	s, _ := newStore(t)
	data := webmData("concurrent")
	var wg sync.WaitGroup
	hashes := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, err := s.PutBlob(bytes.NewReader(data), 1<<20)
			if err != nil {
				t.Errorf("put: %v", err)
				return
			}
			hashes <- b.Hash
		}()
	}
	wg.Wait()
	close(hashes)
	seen := map[string]bool{}
	for h := range hashes {
		seen[h] = true
	}
	if len(seen) != 1 || countRows(t, s, "blobs") != 1 || countFiles(t, s.blobs) != 1 {
		t.Fatalf("concurrent puts diverged: %v", seen)
	}
}

func TestOpenBlobRejectsBadHashes(t *testing.T) {
	s, _ := newStore(t)
	bad := []string{
		"", "../../etc/passwd", "..", strings.Repeat("a", 63), strings.Repeat("a", 65),
		strings.Repeat("A", 64), strings.Repeat("g", 64), strings.Repeat("a", 62) + "/.",
	}
	for _, h := range bad {
		if _, _, err := s.OpenBlob(h); !errors.Is(err, ErrInvalid) {
			t.Errorf("OpenBlob(%q): want ErrInvalid, got %v", h, err)
		}
	}
	if _, _, err := s.OpenBlob(strings.Repeat("a", 64)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown valid hash: %v", err)
	}
}

func TestValidHash(t *testing.T) {
	if !ValidHash(strings.Repeat("0123456789abcdef", 4)) {
		t.Fatal("valid hash rejected")
	}
}

// ---- videos ----

func TestVideos(t *testing.T) {
	s, c := newStore(t)
	vb := put(t, s, webmData("v1"))
	img := put(t, s, pngData("t1"))
	txt := put(t, s, []byte("just text"))

	v, err := s.CreateVideo("Intro", "first", vb.Hash, img.Hash)
	if err != nil {
		t.Fatal(err)
	}
	if v.Size != vb.Size || v.MIME != "video/webm" || v.ThumbHash != img.Hash {
		t.Fatalf("unexpected video: %+v", v)
	}
	c.tick()
	v2, err := s.CreateVideo("No thumb", "", vb.Hash, "")
	if err != nil || v2.ThumbHash != "" {
		t.Fatalf("no-thumb video: %+v, %v", v2, err)
	}
	list, _ := s.ListVideos(10, 0)
	if len(list) != 2 || list[0].ID != v2.ID {
		t.Fatalf("list order: %+v", list)
	}

	_, err = s.CreateVideo("x", "", txt.Hash, "")
	mustInvalid(t, "text as video", err)
	_, err = s.CreateVideo("x", "", vb.Hash, txt.Hash)
	mustInvalid(t, "text as thumbnail", err)
	_, err = s.CreateVideo("x", "", strings.Repeat("a", 64), "")
	mustInvalid(t, "unknown blob", err)
	_, err = s.CreateVideo("x", "", "../../etc/passwd", "")
	mustInvalid(t, "malformed hash", err)
	_, err = s.CreateVideo("", "", vb.Hash, "")
	mustInvalid(t, "empty title", err)

	if err := s.DeleteVideo(v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetVideo(v.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted video: %v", err)
	}
}

// ---- library ----

func TestCleanFolder(t *testing.T) {
	ok := map[string]string{"": "", "/": "", "a/b/": "a/b", "/a": "a", "tools/linux": "tools/linux"}
	for in, want := range ok {
		got, err := CleanFolder(in)
		if err != nil || got != want {
			t.Errorf("CleanFolder(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"a//b", "../x", "a/./b", `a\b`, "a/ b", "a/b /c", "a/\x00",
		strings.Repeat("a", MaxFolderNameRunes+1), "a/b/c/d/e/f/g/h/i",
	}
	for _, in := range bad {
		if _, err := CleanFolder(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("CleanFolder(%q): want ErrInvalid, got %v", in, err)
		}
	}
}

func TestValidFileName(t *testing.T) {
	for _, n := range []string{"tool.tar.gz", "ñandú.pdf", "my file (1).txt"} {
		if err := ValidFileName(n); err != nil {
			t.Errorf("%q rejected: %v", n, err)
		}
	}
	for _, n := range []string{"", ".", "..", "a/b", `a\b`, "a\x00b", " lead", "trail ", strings.Repeat("x", MaxFileNameRunes+1)} {
		if err := ValidFileName(n); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: want ErrInvalid, got %v", n, err)
		}
	}
}

func TestLibraryListing(t *testing.T) {
	s, _ := newStore(t)
	b := put(t, s, []byte("some file"))
	add := func(folder, name string) LibraryFile {
		t.Helper()
		f, err := s.AddLibraryFile(folder, name, b.Hash)
		if err != nil {
			t.Fatalf("add %q/%q: %v", folder, name, err)
		}
		return f
	}
	add("", "readme.txt")
	add("tools", "a.zip")
	add("tools2", "x.zip")
	add("tools/linux", "b.zip")
	add("tools/linux", "B2.zip")
	add("docs", "c.pdf")
	add("docs/old", "d.pdf")

	if _, err := s.AddLibraryFile("tools", "a.zip", b.Hash); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := s.AddLibraryFile("docs", "a.zip", b.Hash); err != nil {
		t.Fatalf("same name in another folder: %v", err)
	}

	folders := func(folder string, limit, offset int) string {
		t.Helper()
		got, err := s.ListLibraryFolders(folder, limit, offset)
		if err != nil || got == nil {
			t.Fatalf("folders(%q): %v, %v", folder, got, err)
		}
		return strings.Join(got, ",")
	}
	for _, c := range []struct {
		folder        string
		limit, offset int
		want          string
	}{
		{"", 10, 0, "docs,tools,tools2"},
		{"", 1, 0, "docs"},
		{"", 1, 1, "tools"},
		{"", 1, 2, "tools2"},
		{"", 1, 3, ""},
		{"/tools/", 10, 0, "linux"},
		{"docs", 10, 0, "old"},
		{"tools/linux", 10, 0, ""},
		{"nope", 10, 0, ""},
	} {
		if got := folders(c.folder, c.limit, c.offset); got != c.want {
			t.Errorf("folders(%q,%d,%d) = %q, want %q", c.folder, c.limit, c.offset, got, c.want)
		}
	}

	root, err := s.ListLibraryFiles("", 10, 0)
	if err != nil || len(root) != 1 || root[0].Name != "readme.txt" {
		t.Fatalf("root files: %+v, %v", root, err)
	}
	linux, _ := s.ListLibraryFiles("tools/linux", 10, 0)
	if len(linux) != 2 || linux[0].Name != "b.zip" || linux[1].Name != "B2.zip" {
		t.Fatalf("linux files: %+v", linux)
	}
	if linux[0].Size != b.Size || linux[0].BlobHash != b.Hash {
		t.Fatal("file metadata not joined from blobs")
	}
	second, _ := s.ListLibraryFiles("tools/linux", 1, 1)
	if len(second) != 1 || second[0].Name != "B2.zip" {
		t.Fatalf("paged files: %+v", second)
	}

	if _, err := s.ListLibraryFiles("../x", 10, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("file traversal: %v", err)
	}
	if _, err := s.ListLibraryFolders("../x", 10, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("folder traversal: %v", err)
	}

	if err := s.DeleteLibraryFile(linux[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetLibraryFile(linux[0].ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted file: %v", err)
	}
}

func TestLibraryPagesCoverEverythingOnce(t *testing.T) {
	s, _ := newStore(t)
	b := put(t, s, []byte("x"))
	for i := 0; i < 30; i++ {
		if _, err := s.AddLibraryFile("bulk", fmt.Sprintf("f%02d", i), b.Hash); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	pages := 0
	for offset := 0; ; offset += 10 {
		files, err := s.ListLibraryFiles("bulk", 10, offset)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			break
		}
		pages++
		for _, f := range files {
			if seen[f.Name] {
				t.Fatalf("duplicate %s across pages", f.Name)
			}
			seen[f.Name] = true
		}
	}
	if len(seen) != 30 || pages != 3 {
		t.Fatalf("saw %d files in %d pages", len(seen), pages)
	}
}

func TestLibraryRejectsBadInput(t *testing.T) {
	s, _ := newStore(t)
	b := put(t, s, []byte("x"))
	_, err := s.AddLibraryFile("../etc", "passwd", b.Hash)
	mustInvalid(t, "folder traversal", err)
	_, err = s.AddLibraryFile("", "../passwd", b.Hash)
	mustInvalid(t, "name traversal", err)
	_, err = s.AddLibraryFile("", "ok.txt", strings.Repeat("b", 64))
	mustInvalid(t, "unknown blob", err)
}

// ---- prune ----

func TestPruneBlobs(t *testing.T) {
	s, c := newStore(t)
	used := put(t, s, webmData("used"))
	avatar := put(t, s, pngData("av"))
	lib := put(t, s, []byte("libfile"))
	orphan := put(t, s, webmData("orphan"))

	v, err := s.CreateVideo("v", "", used.Hash, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetProfile("N", "", avatar.Hash); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddLibraryFile("", "f.txt", lib.Hash); err != nil {
		t.Fatal(err)
	}

	c.tick()
	n, err := s.PruneBlobs(0)
	if err != nil || n != 1 {
		t.Fatalf("prune: %d, %v", n, err)
	}
	if _, err := os.Stat(s.blobPath(orphan.Hash)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("orphan file still on disk")
	}
	for _, h := range []string{used.Hash, avatar.Hash, lib.Hash} {
		if _, err := os.Stat(s.blobPath(h)); err != nil {
			t.Fatalf("referenced blob %s was removed: %v", h[:8], err)
		}
	}

	if err := s.DeleteVideo(v.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := s.PruneBlobs(0); err != nil || n != 1 {
		t.Fatalf("second prune: %d, %v", n, err)
	}
}

func TestPruneRespectsGracePeriod(t *testing.T) {
	s, c := newStore(t)
	b := put(t, s, webmData("fresh"))
	if n, _ := s.PruneBlobs(time.Hour); n != 0 {
		t.Fatal("fresh upload was pruned")
	}
	if _, err := os.Stat(s.blobPath(b.Hash)); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(2 * time.Hour)
	if n, _ := s.PruneBlobs(time.Hour); n != 1 {
		t.Fatal("old orphan not pruned")
	}
}

func TestReuploadRefreshesGracePeriod(t *testing.T) {
	s, c := newStore(t)
	put(t, s, webmData("again"))
	c.t = c.t.Add(2 * time.Hour)
	put(t, s, webmData("again"))
	if n, _ := s.PruneBlobs(time.Hour); n != 0 {
		t.Fatal("re-uploaded blob was pruned")
	}
}

func TestOpenMediaOnlyServesPublicBlobs(t *testing.T) {
	s, _ := newStore(t)
	vid := put(t, s, webmData("pub"))
	lib := put(t, s, []byte("private"))
	orphan := put(t, s, pngData("orph"))
	if _, err := s.CreateVideo("v", "", vid.Hash, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddLibraryFile("", "f.txt", lib.Hash); err != nil {
		t.Fatal(err)
	}
	f, _, err := s.OpenMedia(vid.Hash)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	for _, h := range []string{lib.Hash, orphan.Hash, "../x", strings.Repeat("a", 64)} {
		if _, _, err := s.OpenMedia(h); !errors.Is(err, ErrNotFound) {
			t.Errorf("OpenMedia(%q): want ErrNotFound, got %v", h, err)
		}
	}
}

func TestOpenLibraryFile(t *testing.T) {
	s, _ := newStore(t)
	b := put(t, s, []byte("data"))
	lf, err := s.AddLibraryFile("", "f.txt", b.Hash)
	if err != nil {
		t.Fatal(err)
	}
	f, _, err := s.OpenLibraryFile(lf.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if got, _ := io.ReadAll(f); string(got) != "data" {
		t.Fatalf("got %q", got)
	}
	if _, _, err := s.OpenLibraryFile(9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing id: %v", err)
	}
}
