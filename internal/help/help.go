// Package help is the wiki: every feature explained, with pictures and a search. The
// Connect server and the self-hosted server serve it at /help, from inside the program, so
// it matches the version that runs. The apps only link to their server's (wiki.go).
//
// README.md says how to add a page or a picture.
package help

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"math"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"burrow/internal/look"
	"burrow/internal/product"
)

//go:embed pages web img
var files embed.FS

const (
	Path   = "/help"
	server = "Burrow" // the self-hosted server is called that in both editions
)

type Link struct{ Text, URL string }

// Options is what differs between the places that serve the wiki.
type Options struct {
	App string // the product's name; empty means the build's
	Nav []Link // the way back, at the end of the header

	Live fs.FS // for writers: read the pages from here, anew for each request
}

type page struct {
	Slug, Title, About string
	For                []string // who it is for: computer, android, server, connect
	Words              []string // what people type who don't know our word for it
	Related            []string
	Section            string
	HTML               template.HTML
	Heads              []head
	parts              []part
	links, shots       []string
	ids                map[string]bool
}

type section struct {
	ID, Title string
	Pages     []*page
}

type wiki struct {
	sections []*section
	pages    map[string]*page
	planned  map[string]string // slug to title: pages still to be written
	shots    map[string]*shot
	index    []byte
}

func hash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:4]) }

func hypot(a, b float64) float64 { return math.Hypot(a, b) }

var audiences = []struct{ id, text string }{
	{"computer", "{app} on Windows, Mac and Linux"},
	{"android", "{app} on Android"},
	{"server", "{server}, the self-hosted server"},
	{"connect", "your own {connect} server"},
}

func names(app string) *strings.Replacer {
	return strings.NewReplacer("{app}", app, "{connect}", app+" Connect", "{server}", server)
}

func build(files fs.FS, app string) (*wiki, error) {
	shots, err := loadShots(files)
	if err != nil {
		return nil, err
	}
	w := &wiki{pages: map[string]*page{}, planned: map[string]string{}, shots: shots}
	toc, err := fs.ReadFile(files, "pages/contents.txt")
	if err != nil {
		return nil, err
	}
	for _, l := range strings.Split(string(toc), "\n") {
		l = strings.TrimSpace(l)
		switch {
		case l == "" || strings.HasPrefix(l, "//"):
		case strings.HasPrefix(l, "# "):
			w.sections = append(w.sections, &section{ID: slugOf(l), Title: names(app).Replace(l[2:])})
		case len(w.sections) == 0:
			return nil, fmt.Errorf("contents.txt: %q comes before the first section", l)
		case strings.HasPrefix(l, "?"):
			slug, title, ok := strings.Cut(l[1:], " ")
			if !ok {
				return nil, fmt.Errorf("contents.txt: a planned page needs a title: %q", l)
			}
			w.planned[slug] = strings.TrimSpace(title)
		default:
			b, err := fs.ReadFile(files, "pages/"+l+".md")
			if err != nil {
				return nil, fmt.Errorf("contents.txt: %w", err)
			}
			if w.pages[l] != nil {
				return nil, fmt.Errorf("contents.txt has %s twice", l)
			}
			p, err := readPage(l, names(app).Replace(strings.ReplaceAll(string(b), "\r\n", "\n")), shots)
			if err != nil {
				return nil, fmt.Errorf("pages/%s.md: %w", l, err)
			}
			s := w.sections[len(w.sections)-1]
			p.Section = s.Title
			s.Pages = append(s.Pages, p)
			w.pages[l] = p
		}
	}
	return w, w.finish(files, app)
}

func readPage(slug, src string, shots map[string]*shot) (*page, error) {
	rest, ok := strings.CutPrefix(src, "---\n")
	meta, body, ok2 := strings.Cut(rest, "\n---\n")
	if !ok || !ok2 {
		return nil, fmt.Errorf("it has to start with its title and the rest between two --- lines")
	}
	p := &page{Slug: slug}
	list := func(s string) (out []string) {
		for _, v := range strings.Split(s, ",") {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	for _, l := range strings.Split(meta, "\n") {
		k, v, _ := strings.Cut(l, ":")
		v = strings.TrimSpace(v)
		switch k {
		case "title":
			p.Title = v
		case "about":
			p.About = v
		case "for":
			p.For = list(v)
		case "words":
			p.Words = list(v)
		case "related":
			p.Related = list(v)
		default:
			return nil, fmt.Errorf("don't know %q at the top of the page", l)
		}
	}
	if p.Title == "" || p.About == "" || len(p.For) == 0 || len(p.Words) == 0 {
		return nil, fmt.Errorf("title, about, for and words are all needed at the top")
	}
	for _, f := range p.For {
		known := false
		for _, a := range audiences {
			known = known || a.id == f
		}
		if !known {
			return nil, fmt.Errorf("for: %q isn't one of the places a page can be for", f)
		}
	}
	d := newDoc(shots)
	if err := d.blocks(strings.Split(strings.TrimSpace(body), "\n"), true); err != nil {
		return nil, err
	}
	if err := d.check(); err != nil {
		return nil, err
	}
	p.HTML, p.Heads, p.parts, p.links, p.shots, p.ids = template.HTML(d.out.String()), d.heads, d.parts, d.links, d.used, d.ids
	return p, nil
}

// finish checks what only the whole wiki can tell, and makes the search's index.
func (w *wiki) finish(files fs.FS, app string) error {
	for _, p := range w.pages {
		for _, l := range append(p.links, p.Related...) {
			slug, id, _ := strings.Cut(l, "#")
			to := p
			if slug != "" {
				to = w.pages[slug]
			}
			if to == nil || (id != "" && !to.ids[id]) {
				return fmt.Errorf("pages/%s.md links to %q, which isn't there", p.Slug, l)
			}
		}
	}
	type entry struct {
		U string      `json:"u"`
		T string      `json:"t"`
		S string      `json:"s"`
		W string      `json:"w"`
		P [][3]string `json:"p"`
	}
	var ix struct {
		App   string     `json:"app"` // says nothing in a question here
		Pages []entry    `json:"pages"`
		Same  [][]string `json:"same"`
	}
	for _, s := range w.sections {
		for _, p := range s.Pages {
			e := entry{U: p.Slug, T: p.Title, S: s.Title, W: strings.Join(p.Words, "\n")}
			for i, x := range p.parts {
				if i == 0 {
					x.Text = strings.TrimSpace(p.About + "\n" + x.Text)
				}
				e.P = append(e.P, [3]string{x.ID, x.Head, x.Text})
			}
			ix.Pages = append(ix.Pages, e)
		}
	}
	ix.App = app
	b, err := fs.ReadFile(files, "pages/words.txt")
	if err != nil {
		return err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "//") {
			ix.Same = append(ix.Same, strings.Fields(l))
		}
	}
	w.index, err = json.Marshal(ix)
	return err
}

// ---- serving ----

type handler struct {
	opt  Options
	fs   fs.FS
	once sync.Once
	tmpl *template.Template
	w    *wiki
	zip  []byte
	err  error
}

// Handler serves /help and everything below it. The pages are made when they are first
// asked for.
func Handler(o Options) http.Handler {
	if o.App == "" {
		o.App = product.Name
	}
	if o.Live != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (&handler{opt: o, fs: o.Live}).ServeHTTP(w, r) })
	}
	return &handler{opt: o, fs: files}
}

