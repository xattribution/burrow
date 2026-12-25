package help

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"burrow/internal/product"
)

func built(t *testing.T) *wiki {
	t.Helper()
	w, err := build(files, product.Name)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// Every page can be read, every link and heading it names is there, and every number in a
// picture is a step next to it: build refuses the rest.
func TestPages(t *testing.T) {
	w := built(t)
	used, inContents := map[string]bool{}, map[string]bool{}
	for slug, p := range w.pages {
		inContents[slug] = true
		for _, s := range p.shots {
			used[s] = true
		}
		b, _ := files.ReadFile("pages/" + slug + ".md")
		src := string(b)
		src = regexp.MustCompile("(?m)^\\| (?:[^|`]|`[^`]*`|\\\\\\|)+").ReplaceAllString(src, "") // messages are quoted as they are
		src = regexp.MustCompile("`[^`\n]*`").ReplaceAllString(src, "code")
		for f := range readList(t) { // and so are the app's other words
			for _, part := range strings.Split(strings.TrimRight(f.text, "."), dots) {
				if len(part) > 12 {
					src = strings.ReplaceAll(src, part, "words")
				}
			}
		}
		for re, why := range map[string]string{
			`[\x{2013}\x{2014}]`:    "no dashes between words; two sentences are clearer",
			`!(?:[^\[]|$)`:          "no exclamation marks",
			`\b` + product.Name:     "write {app}: the name may change",
			`(?i)\b(simply|just)\b`: "leave it out",
			`(?i)\bplease\b`:        "leave it out",
			`[ \t]+(?:\n|$)`:        "space at the end of a line",
			`\{[a-z]+\}`:            "",
		} {
			for _, m := range regexp.MustCompile(re).FindAllString(src, -1) {
				if why == "" {
					if m != "{app}" && m != "{connect}" && m != "{server}" {
						t.Errorf("%s: %s isn't a name", slug, m)
					}
					continue
				}
				t.Errorf("%s: %q: %s", slug, m, why)
			}
		}
		if strings.HasSuffix(p.Title, ".") || !strings.HasSuffix(p.About, ".") {
			t.Errorf("%s: a title has no full stop, and about is whole sentences", slug)
		}
		for r := range w.planned {
			if r == slug {
				t.Errorf("%s is written, so take the ? line out of contents.txt", slug)
			}
		}
	}
	list, _ := fs.Glob(files, "pages/*.md")
	for _, f := range list {
		if s := strings.TrimSuffix(filepath.Base(f), ".md"); !inContents[s] {
			t.Errorf("%s isn't in contents.txt, so nobody finds it", f)
		}
	}
	for s := range w.shots {
		if !used[s] {
			t.Errorf("the picture %s is on no page", s)
		}
	}
}

func TestMistakesAreCaught(t *testing.T) {
	shots := map[string]*shot{"pic": {Name: "pic", Wide: view{W: 10, H: 10, ver: "12345678", Marks: []mark{{N: 3}}}}}
	for src, want := range map[string]string{
		"1. One\n3. Three":                        "step 2 has the number 3",
		"1. One\n\n   ![What it shows here](pic)": "has the number 3",
		"![What it shows here](nope)":             "there is no picture",
		"![short](pic)":                           "needs words",
		"## Twice\n\n## Twice":                    "there twice",
		"Some **bold text":                        "not closed",
		"[a link](/elsewhere)":                    "a link goes to",
		"| a | b |\n|---|---|\n| 1 |":             "1 cells",
		"```\ncode":                               "has no end",
	} {
		d := newDoc(shots)
		err := d.blocks(strings.Split(src, "\n"), true)
		if err == nil {
			err = d.check()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", src, err, want)
		}
	}
	d := newDoc(shots)
	if err := d.blocks(strings.Split("1. One\n2. Two\n\n   ![What it shows here](pic)\n3. Three <b>\n\nEnd", "\n"), true); err != nil || d.check() != nil {
		t.Error(err, d.check())
	}
	if s := d.out.String(); strings.Contains(s, "Three <b>") || strings.Count(s, "<ol>") != 1 {
		t.Errorf("text isn't escaped, or the list is broken up: %s", s)
	}
}

// A picture is as old as its description, or shoot.mjs has to run again.
func TestPictures(t *testing.T) {
	recipes, _ := filepath.Glob("shots/*.json")
	w, total := built(t), int64(0)
	for _, f := range recipes {
		b, _ := os.ReadFile(f)
		sum := sha256.Sum256(b)
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		if s := w.shots[name]; s == nil {
			t.Errorf("%s was never taken: node internal/help/shoot.mjs %s", name, name)
		} else if s.Recipe != hex.EncodeToString(sum[:])[:12] {
			t.Errorf("%s has changed since the picture was taken: node internal/help/shoot.mjs %s", f, name)
		}
	}
	if len(recipes) != len(w.shots) {
		t.Errorf("%d descriptions and %d pictures", len(recipes), len(w.shots))
	}
	all, _ := filepath.Glob("img/*")
	for _, f := range all {
		if i, err := os.Stat(f); err == nil {
			total += i.Size()
		}
	}
	if total > 12<<20 {
		t.Errorf("the pictures take %d MB; 12 is the limit, because every program carries them", total>>20)
	}
	over := func(a, b rect) bool { return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H }
	for _, s := range w.shots {
		for size, v := range s.views() {
			for i, m := range v.Marks {
				if m.Line == nil || m.Badge.X < 0 || m.Badge.Y < 0 || m.Badge.X+m.Badge.W > float64(v.W) || m.Badge.Y+m.Badge.H > float64(v.H) {
					t.Errorf("%s (%s): mark %d isn't all in the picture", s.Name, size, i+1)
				}
				for k, o := range v.Marks {
					if over(m.Badge, o.Ring) || (k != i && over(m.Badge, o.Badge)) {
						t.Errorf("%s (%s): mark %d lies on something of mark %d", s.Name, size, i+1, k+1)
					}
				}
			}
		}
	}
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestServed(t *testing.T) {
	h := Handler(Options{App: "Testname", Nav: []Link{{"Start", "/"}}})
	inline := regexp.MustCompile(`<style|\sstyle=|\son[a-z]+=|<script(?:>| [^>]*>[^<])|javascript:`)
	ref := regexp.MustCompile(`(?:src|href|data-code|data-index)="(/help[^"#]*)`)
	seen := map[string]bool{}
	todo := []string{"/help", "/help/"}
	for len(todo) > 0 {
		at := todo[0]
		todo = todo[1:]
		if seen[at] {
			continue
		}
		seen[at] = true
		w := get(t, h, at)
		if w.Code != 200 {
			t.Errorf("%s: %d", at, w.Code)
		}
		if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			continue
		}
		b := w.Body.String()
		if m := inline.FindString(b); m != "" {
			t.Errorf("%s: the security policy blocks %q", at, m)
		}
		if strings.Contains(b, product.Name) || strings.Contains(b, "{app}") {
			t.Errorf("%s doesn't use the name of the place it is served from", at)
		}
		for _, m := range ref.FindAllStringSubmatch(b, -1) {
			todo = append(todo, strings.ReplaceAll(m[1], "&amp;", "&"))
		}
	}
	if len(seen) < 60 {
		t.Errorf("only %d addresses found from the front page", len(seen))
	}
	if w := get(t, h, "/help/no-such-page"); w.Code != 404 || !strings.Contains(w.Body.String(), "Search help") {
		t.Errorf("a missing page: %d", w.Code)
	}
	for _, p := range []string{"/help/pages.html", "/help/img/../pages/drive.md", "/help/features.txt", "/help/web/help.css"} {
		if w := get(t, h, p); w.Code != 404 {
			t.Errorf("%s is served: %d", p, w.Code)
		}
	}
	r := httptest.NewRequest("GET", "/help/search.json", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	z := httptest.NewRecorder()
	h.ServeHTTP(z, r)
	if z.Header().Get("Content-Encoding") != "gzip" || !bytes.HasPrefix(z.Body.Bytes(), []byte{0x1f, 0x8b}) {
		t.Error("the index isn't sent small")
	}
}

// The app, the website and the self-hosted server link to pages by name.
func TestLinksFromOutside(t *testing.T) {
	w := built(t)
	for _, g := range []string{"web/*.js", "web/app/*.js", "internal/broker/site/*"} {
		fs, _ := filepath.Glob("../../" + g)
		for _, f := range fs {
			b, _ := os.ReadFile(f)
			for _, m := range regexp.MustCompile(`["'/]help/([a-z0-9-]+)(?:#([a-z0-9-]+))?["']|\bhow\('([a-z0-9-]+)(?:#([a-z0-9-]+))?'`).FindAllStringSubmatch(string(b), -1) {
				p := w.pages[m[1]+m[3]]
				if id := m[2] + m[4]; p == nil || (id != "" && !p.ids[id]) {
					t.Errorf("%s links to help page %s, which isn't there", f, m[0])
				}
			}
		}
	}
	// the app doesn't put help beside what it is about; it has one way in
	for _, f := range []string{"nav.js", "server.js", "settings.js"} {
		if b, _ := os.ReadFile("../../web/app/" + f); !strings.Contains(string(b), "helpURL()") {
			t.Errorf("no way to the help in %s", f)
		}
	}
}

func TestTokensAreTheApps(t *testing.T) {
	for a, b := range map[string]string{"web/tokens.css": "../../web/app/tokens.css", "web/icon.svg": "../../web/app/icon.svg"} {
		x, err := os.ReadFile(a)
		y, err2 := os.ReadFile(b)
		if err != nil || err2 != nil || !bytes.Equal(x, y) {
			t.Errorf("%s has to be a copy of %s", a, b)
		}
	}
}

// The search runs in the browser; here Node runs it on the real index.
func TestSearch(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("needs Node")
	}
	f := filepath.Join(t.TempDir(), "search.json")
	ix := built(t).index
	if !json.Valid(ix) {
		t.Fatal("the index isn't JSON")
	}
	if err := os.WriteFile(f, ix, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, "search_test.mjs", f).CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
