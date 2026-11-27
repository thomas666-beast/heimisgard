package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound    = errors.New("not found")
	ErrInvalid     = errors.New("invalid input")
	ErrExists      = errors.New("already exists")
	ErrTooLarge    = errors.New("file too large")
	ErrNewerSchema = errors.New("database schema is newer than this build")
)

type Store struct {
	db     *sql.DB
	blobs  string
	tmp    string
	blobMu sync.Mutex
	now    func() time.Time
}

var migrations = [][]string{{
	`CREATE TABLE blobs (
		hash TEXT PRIMARY KEY,
		size INTEGER NOT NULL,
		mime TEXT NOT NULL,
		created_at INTEGER NOT NULL
	)`,
	`CREATE TABLE profile (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		name TEXT NOT NULL,
		description TEXT NOT NULL,
		avatar_hash TEXT REFERENCES blobs(hash),
		updated_at INTEGER NOT NULL
	)`,
	`INSERT INTO profile(id, name, description, avatar_hash, updated_at)
		VALUES (1, 'Unnamed node', '', NULL, 0)`,
	`CREATE TABLE posts (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		title TEXT NOT NULL,
		body TEXT NOT NULL,
		created_at INTEGER NOT NULL
	)`,
	`CREATE INDEX idx_posts_created ON posts(created_at DESC, id DESC)`,
	`CREATE TABLE videos (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		title TEXT NOT NULL,
		description TEXT NOT NULL,
		blob_hash TEXT NOT NULL REFERENCES blobs(hash),
		thumb_hash TEXT REFERENCES blobs(hash),
		created_at INTEGER NOT NULL
	)`,
	`CREATE INDEX idx_videos_created ON videos(created_at DESC, id DESC)`,
	`CREATE TABLE library_files (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		folder TEXT NOT NULL,
		name TEXT NOT NULL,
		blob_hash TEXT NOT NULL REFERENCES blobs(hash),
		created_at INTEGER NOT NULL,
		UNIQUE (folder, name)
	)`,
}}

// Open opens (or creates) a node data directory.
func Open(dir string) (*Store, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	blobs := filepath.Join(root, "blobs")
	tmp := filepath.Join(root, "tmp")
	for _, d := range []string{root, blobs, tmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("create %s: %w", d, err)
		}
	}
	dsn := "file:" + filepath.ToSlash(filepath.Join(root, "node.db")) +
		"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}
	s := &Store{db: db, blobs: blobs, tmp: tmp, now: time.Now}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if v > len(migrations) {
		return ErrNewerSchema
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		for _, stmt := range migrations[i] {
			if _, err := tx.Exec(stmt); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("migration %d: %w", i+1, err)
			}
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d version: %w", i+1, err)
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
