package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"
	"unicode/utf8"

	"github.com/thomas666-beast/heimisgard/internal/proto"
)

type scanner interface{ Scan(dest ...any) error }

func (s *Store) ts() int64     { return s.now().Unix() }
func fromTS(v int64) time.Time { return time.Unix(v, 0).UTC() }

func nullable(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func clampPage(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// ---- Profile ----

type Profile struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	AvatarHash  string    `json:"avatar_hash"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func (s *Store) GetProfile() (Profile, error) {
	var p Profile
	var av sql.NullString
	var ts int64
	err := s.db.QueryRow(`SELECT name, description, avatar_hash, updated_at FROM profile WHERE id = 1`).
		Scan(&p.Name, &p.Description, &av, &ts)
	if err != nil {
		return Profile{}, err
	}
	p.AvatarHash = av.String
	p.UpdatedAt = fromTS(ts)
	return p, nil
}

func (s *Store) SetProfile(name, description, avatarHash string) error {
	if err := proto.ValidateProfile(name, description); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if avatarHash != "" {
		if err := s.requireBlob(avatarHash, isImage, "avatar"); err != nil {
			return err
		}
	}
	_, err := s.db.Exec(`UPDATE profile SET name = ?, description = ?, avatar_hash = ?, updated_at = ? WHERE id = 1`,
		name, description, nullable(avatarHash), s.ts())
	return err
}

// ---- Posts ----

type Post struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

const postCols = `id, title, body, created_at`

func validatePost(title, body string) error {
	if err := checkText("title", title, true, MaxTitleRunes, false); err != nil {
		return err
	}
	return checkText("body", body, false, MaxBodyRunes, true)
}

func scanPost(sc scanner) (Post, error) {
	var p Post
	var ts int64
	if err := sc.Scan(&p.ID, &p.Title, &p.Body, &ts); err != nil {
		return Post{}, notFound(err)
	}
	p.CreatedAt = fromTS(ts)
	return p, nil
}

func (s *Store) CreatePost(title, body string) (Post, error) {
	if err := validatePost(title, body); err != nil {
		return Post{}, err
	}
	res, err := s.db.Exec(`INSERT INTO posts(title, body, created_at) VALUES (?,?,?)`, title, body, s.ts())
	if err != nil {
		return Post{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Post{}, err
	}
	return s.GetPost(id)
}

func (s *Store) GetPost(id int64) (Post, error) {
	return scanPost(s.db.QueryRow(`SELECT `+postCols+` FROM posts WHERE id = ?`, id))
}

func (s *Store) ListPosts(limit, offset int) ([]Post, error) {
	limit, offset = clampPage(limit, offset)
	rows, err := s.db.Query(`SELECT `+postCols+` FROM posts ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Post{}
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) UpdatePost(id int64, title, body string) (Post, error) {
	if err := validatePost(title, body); err != nil {
		return Post{}, err
	}
	if err := affected(s.db.Exec(`UPDATE posts SET title = ?, body = ? WHERE id = ?`, title, body, id)); err != nil {
		return Post{}, err
	}
	return s.GetPost(id)
}

func (s *Store) DeletePost(id int64) error {
	return affected(s.db.Exec(`DELETE FROM posts WHERE id = ?`, id))
}

// ---- Videos ----

type Video struct {
	ID          int64     `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	BlobHash    string    `json:"blob_hash"`
	ThumbHash   string    `json:"thumb_hash"`
	Size        int64     `json:"size"`
	MIME        string    `json:"mime"`
	CreatedAt   time.Time `json:"created_at"`
}

const videoSelect = `SELECT v.id, v.title, v.description, v.blob_hash, v.thumb_hash, b.size, b.mime, v.created_at
	FROM videos v JOIN blobs b ON b.hash = v.blob_hash`

func scanVideo(sc scanner) (Video, error) {
	var v Video
	var thumb sql.NullString
	var ts int64
	if err := sc.Scan(&v.ID, &v.Title, &v.Description, &v.BlobHash, &thumb, &v.Size, &v.MIME, &ts); err != nil {
		return Video{}, notFound(err)
	}
	v.ThumbHash = thumb.String
	v.CreatedAt = fromTS(ts)
	return v, nil
}

func (s *Store) CreateVideo(title, description, blobHash, thumbHash string) (Video, error) {
	if err := checkText("title", title, true, MaxTitleRunes, false); err != nil {
		return Video{}, err
	}
	if err := checkText("description", description, false, MaxVideoDescRunes, true); err != nil {
		return Video{}, err
	}
	if err := s.requireBlob(blobHash, isVideo, "video"); err != nil {
		return Video{}, err
	}
	if thumbHash != "" {
		if err := s.requireBlob(thumbHash, isImage, "thumbnail"); err != nil {
			return Video{}, err
		}
	}
	res, err := s.db.Exec(`INSERT INTO videos(title, description, blob_hash, thumb_hash, created_at) VALUES (?,?,?,?,?)`,
		title, description, blobHash, nullable(thumbHash), s.ts())
	if err != nil {
		return Video{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Video{}, err
	}
	return s.GetVideo(id)
}

func (s *Store) GetVideo(id int64) (Video, error) {
	return scanVideo(s.db.QueryRow(videoSelect+` WHERE v.id = ?`, id))
}

func (s *Store) ListVideos(limit, offset int) ([]Video, error) {
	limit, offset = clampPage(limit, offset)
	rows, err := s.db.Query(videoSelect+` ORDER BY v.created_at DESC, v.id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Video{}
	for rows.Next() {
		v, err := scanVideo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) DeleteVideo(id int64) error {
	return affected(s.db.Exec(`DELETE FROM videos WHERE id = ?`, id))
}

// ---- Library ----

type LibraryFile struct {
	ID        int64     `json:"id"`
	Folder    string    `json:"folder"`
	Name      string    `json:"name"`
	BlobHash  string    `json:"blob_hash"`
	Size      int64     `json:"size"`
	MIME      string    `json:"mime"`
	CreatedAt time.Time `json:"created_at"`
}

const libSelect = `SELECT f.id, f.folder, f.name, f.blob_hash, b.size, b.mime, f.created_at
	FROM library_files f JOIN blobs b ON b.hash = f.blob_hash`

func scanLib(sc scanner) (LibraryFile, error) {
	var f LibraryFile
	var ts int64
	if err := sc.Scan(&f.ID, &f.Folder, &f.Name, &f.BlobHash, &f.Size, &f.MIME, &ts); err != nil {
		return LibraryFile{}, notFound(err)
	}
	f.CreatedAt = fromTS(ts)
	return f, nil
}

func (s *Store) AddLibraryFile(folder, name, blobHash string) (LibraryFile, error) {
	folder, err := CleanFolder(folder)
	if err != nil {
		return LibraryFile{}, err
	}
	if err := ValidFileName(name); err != nil {
		return LibraryFile{}, err
	}
	if err := s.requireBlob(blobHash, isAny, "library"); err != nil {
		return LibraryFile{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return LibraryFile{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM library_files WHERE folder = ? AND name = ?`, folder, name).Scan(&n); err != nil {
		return LibraryFile{}, err
	}
	if n > 0 {
		return LibraryFile{}, ErrExists
	}
	res, err := tx.Exec(`INSERT INTO library_files(folder, name, blob_hash, created_at) VALUES (?,?,?,?)`,
		folder, name, blobHash, s.ts())
	if err != nil {
		return LibraryFile{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return LibraryFile{}, err
	}
	if err := tx.Commit(); err != nil {
		return LibraryFile{}, err
	}
	return s.GetLibraryFile(id)
}

func (s *Store) GetLibraryFile(id int64) (LibraryFile, error) {
	return scanLib(s.db.QueryRow(libSelect+` WHERE f.id = ?`, id))
}

func (s *Store) DeleteLibraryFile(id int64) error {
	return affected(s.db.Exec(`DELETE FROM library_files WHERE id = ?`, id))
}

// ListLibraryFiles returns one page of the files directly inside folder.
func (s *Store) ListLibraryFiles(folder string, limit, offset int) ([]LibraryFile, error) {
	folder, err := CleanFolder(folder)
	if err != nil {
		return nil, err
	}
	limit, offset = clampPage(limit, offset)
	rows, err := s.db.Query(libSelect+
		` WHERE f.folder = ? ORDER BY lower(f.name), f.name, f.id LIMIT ? OFFSET ?`, folder, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LibraryFile{}
	for rows.Next() {
		f, err := scanLib(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ListLibraryFolders returns one page of the immediate subfolders of folder.
func (s *Store) ListLibraryFolders(folder string, limit, offset int) ([]string, error) {
	folder, err := CleanFolder(folder)
	if err != nil {
		return nil, err
	}
	limit, offset = clampPage(limit, offset)
	prefix := ""
	if folder != "" {
		prefix = folder + "/"
	}
	n := utf8.RuneCountInString(prefix)
	start := n + 1
	rows, err := s.db.Query(`SELECT DISTINCT
			CASE WHEN instr(substr(folder, ?), '/') = 0 THEN substr(folder, ?)
			     ELSE substr(folder, ?, instr(substr(folder, ?), '/') - 1) END AS sub
		FROM library_files
		WHERE folder <> '' AND substr(folder, 1, ?) = ?
		ORDER BY sub LIMIT ? OFFSET ?`,
		start, start, start, start, n, prefix, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

func (s *Store) OpenLibraryFile(id int64) (*os.File, LibraryFile, error) {
	lf, err := s.GetLibraryFile(id)
	if err != nil {
		return nil, LibraryFile{}, err
	}
	f, _, err := s.OpenBlob(lf.BlobHash)
	if err != nil {
		return nil, LibraryFile{}, err
	}
	return f, lf, nil
}
