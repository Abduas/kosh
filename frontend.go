package main

import (
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"sync"
)

// frontend serves the built React app. Paths that aren't files get
// index.html, so client-side routes work on reload.
func frontend(dist embed.FS) http.Handler {
	files, _ := fs.Sub(dist, "web/dist")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if _, err := fs.Stat(files, name); name == "" || err != nil {
			name = "index.html"
		}
		if _, err := fs.Stat(files, "index.html"); err != nil {
			http.Error(w, "Frontend not built. For development run `npm run dev` in web/ and open http://localhost:5173.", http.StatusNotFound)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if name == "index.html" {
			w.Header().Set("Content-Security-Policy", csp(files))
		}
		http.ServeFileFS(w, r, files, name)
	})
}

var (
	cspOnce  sync.Once
	cspValue string
	inlineJS = regexp.MustCompile(`(?s)<script>(.*?)</script>`)
)

// csp is the app page's Content-Security-Policy. Only Kosh's own code runs:
// no script from anywhere else, even if some text slipped into the page as
// HTML. The one inline script (the theme, set before first paint) is
// allowed by its hash. WebAssembly runs the QR and document readers; the
// document reader's English language data is the one thing fetched from
// another site (jsDelivr), as data, not code.
func csp(files fs.FS) string {
	cspOnce.Do(func() {
		page, _ := fs.ReadFile(files, "index.html")
		scripts := []string{"'self'", "'wasm-unsafe-eval'"}
		for _, m := range inlineJS.FindAllSubmatch(page, -1) {
			sum := sha256.Sum256(m[1])
			scripts = append(scripts, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
		}
		cspValue = strings.Join([]string{
			"default-src 'self'",
			"script-src " + strings.Join(scripts, " "),
			"worker-src 'self' blob:",
			"style-src 'self' 'unsafe-inline'",
			"img-src 'self' data: blob:",
			"font-src 'self' data:",
			"connect-src 'self' https://cdn.jsdelivr.net data: blob:",
			"media-src 'self' blob:",
			"object-src 'none'",
			"base-uri 'self'",
			"form-action 'self'",
			"frame-ancestors 'none'",
		}, "; ")
	})
	return cspValue
}
