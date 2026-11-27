package relay

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"net/http"
	"time"
)

//go:embed web
var webFS embed.FS

type asset struct {
	body  []byte
	ctype string
	etag  string
}

var assets = loadAssets()

func loadAssets() map[string]asset {
	m := map[string]asset{}
	add := func(urlPath, file, ctype string) {
		b, err := webFS.ReadFile("web/" + file)
		if err != nil {
			panic(err)
		}
		sum := sha256.Sum256(b)
		m[urlPath] = asset{body: b, ctype: ctype, etag: `"` + hex.EncodeToString(sum[:8]) + `"`}
	}
	add("/", "index.html", "text/html; charset=utf-8")
	add("/assets/app.js", "app.js", "text/javascript; charset=utf-8")
	add("/assets/directory.js", "directory.js", "text/javascript; charset=utf-8")
	add("/assets/style.css", "style.css", "text/css; charset=utf-8")
	return m
}

const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; " +
	"img-src http: https: data:; media-src http: https:; connect-src http: https:; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

func serveAsset(w http.ResponseWriter, r *http.Request, a asset) {
	h := w.Header()
	h.Set("Content-Type", a.ctype)
	h.Set("ETag", a.etag)
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy", contentSecurityPolicy)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.body))
}
