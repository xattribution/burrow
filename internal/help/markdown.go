package help

import (
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
)

// The pages use a small, strict part of Markdown: what isn't understood is an error, not
// a surprise on the page. README.md lists what there is.

type head struct{ ID, Text string }

// part is a stretch of a page under one heading, as plain text for the search. The first
// has no heading. Each block is a line of its own.
type part struct{ ID, Head, Text string }

type doc struct {
	out   strings.Builder
	parts []part
	heads []head // the ## ones, for "On this page"
	links []string
	shots map[string]*shot
	ids   map[string]bool
	seen  map[int]bool // the steps of the list being read, to check a picture's numbers
	refs  []numbered
	used  []string
}

// numbered is a picture with numbers, and the steps they must match.
type numbered struct {
	shot  string
	steps map[int]bool
}

func (d *doc) text(s string) {
	p := &d.parts[len(d.parts)-1]
	if s = strings.TrimSpace(s); s != "" {
		if p.Text != "" {
			p.Text += "\n"
		}
		p.Text += s
	}
}

func newDoc(shots map[string]*shot) *doc {
	return &doc{shots: shots, ids: map[string]bool{}, parts: []part{{}}}
}

var (
	reFigure  = regexp.MustCompile(`^!\[([^\]]*)\]\(([a-z0-9-]+)\)$`)
	reStep    = regexp.MustCompile(`^([0-9]+)\. (.*)$`)
	reInline  = regexp.MustCompile("`[^`]+`" + `|\*\*[^*]+\*\*|\[\[[^\]]+\]\]|\[[^\[\]]+\]\([^()]+\)`)
	reLink    = regexp.MustCompile(`^\[([^\]]+)\]\(([^)]+)\)$`)
	reLocal   = regexp.MustCompile(`^([a-z0-9-]*)(#[a-z0-9-]+)?$`)
	reNotSlug = regexp.MustCompile(`[^a-z0-9]+`)
)

func slugOf(s string) string {
	s = strings.NewReplacer("'", "", "\u2019", "").Replace(strings.ToLower(s))
	return strings.Trim(reNotSlug.ReplaceAllString(s, "-"), "-")
}

