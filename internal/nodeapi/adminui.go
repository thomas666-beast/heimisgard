package nodeapi

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"net/http"
	"time"
)

//go:embed adminweb
var adminFS embed.FS

type adminAsset struct {
	body  []byte
	ctype string
	etag  string
}

var adminAssets = loadAdminAssets()

func loadAdminAssets() map[string]adminAsset {
	m := map[string]adminAsset{}
	add := func(urlPath, file, ctype string) {
		b, err := adminFS.ReadFile("adminweb/" + file)
		if err != nil {
			panic(err)
		}
		sum := sha256.Sum256(b)
		m[urlPath] = adminAsset{body: b, ctype: ctype, etag: `"` + hex.EncodeToString(sum[:8]) + `"`}
	}
	add("/", "index.html", "text/html; charset=utf-8")
	add("/admin.js", "admin.js", "text/javascript; charset=utf-8")
	add("/admin.css", "admin.css", "text/css; charset=utf-8")
	return m
}

const adminCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"media-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

func serveAdminAsset(w http.ResponseWriter, r *http.Request, a adminAsset) {
	h := w.Header()
	h.Set("Content-Type", a.ctype)
	h.Set("ETag", a.etag)
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", adminCSP)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.body))
}
