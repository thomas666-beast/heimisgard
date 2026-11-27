package nodeapi

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/thomas666-beast/heimisgard/internal/store"
)

const (
	defaultLimit = 20
	maxLimit     = 50
	excerptRunes = 280
)

type API struct {
	Store           *store.Store
	OnProfileChange func() // called after a successful profile update
}

func New(s *store.Store) *API        { return &API{Store: s} }
func (a *API) Handler() http.Handler { return http.HandlerFunc(a.serve) }

// ---- helpers ----

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrInvalid):
		writeErr(w, http.StatusBadRequest, "invalid request")
	default:
		writeErr(w, http.StatusInternalServerError, "internal error")
	}
}

func mediaURL(hash string) string {
	if hash == "" {
		return ""
	}
	return "media/" + hash
}

// parsePage reads limit and offset. A limit above maxLimit is clamped;
// zero, negative or non-numeric values are rejected.
func parsePage(r *http.Request) (limit, offset int, err error) {
	limit = defaultLimit
	q := r.URL.Query()
	if v := q.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 {
			return 0, 0, errors.New("bad limit")
		}
		if limit > maxLimit {
			limit = maxLimit
		}
	}
	if v := q.Get("offset"); v != "" {
		if offset, err = strconv.Atoi(v); err != nil || offset < 0 {
			return 0, 0, errors.New("bad offset")
		}
	}
	return limit, offset, nil
}

// trim cuts a limit+1 fetch down to limit and returns the next offset, if any.
func trim[T any](items []T, limit, offset int) ([]T, *int) {
	if len(items) > limit {
		n := offset + limit
		return items[:limit], &n
	}
	return items, nil
}

func excerpt(s string, n int) (string, bool) {
	if utf8.RuneCountInString(s) <= n {
		return s, false
	}
	return strings.TrimSpace(string([]rune(s)[:n])) + "…", true
}

// ---- routing ----

func (a *API) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	p := strings.Trim(r.URL.Path, "/")
	parts := strings.Split(p, "/")
	switch {
	case p == "api/profile":
		a.profile(w)
	case p == "api/posts":
		a.posts(w, r)
	case len(parts) == 3 && parts[0] == "api" && parts[1] == "posts":
		a.post(w, parts[2])
	case p == "api/videos":
		a.videos(w, r)
	case p == "api/library":
		a.library(w, r)
	case p == "api/library/folders":
		a.libraryFolders(w, r)
	case len(parts) == 2 && parts[0] == "media":
		a.media(w, r, parts[1])
	case len(parts) == 2 && parts[0] == "files":
		a.file(w, r, parts[1])
	default:
		writeErr(w, http.StatusNotFound, "not found")
	}
}

// ---- profile ----

func (a *API) profile(w http.ResponseWriter) {
	p, err := a.Store.GetProfile()
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Name        string    `json:"name"`
		Description string    `json:"description"`
		Avatar      string    `json:"avatar"`
		UpdatedAt   time.Time `json:"updated_at"`
	}{p.Name, p.Description, mediaURL(p.AvatarHash), p.UpdatedAt})
}

// ---- posts ----

type postSummary struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Excerpt   string    `json:"excerpt"`
	Truncated bool      `json:"truncated"`
	CreatedAt time.Time `json:"created_at"`
}

func (a *API) posts(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := parsePage(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid paging")
		return
	}
	posts, err := a.Store.ListPosts(limit+1, offset)
	if err != nil {
		fail(w, err)
		return
	}
	posts, next := trim(posts, limit, offset)
	out := make([]postSummary, 0, len(posts))
	for _, p := range posts {
		ex, truncated := excerpt(p.Body, excerptRunes)
		out = append(out, postSummary{p.ID, p.Title, ex, truncated, p.CreatedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"posts": out, "next": next})
}

func (a *API) post(w http.ResponseWriter, idStr string) {
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	p, err := a.Store.GetPost(id)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// ---- videos ----

type videoJSON struct {
	ID          int64     `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Video       string    `json:"video"`
	Thumb       string    `json:"thumb"`
	Size        int64     `json:"size"`
	MIME        string    `json:"mime"`
	CreatedAt   time.Time `json:"created_at"`
}

func (a *API) videos(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := parsePage(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid paging")
		return
	}
	vs, err := a.Store.ListVideos(limit+1, offset)
	if err != nil {
		fail(w, err)
		return
	}
	vs, next := trim(vs, limit, offset)
	out := make([]videoJSON, 0, len(vs))
	for _, v := range vs {
		out = append(out, videoJSON{v.ID, v.Title, v.Description, mediaURL(v.BlobHash),
			mediaURL(v.ThumbHash), v.Size, v.MIME, v.CreatedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"videos": out, "next": next})
}

// ---- library ----

func (a *API) library(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := parsePage(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid paging")
		return
	}
	folder := r.URL.Query().Get("folder")
	files, err := a.Store.ListLibraryFiles(folder, limit+1, offset)
	if err != nil {
		fail(w, err)
		return
	}
	files, next := trim(files, limit, offset)

	type fileJSON struct {
		ID        int64     `json:"id"`
		Name      string    `json:"name"`
		Size      int64     `json:"size"`
		MIME      string    `json:"mime"`
		URL       string    `json:"url"`
		CreatedAt time.Time `json:"created_at"`
	}
	out := make([]fileJSON, 0, len(files))
	for _, f := range files {
		out = append(out, fileJSON{f.ID, f.Name, f.Size, f.MIME,
			"files/" + strconv.FormatInt(f.ID, 10), f.CreatedAt})
	}
	clean, _ := store.CleanFolder(folder)
	writeJSON(w, http.StatusOK, map[string]any{"folder": clean, "files": out, "next": next})
}

func (a *API) libraryFolders(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := parsePage(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid paging")
		return
	}
	folder := r.URL.Query().Get("folder")
	names, err := a.Store.ListLibraryFolders(folder, limit+1, offset)
	if err != nil {
		fail(w, err)
		return
	}
	names, next := trim(names, limit, offset)
	clean, _ := store.CleanFolder(folder)
	writeJSON(w, http.StatusOK, map[string]any{"folder": clean, "folders": names, "next": next})
}

// ---- media and downloads ----

func (a *API) media(w http.ResponseWriter, r *http.Request, hash string) {
	f, b, err := a.Store.OpenMedia(hash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrInvalid) {
			writeErr(w, http.StatusNotFound, "not found")
		} else {
			writeErr(w, http.StatusInternalServerError, "internal error")
		}
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", b.MIME)
	h.Set("ETag", `"`+b.Hash+`"`)
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.Time{}, f)
}

func (a *API) file(w http.ResponseWriter, r *http.Request, idStr string) {
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	f, lf, err := a.Store.OpenLibraryFile(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not found")
		} else {
			writeErr(w, http.StatusInternalServerError, "internal error")
		}
		return
	}
	defer f.Close()
	disp := mime.FormatMediaType("attachment", map[string]string{"filename": lf.Name})
	if disp == "" {
		disp = "attachment"
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", disp)
	h.Set("ETag", `"`+lf.BlobHash+`"`)
	http.ServeContent(w, r, "", time.Time{}, f)
}