func (h *handler) start() {
	if h.tmpl, h.err = template.New("").Funcs(template.FuncMap{
		"asset": func(f string) string { // a new version of the program is a new address
			b, _ := fs.ReadFile(h.fs, "web/"+f)
			return Path + "/" + f + "?v=" + hash(b)
		},
		"audience": func(who []string) string {
			var out []string
			for _, a := range audiences {
				for _, x := range who {
					if x == a.id {
						out = append(out, names(h.opt.App).Replace(a.text))
					}
				}
			}
			if n := len(out); n > 1 {
				return strings.Join(out[:n-1], ", ") + ", and " + out[n-1]
			}
			return strings.Join(out, "")
		},
		"page": func(slug string) *page { return h.w.pages[slug] },
		"path": func() string { return Path },
		"home": func(d map[string]any) map[string]any { // the search is in the page itself, not above it
			d["Home"] = true
			return d
		},
	}).ParseFS(h.fs, "web/*.html"); h.err != nil {
		return
	}
	if h.w, h.err = build(h.fs, h.opt.App); h.err != nil {
		return
	}
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	_, _ = z.Write(h.w.index)
	_ = z.Close()
	h.zip = b.Bytes()
}

var types = map[string]string{".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".svg": "image/svg+xml", ".webp": "image/webp"}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	h.once.Do(h.start)
	if h.err != nil { // the tests build every page, so this is a mistake in the build
		http.Error(w, "The help pages couldn't be shown: "+h.err.Error(), http.StatusInternalServerError)
		return
	}
	hd := w.Header()
	hd.Set("X-Content-Type-Options", "nosniff")
	hd.Set("Referrer-Policy", "no-referrer")
	name := strings.Trim(strings.TrimPrefix(r.URL.Path, Path), "/")
	switch ext := path.Ext(name); {
	case name == "search.json":
		b := h.w.index
		hd.Set("Content-Type", "application/json")
		hd.Set("Vary", "Accept-Encoding")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			hd.Set("Content-Encoding", "gzip")
			b = h.zip
		}
		send(w, r, b)
	case look.Font(w, name):
	case types[ext] != "":
		if !strings.HasPrefix(name, "img/") {
			name = "web/" + name
		}
		b, err := fs.ReadFile(h.fs, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		hd.Set("Content-Type", types[ext])
		if r.URL.Query().Get("v") != "" {
			hd.Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		send(w, r, b)
	case name == "":
		h.render(w, r, http.StatusOK, "home", nil)
	case h.w.pages[name] != nil:
		h.render(w, r, http.StatusOK, "page", h.w.pages[name])
	default:
		h.render(w, r, http.StatusNotFound, "missing", nil)
	}
}

func send(w http.ResponseWriter, r *http.Request, b []byte) {
	hd := w.Header()
	hd.Set("ETag", `"`+hash(b)+hd.Get("Content-Encoding")+`"`)
	if hd.Get("Cache-Control") == "" {
		hd.Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
}

func (h *handler) render(w http.ResponseWriter, r *http.Request, status int, name string, p *page) {
	var b bytes.Buffer
	err := h.tmpl.ExecuteTemplate(&b, name, map[string]any{"App": h.opt.App, "Nav": h.opt.Nav, "Sections": h.w.sections, "Page": p, "Home": false})
	if err != nil {
		http.Error(w, "This page couldn't be shown.", http.StatusInternalServerError)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", "text/html; charset=utf-8")
	hd.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; font-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
	if status != http.StatusOK {
		hd.Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		_, _ = w.Write(b.Bytes())
		return
	}
	send(w, r, b.Bytes())
}
