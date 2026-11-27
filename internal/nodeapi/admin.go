package nodeapi

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/thomas666-beast/heimisgard/internal/store"
)

const (
	adminPrefix = "/admin/api/"
	PruneGrace  = time.Hour
)

// Admin returns the localhost-only handler: write endpoints under
// /admin/api/ (token required), everything else is the public read-only API.
func (a *API) Admin(token string, maxUpload int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r.Host) {
			writeErr(w, http.StatusForbidden, "forbidden host")
			return
		}
		if !strings.HasPrefix(r.URL.Path, adminPrefix) {
			if as, ok := adminAssets[r.URL.Path]; ok {
				if r.Method != http.MethodGet && r.Method != http.MethodHead {
					methodNotAllowed(w, "GET, HEAD")
					return
				}
				serveAdminAsset(w, r, as)
				return
			}
			a.serve(w, r)
			return
		}
		if !authorized(r, token) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		a.adminRoute(w, r, maxUpload)
	})
}

func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func authorized(r *http.Request, token string) bool {
	const p = "Bearer "
	h := r.Header.Get("Authorization")
	if len(h) <= len(p) || !strings.EqualFold(h[:len(p)], p) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(h[len(p):]), []byte(token)) == 1
}

// LoadOrCreateToken reads the admin token at path, creating it on first use.
func LoadOrCreateToken(path string) (string, error) {
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(path); err == nil && st.Mode().Perm()&0o077 != 0 {
			return "", errors.New("admin token file is too permissive, want 0600")
		}
	}
	data, err := os.ReadFile(path)
	if err == nil {
		tok := strings.TrimSpace(string(data))
		if len(tok) < 32 {
			return "", errors.New("admin token file is too short")
		}
		return tok, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.WriteString(tok + "\n"); err != nil {
		_ = f.Close()
		return "", err
	}
	return tok, f.Close()
}

func adminFail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrExists):
		writeErr(w, http.StatusConflict, "already exists")
	case errors.Is(err, store.ErrTooLarge):
		writeErr(w, http.StatusRequestEntityTooLarge, "file too large")
	default:
		writeErr(w, http.StatusInternalServerError, "internal error")
	}
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil || dec.More() {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func parseID(w http.ResponseWriter, s string) (int64, bool) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not found")
		return 0, false
	}
	return id, true
}

func (a *API) adminRoute(w http.ResponseWriter, r *http.Request, maxUpload int64) {
	segs := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, adminPrefix), "/"), "/")
	m := r.Method
	switch {
	case len(segs) == 1 && segs[0] == "profile":
		switch m {
		case http.MethodGet:
			a.profile(w)
		case http.MethodPut:
			a.adminSetProfile(w, r)
		default:
			methodNotAllowed(w, "GET, PUT")
		}
	case len(segs) == 1 && segs[0] == "blobs":
		if m != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		a.adminUpload(w, r, maxUpload)
	case len(segs) == 1 && segs[0] == "prune":
		if m != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		n, err := a.Store.PruneBlobs(PruneGrace)
		if err != nil {
			adminFail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"removed": n})
	case len(segs) == 1 && segs[0] == "posts":
		if m != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		var in struct {
			Title string `json:"title"`
			Body  string `json:"body"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		p, err := a.Store.CreatePost(in.Title, in.Body)
		if err != nil {
			adminFail(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, p)
	case len(segs) == 2 && segs[0] == "posts":
		id, ok := parseID(w, segs[1])
		if !ok {
			return
		}
		switch m {
		case http.MethodPut:
			var in struct {
				Title string `json:"title"`
				Body  string `json:"body"`
			}
			if !readJSON(w, r, &in) {
				return
			}
			p, err := a.Store.UpdatePost(id, in.Title, in.Body)
			if err != nil {
				adminFail(w, err)
				return
			}
			writeJSON(w, http.StatusOK, p)
		case http.MethodDelete:
			a.adminDelete(w, a.Store.DeletePost(id))
		default:
			methodNotAllowed(w, "PUT, DELETE")
		}
	case len(segs) == 1 && segs[0] == "videos":
		if m != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		var in struct {
			Title       string `json:"title"`
			Description string `json:"description"`
			BlobHash    string `json:"blob_hash"`
			ThumbHash   string `json:"thumb_hash"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		v, err := a.Store.CreateVideo(in.Title, in.Description, in.BlobHash, in.ThumbHash)
		if err != nil {
			adminFail(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, v)
	case len(segs) == 2 && segs[0] == "videos":
		id, ok := parseID(w, segs[1])
		if !ok {
			return
		}
		if m != http.MethodDelete {
			methodNotAllowed(w, "DELETE")
			return
		}
		a.adminDelete(w, a.Store.DeleteVideo(id))
	case len(segs) == 1 && segs[0] == "library":
		if m != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		var in struct {
			Folder   string `json:"folder"`
			Name     string `json:"name"`
			BlobHash string `json:"blob_hash"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		f, err := a.Store.AddLibraryFile(in.Folder, in.Name, in.BlobHash)
		if err != nil {
			adminFail(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, f)
	case len(segs) == 2 && segs[0] == "library":
		id, ok := parseID(w, segs[1])
		if !ok {
			return
		}
		if m != http.MethodDelete {
			methodNotAllowed(w, "DELETE")
			return
		}
		a.adminDelete(w, a.Store.DeleteLibraryFile(id))
	default:
		writeErr(w, http.StatusNotFound, "not found")
	}
}

func (a *API) adminDelete(w http.ResponseWriter, err error) {
	if err != nil {
		adminFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) adminSetProfile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		AvatarHash  string `json:"avatar_hash"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := a.Store.SetProfile(in.Name, in.Description, in.AvatarHash); err != nil {
		adminFail(w, err)
		return
	}
	if a.OnProfileChange != nil {
		a.OnProfileChange()
	}
	a.profile(w)
}

func (a *API) adminUpload(w http.ResponseWriter, r *http.Request, maxUpload int64) {
	if r.ContentLength > maxUpload {
		writeErr(w, http.StatusRequestEntityTooLarge, "file too large")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+1)
	b, err := a.Store.PutBlob(r.Body, maxUpload)
	if err != nil {
		adminFail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, b)
}
