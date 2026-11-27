package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Blob struct {
	Hash string `json:"hash"`
	Size int64  `json:"size"`
	MIME string `json:"mime"`
}

var imageMIMEs = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
}

func isImage(m string) bool { return imageMIMEs[m] }
func isVideo(m string) bool { return strings.HasPrefix(m, "video/") }
func isAny(string) bool     { return true }

type sniffWriter struct{ buf []byte }

func (w *sniffWriter) Write(p []byte) (int, error) {
	if room := 512 - len(w.buf); room > 0 {
		if len(p) < room {
			room = len(p)
		}
		w.buf = append(w.buf, p[:room]...)
	}
	return len(p), nil
}

func (s *Store) blobPath(hash string) string {
	return filepath.Join(s.blobs, hash[:2], hash)
}

// PutBlob stores r (at most maxBytes) and returns its content address.
func (s *Store) PutBlob(r io.Reader, maxBytes int64) (Blob, error) {
	if maxBytes <= 0 {
		return Blob{}, invalidf("max size must be positive")
	}
	tmp, err := os.CreateTemp(s.tmp, "up-*")
	if err != nil {
		return Blob{}, err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()

	h := sha256.New()
	sw := &sniffWriter{}
	n, err := io.Copy(io.MultiWriter(tmp, h, sw), io.LimitReader(r, maxBytes+1))
	if err != nil {
		return Blob{}, fmt.Errorf("read upload: %w", err)
	}
	if n > maxBytes {
		return Blob{}, ErrTooLarge
	}
	if err := tmp.Close(); err != nil {
		return Blob{}, err
	}

	hash := hex.EncodeToString(h.Sum(nil))
	mime := strings.SplitN(http.DetectContentType(sw.buf), ";", 2)[0]

	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	dest := s.blobPath(hash)
	if _, err := os.Stat(dest); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return Blob{}, err
		}
		if err := os.Rename(tmp.Name(), dest); err != nil {
			return Blob{}, err
		}
	} else if err != nil {
		return Blob{}, err
	}
	_, err = s.db.Exec(`INSERT INTO blobs(hash, size, mime, created_at) VALUES (?,?,?,?)
		ON CONFLICT(hash) DO UPDATE SET created_at = excluded.created_at`,
		hash, n, mime, s.now().Unix())
	if err != nil {
		return Blob{}, err
	}
	return s.blob(hash)
}

func (s *Store) blob(hash string) (Blob, error) {
	if !ValidHash(hash) {
		return Blob{}, invalidf("malformed blob hash")
	}
	var b Blob
	err := s.db.QueryRow(`SELECT hash, size, mime FROM blobs WHERE hash = ?`, hash).
		Scan(&b.Hash, &b.Size, &b.MIME)
	if errors.Is(err, sql.ErrNoRows) {
		return Blob{}, ErrNotFound
	}
	return b, err
}

// OpenBlob opens a stored blob. The hash is validated, never used as a raw path.
func (s *Store) OpenBlob(hash string) (*os.File, Blob, error) {
	b, err := s.blob(hash)
	if err != nil {
		return nil, Blob{}, err
	}
	f, err := os.Open(s.blobPath(hash))
	if errors.Is(err, os.ErrNotExist) {
		return nil, Blob{}, ErrNotFound
	}
	if err != nil {
		return nil, Blob{}, err
	}
	return f, b, nil
}

func (s *Store) requireBlob(hash string, ok func(string) bool, what string) error {
	b, err := s.blob(hash)
	if errors.Is(err, ErrNotFound) {
		return invalidf("unknown %s file", what)
	}
	if err != nil {
		return err
	}
	if !ok(b.MIME) {
		return invalidf("%s has unsupported type %s", what, b.MIME)
	}
	return nil
}

const unreferenced = `NOT EXISTS (SELECT 1 FROM videos WHERE blob_hash = blobs.hash OR thumb_hash = blobs.hash)
	AND NOT EXISTS (SELECT 1 FROM library_files WHERE blob_hash = blobs.hash)
	AND NOT EXISTS (SELECT 1 FROM profile WHERE avatar_hash = blobs.hash)`

// PruneBlobs deletes unreferenced blobs older than grace and returns how many.
func (s *Store) PruneBlobs(grace time.Duration) (int, error) {
	s.blobMu.Lock()
	defer s.blobMu.Unlock()
	cutoff := s.now().Add(-grace).Unix()

	rows, err := s.db.Query(`SELECT hash FROM blobs WHERE created_at <= ? AND `+unreferenced, cutoff)
	if err != nil {
		return 0, err
	}
	var hashes []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			_ = rows.Close()
			return 0, err
		}
		hashes = append(hashes, h)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	_ = rows.Close()

	removed := 0
	for _, h := range hashes {
		res, err := s.db.Exec(`DELETE FROM blobs WHERE hash = ? AND created_at <= ? AND `+unreferenced, h, cutoff)
		if err != nil {
			return removed, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		if err := os.Remove(s.blobPath(h)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// OpenMedia opens a blob only if it is public media (avatar, video or thumbnail).
func (s *Store) OpenMedia(hash string) (*os.File, Blob, error) {
	if !ValidHash(hash) {
		return nil, Blob{}, ErrNotFound
	}
	var n int
	err := s.db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM videos WHERE blob_hash = ? OR thumb_hash = ?) +
		(SELECT COUNT(*) FROM profile WHERE avatar_hash = ?)`, hash, hash, hash).Scan(&n)
	if err != nil {
		return nil, Blob{}, err
	}
	if n == 0 {
		return nil, Blob{}, ErrNotFound
	}
	return s.OpenBlob(hash)
}
