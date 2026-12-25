// Package look is what every page that someone else sees is made of: the typeface and one
// sheet of components, over the tokens the app has too. Shared links, sending pages, the
// consent pages, the site and the window of the sending program all use it.
package look

import (
	"embed"
	"net/http"
	"path"
)

//go:embed page.css *.woff2
var files embed.FS

// Main is the typeface file a page can't do without, to be loaded ahead.
const Main = "nunito-sans-latin-wght-normal.woff2"

// CSS is the components. It loads the typeface from next to where it is served.
var CSS = func() []byte { b, _ := files.ReadFile("page.css"); return b }()

// Font serves the typeface under whatever address name comes from, and says whether it did.
func Font(w http.ResponseWriter, name string) bool {
	if path.Ext(name) != ".woff2" {
		return false
	}
	b, err := files.ReadFile(path.Base(name))
	if err != nil {
		return false
	}
	h := w.Header()
	h.Set("Content-Type", "font/woff2")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "public, max-age=604800")
	_, _ = w.Write(b)
	return true
}
