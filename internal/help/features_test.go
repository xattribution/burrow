package help

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"burrow/internal/product"
)

// The list of everything the wiki has to explain is read from the code, and features.txt
// says for each where it is explained. So something new in the app, or a changed message,
// fails here until someone has said which page it is on, and the page has its words.

var update = flag.Bool("update", false, "bring features.txt in line with the code")

const dots = "\u2026" // stands for what is only known while the program runs

// what the kinds are, in the order of the file
var kinds = []struct{ name, what string }{
	{"screen", "screens of the app and of its first run"},
	{"dialog", "dialogs and questions"},
	{"action", "entries in menus"},
	{"setting", "rows and sections"},
	{"button", "buttons"},
	{"message", "messages, notices and empty screens"},
	{"tool", "what an AI can call"},
	{"phone", "words on the Android app's screens"},
	{"web", "sections of the self-hosted server's own pages"},
	{"error", "errors of the programs"},
	{"env", "environment variables"},
	{"page", "pages of the Connect server"},
	{"route", "addresses the app and the self-hosted server answer"},
}

type feature struct{ kind, text string }

func read(t *testing.T, globs ...string) string {
	t.Helper()
	var b strings.Builder
	for _, g := range globs {
		fs, err := filepath.Glob("../../" + g)
		if err != nil || len(fs) == 0 {
			t.Fatalf("nothing at %s", g)
		}
		for _, f := range fs {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			c, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			b.Write(c)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// a string in JavaScript, with what is filled in as dots
const js = "(?:'((?:[^'\\\\\n]|\\\\.)+)'|`((?:[^`\\\\]|\\\\.)+)`)"

var (
	reU    = regexp.MustCompile(`\\u([0-9a-fA-F]{4})`)
	reHole = regexp.MustCompile("\\$\\{(?:[^{}`]|`[^`]*`|\\{[^{}]*\\})*\\}")
	reVerb = regexp.MustCompile(`%[+#]?[-0-9.]*[sdqvfwxTtcgp]`)
)

func jsText(s string) string {
	s = strings.NewReplacer("${APP}", "{app}", "${CONNECT}", "{connect}").Replace(s)
	for range 3 {
		s = reHole.ReplaceAllString(s, dots)
	}
	s = reU.ReplaceAllStringFunc(s, func(x string) string { n, _ := strconv.ParseUint(x[2:], 16, 32); return string(rune(n)) })
	return clean(strings.NewReplacer(`\\`, `\`, `\`, "").Replace(s))
}

// spoken gives the strings that can end up as argument n of the calls of fn: also both
// halves of a condition, but not what is handed to a call inside it or compared with.
func spoken(src, fn string, n int) (out []string) {
	for _, m := range regexp.MustCompile(`(?:^|[^A-Za-z.'])(?:`+fn+`)\(`).FindAllStringIndex(src, -1) {
		depth, arg, last := 0, 0, byte(' ')
		for i := m[1]; i < len(src); i++ {
			switch c := src[i]; c {
			case '\'', '`':
				e := i + 1
				for holes := 0; e < len(src) && (src[e] != c || holes > 0); e++ {
					switch {
					case src[e] == '\\':
						e++
					case c == '`' && strings.HasPrefix(src[e:], "${"):
						holes++
					case c == '`' && src[e] == '}' && holes > 0:
						holes--
					}
				}
				if e >= len(src) {
					return out
				}
				if arg == n && last != '=' {
					out = append(out, jsText(src[i+1:e]))
				}
				i = e
			case '(':
				if last != ' ' && last != '(' && last != '?' && last != ':' && last != '[' && last != '|' && last != '&' && last != ',' { // a call
					for d := 1; d > 0 && i+1 < len(src); {
						i++
						switch src[i] {
						case '(':
							d++
						case ')':
							d--
						}
					}
				} else {
					depth++
				}
			case '[', '{':
				depth++
			case ')', ']', '}':
				depth--
			case ',':
				if depth == 0 {
					arg++
				}
			}
			if depth < 0 || arg > n {
				break
			}
			if src[i] != ' ' || last != '=' {
				last = src[i]
			}
		}
	}
	return out
}

func clean(s string) string {
	s = strings.NewReplacer("\u2019", "'", "\u2018", "'", "\u201c", `"`, "\u201d", `"`, "\n", " ", "\t", " ").Replace(s)
	for strings.Contains(s, dots+dots) {
		s = strings.ReplaceAll(s, dots+dots, dots)
	}
	return strings.TrimSpace(s)
}

// goErrors finds the sentences the Go programs answer or fail with.
func goErrors(t *testing.T) (out []string) {
	var text func(e ast.Expr) string
	text = func(e ast.Expr) string {
		switch e := e.(type) {
		case *ast.BasicLit:
			if e.Kind == token.STRING {
				s, _ := strconv.Unquote(e.Value)
				return s
			}
		case *ast.BinaryExpr:
			return text(e.X) + text(e.Y)
		case *ast.ParenExpr:
			return text(e.X)
		case *ast.SelectorExpr:
			if x, ok := e.X.(*ast.Ident); ok && x.Name == "product" {
				return map[string]string{"Name": "{app}", "Connect": "{connect}"}[e.Sel.Name]
			}
		case *ast.CallExpr:
			if f, ok := e.Fun.(*ast.SelectorExpr); ok && f.Sel.Name == "Sprintf" {
				return reVerb.ReplaceAllString(text(e.Args[0]), dots)
			}
		}
		return dots
	}
	add := func(e ast.Expr) {
		if s := clean(reVerb.ReplaceAllString(text(e), dots)); strings.Contains(strings.Trim(s, dots+": "), " ") {
			out = append(out, s)
		}
	}
	for _, g := range []string{"*.go", "internal/account/*.go", "internal/broker/*.go", "internal/drive/*.go", "cmd/burrow-connect/*.go", "desktop/*.go"} {
		fs, _ := filepath.Glob("../../" + g)
		for _, f := range fs {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			p, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(p, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					name := ""
					switch f := n.Fun.(type) {
					case *ast.Ident:
						name = f.Name
					case *ast.SelectorExpr:
						if x, ok := f.X.(*ast.Ident); ok {
							name = x.Name + "." + f.Sel.Name
						}
					}
					at := map[string]int{"errors.New": 0, "fmt.Errorf": 0, "httpErr": 2, "fail": 2, "http.Error": 1}
					if i, ok := at[name]; ok && len(n.Args) > i {
						add(n.Args[i])
					}
					if name == "append" && len(n.Args) == 2 { // the Connect server's settings
						if x, ok := n.Args[0].(*ast.Ident); ok && x.Name == "bad" {
							add(n.Args[1])
						}
					}
				case *ast.CompositeLit:
					if x, ok := n.Type.(*ast.Ident); ok && len(n.Elts) > 1 {
						switch x.Name {
						case "fault":
							add(n.Elts[1])
						case "Error":
							add(n.Elts[0])
						}
					}
				}
				return true
			})
		}
	}
	return out
}

func features(t *testing.T) []feature {
	seen := map[feature]bool{}
	add := func(kind, s string) {
		if s = strings.TrimSpace(s); s != "" && s != dots {
			seen[feature{kind, s}] = true
		}
	}
	find := func(kind, src, re string) {
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(src, -1) {
			add(kind, jsText(strings.Join(m[1:], "")))
		}
	}

	app := read(t, "web/app/*.js")
	titles := regexp.MustCompile(`const TITLES = \{(.*)\};`).FindStringSubmatch(app)
	if titles == nil {
		t.Fatal("main.js has no TITLES any more")
	}
	find("screen", titles[1], `: '([^']+)'`)
	find("action", app, `\[`+js+`, '[a-z]+', \(?[a-z(]`)
	find("dialog", app, `\bconfirm\(\{ title: `+js)
	find("message", app, `\breturn `+"(?:'(This link only[^']+)'|`(This link only[^`]+)`)")
	for _, c := range []struct {
		kind, fn string
		arg      int
	}{
		{"screen", "screen", 1}, {"screen", "gate", 0}, {"dialog", "dialog", 0}, {"dialog", "panel", 0},
		{"setting", "section", 0}, {"setting", "row", 0}, {"setting", "extra", 0}, {"button", "btn", 0},
		{"message", "empty", 0}, {"message", "notice", 1}, {"message", "fail", 1}, {"message", "Error", 0}, {"message", "toast", 0},
	} {
		for _, x := range spoken(app, c.fn, c.arg) {
			add(c.kind, x)
		}
	}

	find("tool", read(t, "mcp.go", "aidevices.go"), `Name: "([a-z_]+)", group`)

	// both editions of the app: what they share, and Netspline's own screens (ui/net/Kit.kt has their parts)
	phone, net := "android/app/src/main/kotlin/io/github/xattribution/burrow/ui/", "android/app/src/netspline/kotlin/io/github/xattribution/burrow/ui/"
	says := `(?:\b(?:Text|EditionButton)\(\s*|title = |contentDescription = |label = )"((?:[^"\\\n]|\\.)+)"`
	own := `(?:\b(?:Text|Button|Line|Item|Head|Title|Top|Empty|Confirm|Ask|NameAsk|ToggleRow|Label|Page|Pane|section|AskLine|Brand)\(\s*|title = |label = )"((?:[^"\\\n]|\\.)+)"`
	words := append(regexp.MustCompile(says).FindAllStringSubmatch(read(t, phone+"*.kt", phone+"*/*.kt"), -1), regexp.MustCompile(own).FindAllStringSubmatch(read(t, net+"*.kt", net+"*/*.kt"), -1)...)
	for _, m := range words {
		s := regexp.MustCompile(`\$\{[^}]*\}|\$[A-Za-z.]+`).ReplaceAllString(m[1], dots)
		if strings.Contains(s, "${") { // the end of the string is inside what is filled in
			s = s[:strings.Index(s, "${")] + dots
		}
		add("phone", clean(strings.ReplaceAll(s, `\`, "")))
	}
	find("web", read(t, "web/app.js"), `\blink\(`+js+`, '[a-z]+'`)
	find("web", read(t, "web/app.js"), `h\('h[12]', \{[^}]*\}, `+js)

	for _, e := range goErrors(t) {
		add("error", e)
	}

	for _, m := range regexp.MustCompile(`"(BURROW_[A-Z_]+[A-Z])"`).FindAllStringSubmatch(read(t, "*.go", "cmd/burrow-connect/*.go", "desktop/*.go", "internal/*/*.go"), -1) {
		if !strings.Contains(m[1], "_TEST") {
			add("env", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`(?:get|secret|num)\("([A-Z_]+)"|"([A-Z_]{4,})": `).FindAllStringSubmatch(read(t, "cmd/burrow-connect/settings.go"), -1) {
		add("env", "BURROW_CONNECT_"+m[1]+m[2])
	}

	find("page", read(t, "internal/broker/server.go"), `page\("(?:GET|POST) (/[^"]*)"`)
	for _, m := range regexp.MustCompile(`"((?:GET |POST |PUT |PATCH |DELETE )?/(?:api|mcp|s|open|ticket|healthz)[^"]*)"[,:]`).FindAllStringSubmatch(read(t, "appapi.go", "api.go", "devices.go", "writes.go"), -1) {
		add("route", m[1])
	}

	var out []feature
	for f := range seen {
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b feature) int { return strings.Compare(a.kind+"\x00"+a.text, b.kind+"\x00"+b.text) })
	return out
}

const listed = "features.txt"

func readList(t *testing.T) map[feature]string {
	out := map[feature]string{}
	b, err := os.ReadFile(listed)
	if err != nil && !*update {
		t.Fatal(err)
	}
	kind := ""
	for i, l := range strings.Split(string(b), "\n") {
		if k, ok := strings.CutPrefix(l, "== "); ok {
			kind, _, _ = strings.Cut(k, ":")
			continue
		}
		if l == "" || strings.HasPrefix(l, "//") {
			continue
		}
		where, text, ok := strings.Cut(l, " | ")
		if !ok || kind == "" {
			t.Fatalf("%s:%d: a line is a place, \" | \" and the words", listed, i+1)
		}
		out[feature{kind, text}] = strings.TrimSpace(where)
	}
	return out
}

func writeList(t *testing.T, fs []feature, where map[feature]string) {
	var b strings.Builder
	b.WriteString(`// Everything the wiki has to explain, read from the code by features_test.go, and where it
// does. A line is a place and the words, as people see them. The place is one of
//   page or page#heading   it is explained there, and the words are on the page
//   later:page             a page still to be written (a ? line in pages/contents.txt)
//   never: reason          nobody needs a page for it
//   ?                      new, and not decided: the test fails
// After a change in the app: go test ./internal/help -run Features -update
`)
	for _, k := range kinds {
		fmt.Fprintf(&b, "\n== %s: %s\n", k.name, k.what)
		for _, f := range fs {
			if f.kind == k.name {
				w := where[f]
				if w == "" {
					w = "?"
				}
				fmt.Fprintf(&b, "%s | %s\n", w, f.text)
			}
		}
	}
	if err := os.WriteFile(listed, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// onPage reports whether the words are there, whatever is in the places of the dots.
func onPage(text, words string) bool {
	low := strings.ToLower(clean(strings.ReplaceAll(text, "\n", " ")))
	words = strings.TrimRight(strings.ToLower(names(product.Name).Replace(words)), ".?:"+dots+" ")
	ps := strings.Split(strings.TrimLeft(words, dots+" "), dots)
	for i := range ps {
		ps[i] = regexp.QuoteMeta(ps[i])
	}
	return regexp.MustCompile(strings.Join(ps, `.{1,80}?`)).MatchString(low)
}

func TestFeatures(t *testing.T) {
	fs, where := features(t), readList(t)
	if *update {
		writeList(t, fs, where)
		where = readList(t)
	}
	w, err := build(files, product.Name)
	if err != nil {
		t.Fatal(err)
	}
	later, never := 0, 0
	for _, f := range fs {
		at, ok := where[f]
		delete(where, f)
		if !ok || at == "?" || at == "" {
			t.Errorf("no page explains the %s %q; add it to %s", f.kind, f.text, listed)
			continue
		}
		if why, ok := strings.CutPrefix(at, "never:"); ok {
			never++
			if len(strings.TrimSpace(why)) < 8 {
				t.Errorf("%s %q: say why it needs no page", f.kind, f.text)
			}
			continue
		}
		if slug, ok := strings.CutPrefix(at, "later:"); ok {
			later++
			if w.planned[slug] == "" {
				t.Errorf("%s %q is to be explained on %q, which isn't planned in contents.txt (or is written by now)", f.kind, f.text, slug)
			}
			continue
		}
		slug, id, _ := strings.Cut(at, "#")
		p := w.pages[slug]
		if p == nil || (id != "" && !p.ids[id]) {
			t.Errorf("%s %q points to %s, which isn't there", f.kind, f.text, at)
			continue
		}
		if f.kind == "route" || f.kind == "page" {
			continue
		}
		text := p.Title + "\n"
		for _, x := range p.parts {
			if id == "" || x.ID == id {
				text += x.Head + "\n" + x.Text + "\n"
			}
		}
		if !onPage(text, f.text) {
			t.Errorf("%s doesn't have the words of the %s %q", at, f.kind, f.text)
		}
	}
	for f := range where {
		t.Errorf("the %s %q isn't in the code any more; -update takes it off the list", f.kind, f.text)
	}
	t.Logf("%d features: %d explained, %d on pages still to be written, %d that need none", len(fs), len(fs)-later-never, later, never)
	if os.Getenv("HELP_COMPLETE") != "" && later > 0 {
		t.Errorf("%d features are still without their page", later)
	}
}
