// Package sendpage is the page behind a link to someone who receives files, /send#<code>:
// the small program for it, and sending right here in the browser. The Connect server and
// a device that receives without an account both serve it. The code comes after the #, so
// a server never sees it.
package sendpage

import (
	"embed"
	"html/template"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"burrow/internal/look"
	"burrow/internal/product"
)

//go:embed page.html page.js send.css tokens.css icon.svg
var files embed.FS

var page = template.Must(template.ParseFS(files, "page.html"))

// Page is what a server says about itself.
type Page struct {
	Name string // the product
	Here bool   // the files go to this server itself, not to one behind it
	Dir  string // where the sending programs are, made by desktop/package/send.sh; "" has none
}

type program struct {
	System string `json:"system"` // windows, mac, or terminal: started with a line to paste
	File   string `json:"file"`
	Size   int64  `json:"size"`
}

const base = product.ID + "-send"

// Programs are the files people can get, and nothing else in the folder. The names of
// those for a terminal end the way uname says it, so that one line fits all.
var programs = []program{
	{System: "windows", File: base + ".exe"},
	{System: "mac", File: base + ".dmg"},
	{System: "terminal", File: base + "-Linux-x86_64"},
	{System: "terminal", File: base + "-Linux-aarch64"},
	{System: "terminal", File: base + "-Darwin-arm64"},
	{System: "terminal", File: base + "-Darwin-x86_64"},
}

func (p Page) list() []program {
	out := []program{}
	if p.Dir == "" {
		return out
	}
	for _, g := range programs {
		if fi, err := os.Stat(filepath.Join(p.Dir, g.File)); err == nil && fi.Mode().IsRegular() {
			g.Size = fi.Size()
			out = append(out, g)
		}
	}
	return out
}

// Has says whether there is a program to get here.
func (p Page) Has() bool { return len(p.list()) > 0 }

const csp = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; font-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'"

// Routes adds the page, what it loads and the programs.
func (p Page) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /send", p.show)
	mux.HandleFunc("GET /send/page/{file}", Asset)
	mux.HandleFunc("GET /send/get/{file}", p.get)
}

func (p Page) show(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, map[string]any{"Name": p.Name, "Here": p.Here, "Base": base, "Programs": p.list()})
}

var types = map[string]string{".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".svg": "image/svg+xml"}

// Asset serves a style, script or picture. The window of the sending program (desktop/send)
// uses some of them too.
func Asset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if look.Font(w, name) {
		return
	}
	b, err := files.ReadFile(path.Base(name))
	if name == "send.css" {
		b = append(slices.Clone(look.CSS), b...)
	}
	if types[path.Ext(name)] == "" || err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", types[path.Ext(name)])
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(b)
}

func (p Page) get(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	for _, g := range p.list() {
		if g.File != name {
			continue
		}
		f, err := os.Open(filepath.Join(p.Dir, name))
		if err != nil {
			break
		}
		defer f.Close()
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{}) // on a slow line too
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-cache")
		// No file name here: the page gives it one that holds the code (receive.InName).
		http.ServeContent(w, r, "", modified(f), f)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, "This server doesn't have that program.\n")
}

func modified(f *os.File) time.Time {
	if fi, err := f.Stat(); err == nil {
		return fi.ModTime()
	}
	return time.Time{}
}