func (d *doc) blocks(lines []string, top bool) error {
	for i := 0; i < len(lines); {
		l := lines[i]
		// take reads on while ok says the line belongs to this block
		take := func(ok func(string) bool) []string {
			from := i
			for i++; i < len(lines) && ok(lines[i]); i++ {
			}
			return lines[from:i]
		}
		var err error
		switch {
		case strings.TrimSpace(l) == "":
			i++
		case strings.HasPrefix(l, "## "), strings.HasPrefix(l, "### "):
			if !top {
				return fmt.Errorf("a heading can't be inside a list or a note: %q", l)
			}
			err = d.heading(l)
			i++
		case strings.HasPrefix(l, "```"):
			end := i + 1
			for end < len(lines) && lines[end] != "```" {
				end++
			}
			if end == len(lines) {
				return errors.New("a code block has no end")
			}
			code := strings.Join(lines[i+1:end], "\n")
			fmt.Fprintf(&d.out, "<pre tabindex=\"0\"><code>%s</code></pre>\n", html.EscapeString(code))
			d.text(code)
			i = end + 1
		case strings.HasPrefix(l, "!["):
			err = d.figure(l)
			i++
		case strings.HasPrefix(l, ">"):
			q := take(func(s string) bool { return strings.HasPrefix(s, ">") })
			in := make([]string, len(q))
			for k, s := range q {
				in[k] = strings.TrimPrefix(strings.TrimPrefix(s, ">"), " ")
			}
			d.out.WriteString("<div class=\"note\">")
			err = d.blocks(in, false)
			d.out.WriteString("</div>\n")
		case strings.HasPrefix(l, "|"):
			err = d.table(take(func(s string) bool { return strings.HasPrefix(s, "|") }))
		case strings.HasPrefix(l, "- "), reStep.MatchString(l):
			err = d.list(take(func(s string) bool {
				return s == "" || strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "  ") || reStep.MatchString(s)
			}))
		case strings.ContainsAny(l[:1], "#+<=~ \t"), strings.HasPrefix(l, "* "):
			return fmt.Errorf("can't read this line: %q", l)
		default:
			p := take(func(s string) bool {
				return s != "" && !strings.ContainsAny(s[:1], "|>") && !strings.HasPrefix(s, "- ") && !strings.HasPrefix(s, "```") && !strings.HasPrefix(s, "![") && !strings.HasPrefix(s, "#") && !reStep.MatchString(s)
			})
			err = d.inline("p", strings.Join(p, " "))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (d *doc) heading(l string) error {
	level := strings.IndexByte(l, ' ')
	t := strings.TrimSpace(l[level:])
	id := slugOf(t)
	if id == "" || d.ids[id] {
		return fmt.Errorf("the heading %q is empty or there twice", t)
	}
	if reInline.MatchString(t) {
		return fmt.Errorf("the heading %q can only be plain text", t)
	}
	d.ids[id] = true
	d.parts = append(d.parts, part{ID: id, Head: t})
	if level == 2 {
		d.heads = append(d.heads, head{id, t})
	}
	fmt.Fprintf(&d.out, "<h%d id=\"%s\">%s</h%d>\n", level, id, html.EscapeString(t), level)
	return nil
}

// list reads steps or bullets. What is indented under an item belongs to it.
func (d *doc) list(lines []string) error {
	ordered := reStep.MatchString(lines[0])
	tag, indent := "ul", 2
	if ordered {
		tag, indent = "ol", 3
		outer := d.seen
		d.seen = map[int]bool{}
		defer func() { d.seen = outer }()
	}
	fmt.Fprintf(&d.out, "<%s>\n", tag)
	n := 0
	for i := 0; i < len(lines); {
		first := ""
		if m := reStep.FindStringSubmatch(lines[i]); m != nil && ordered {
			n++
			if m[1] != strconv.Itoa(n) {
				return fmt.Errorf("step %d has the number %s", n, m[1])
			}
			d.seen[n], first = true, m[2]
		} else if !ordered && strings.HasPrefix(lines[i], "- ") {
			first = lines[i][2:]
		} else {
			return fmt.Errorf("this doesn't belong in a list: %q", lines[i])
		}
		item := []string{first}
		for i++; i < len(lines) && (lines[i] == "" || strings.HasPrefix(lines[i], strings.Repeat(" ", indent))); i++ {
			item = append(item, strings.TrimPrefix(lines[i], strings.Repeat(" ", indent)))
		}
		d.out.WriteString("<li>")
		if err := d.blocks(item, false); err != nil {
			return err
		}
		d.out.WriteString("</li>\n")
	}
	fmt.Fprintf(&d.out, "</%s>\n", tag)
	return nil
}

func (d *doc) table(rows []string) error {
	cells := func(r string) []string {
		r = strings.ReplaceAll(r, `\|`, "\x00") // a sign that isn't the end of a cell
		c := strings.Split(strings.Trim(strings.TrimSpace(r), "|"), "|")
		for j := range c {
			c[j] = strings.ReplaceAll(c[j], "\x00", "|")
		}
		for i := range c {
			c[i] = strings.TrimSpace(c[i])
		}
		return c
	}
	if len(rows) < 3 || strings.Trim(rows[1], "|-: ") != "" {
		return errors.New("a table needs a heading row, a |---| row and at least one more")
	}
	hd := cells(rows[0])
	d.out.WriteString("<div class=\"table\"><table><thead><tr>")
	for _, c := range hd {
		if err := d.inline("th", c); err != nil {
			return err
		}
	}
	d.out.WriteString("</tr></thead><tbody>\n")
	for _, r := range rows[2:] {
		cs := cells(r)
		if len(cs) != len(hd) {
			return fmt.Errorf("this table row has %d cells and the heading %d: %q", len(cs), len(hd), r)
		}
		d.out.WriteString("<tr>")
		for _, c := range cs {
			if err := d.inline("td", c); err != nil {
				return err
			}
		}
		d.out.WriteString("</tr>\n")
	}
	d.out.WriteString("</tbody></table></div>\n")
	return nil
}

func (d *doc) inline(tag, s string) error {
	var b, plain strings.Builder
	put := func(t string) {
		b.WriteString(html.EscapeString(t))
		plain.WriteString(t)
	}
	at := 0
	for _, m := range reInline.FindAllStringIndex(s, -1) {
		put(s[at:m[0]])
		t := s[m[0]:m[1]]
		at = m[1]
		switch {
		case t[0] == '`':
			b.WriteString("<code>")
			put(t[1 : len(t)-1])
			b.WriteString("</code>")
		case t[0] == '*':
			b.WriteString("<b>")
			put(t[2 : len(t)-2])
			b.WriteString("</b>")
		case strings.HasPrefix(t, "[["):
			for i, k := range strings.Split(t[2:len(t)-2], "+") {
				if i > 0 {
					put("+")
				}
				b.WriteString("<kbd>")
				put(k)
				b.WriteString("</kbd>")
			}
		default:
			l := reLink.FindStringSubmatch(t)
			switch {
			case strings.HasPrefix(l[2], "https://"):
				fmt.Fprintf(&b, "<a href=\"%s\" rel=\"noopener\">", html.EscapeString(l[2]))
			case reLocal.MatchString(l[2]):
				to := l[2]
				d.links = append(d.links, to)
				if to[0] != '#' {
					to = Path + "/" + to
				}
				fmt.Fprintf(&b, "<a href=\"%s\">", to)
			default:
				return fmt.Errorf("a link goes to a page, a #heading or https://, not %q", l[2])
			}
			put(l[1])
			b.WriteString("</a>")
		}
	}
	put(s[at:])
	left := reInline.ReplaceAllString(s, "")
	if strings.Contains(left, "`") || strings.Contains(left, "**") || strings.Contains(left, "](") || strings.Contains(left, "[[") {
		return fmt.Errorf("something is opened and not closed in %q", s)
	}
	fmt.Fprintf(&d.out, "<%s>%s</%s>\n", tag, b.String(), tag)
	d.text(plain.String())
	return nil
}

func (d *doc) figure(l string) error {
	m := reFigure.FindStringSubmatch(l)
	if m == nil {
		return fmt.Errorf("a picture is ![what it shows](name), alone on its line: %q", l)
	}
	if len(m[1]) < 15 {
		return fmt.Errorf("the picture %s needs words that say what it shows", m[2])
	}
	s := d.shots[m[2]]
	if s == nil {
		return fmt.Errorf("there is no picture %q; add shots/%s.json and run shoot.mjs", m[2], m[2])
	}
	d.used = append(d.used, m[2])
	d.refs = append(d.refs, numbered{m[2], d.seen}) // checked when the list is complete
	s.write(&d.out, m[1])
	d.text(m[1])
	for _, k := range s.Wide.Marks {
		d.text(k.Label)
	}
	return nil
}

func (d *doc) check() error {
	for _, r := range d.refs {
		for _, k := range d.shots[r.shot].Wide.Marks {
			if k.N > 0 && !r.steps[k.N] {
				return fmt.Errorf("the picture %s has the number %d, but the steps around it don't", r.shot, k.N)
			}
		}
	}
	return nil
}
