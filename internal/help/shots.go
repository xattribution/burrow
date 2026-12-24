package help

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"io/fs"
	"path"
	"strings"
)

// shot is one picture as shoot.mjs left it in img/<name>.json: where the marks go, for a
// wide window and for a phone. The pictures themselves lie next to it, in light and dark.
type shot struct {
	Name   string `json:"name"`
	Recipe string `json:"recipe"` // a hash of shots/<name>.json when it was taken
	Wide   view   `json:"wide"`
	Narrow *view  `json:"narrow"` // nil: the wide one does for phones too
}

type view struct {
	W     int    `json:"w"`
	H     int    `json:"h"`
	Marks []mark `json:"marks"`
	ver   string
}

type rect struct{ X, Y, W, H, R float64 }

type mark struct {
	N     int     `json:"n"`
	Label string  `json:"label"`
	Ring  rect    `json:"ring"`  // around what it points at
	Badge rect    `json:"badge"` // the number or the words
	Line  *[4]int `json:"line"`  // the arrow, from the badge to the ring
}

func loadShots(files fs.FS) (map[string]*shot, error) {
	list, err := fs.Glob(files, "img/*.json")
	if err != nil {
		return nil, err
	}
	out := map[string]*shot{}
	for _, f := range list {
		b, err := fs.ReadFile(files, f)
		if err != nil {
			return nil, err
		}
		s := &shot{}
		if err := json.Unmarshal(b, s); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		if s.Name != strings.TrimSuffix(path.Base(f), ".json") {
			return nil, fmt.Errorf("%s is for %q", f, s.Name)
		}
		for size, v := range s.views() {
			for _, tone := range []string{"light", "dark"} {
				b, err := fs.ReadFile(files, "img/"+s.file(size, tone))
				if err != nil {
					return nil, err
				}
				v.ver += hash(b)
			}
		}
		out[s.Name] = s
	}
	return out, nil
}

func (s *shot) views() map[string]*view {
	m := map[string]*view{"wide": &s.Wide}
	if s.Narrow != nil {
		m["narrow"] = s.Narrow
	}
	return m
}

func (s *shot) file(size, tone string) string { return s.Name + "-" + size + "-" + tone + ".webp" }

// write puts the picture on a page. Every version is there and the stylesheet shows one,
// so a chosen appearance counts as well as the system's; a hidden one isn't loaded.
func (s *shot) write(w io.Writer, alt string) {
	fmt.Fprintf(w, "<figure class=\"shot%s\">", map[bool]string{true: " one"}[s.Narrow == nil])
	for _, size := range []string{"wide", "narrow"} {
		v := s.views()[size]
		if v == nil {
			continue
		}
		fmt.Fprintf(w, "<div class=\"view %s\">", size)
		for _, tone := range []string{"light", "dark"} {
			fmt.Fprintf(w, "<img class=\"%s\" src=\"%s/img/%s?v=%s\" width=\"%d\" height=\"%d\" loading=\"lazy\" decoding=\"async\" alt=\"%s\">",
				tone, Path, s.file(size, tone), v.ver[:8], v.W, v.H, html.EscapeString(alt))
		}
		if len(v.Marks) > 0 {
			fmt.Fprintf(w, "<svg viewBox=\"0 0 %d %d\" aria-hidden=\"true\">", v.W, v.H)
			// two passes, so no mark's edge lies over another mark
			for _, c := range []string{"edge", "ink"} {
				for _, m := range v.Marks {
					m.write(w, c)
				}
			}
			fmt.Fprint(w, "</svg>")
		}
		fmt.Fprint(w, "</div>")
	}
	fmt.Fprint(w, "</figure>\n")
}

func (m mark) write(w io.Writer, class string) {
	box := func(c string, r rect) {
		fmt.Fprintf(w, "<rect class=\"%s\" x=\"%g\" y=\"%g\" width=\"%g\" height=\"%g\" rx=\"%g\"/>", c, r.X, r.Y, r.W, r.H, r.R)
	}
	box("ring "+class, m.Ring)
	if l := m.Line; l != nil {
		// the point of the arrow, two strokes back from its end
		dx, dy := float64(l[2]-l[0]), float64(l[3]-l[1])
		n := max(1, hypot(dx, dy))
		dx, dy = dx/n*8, dy/n*8
		x, y := float64(l[2]), float64(l[3])
		fmt.Fprintf(w, "<path class=\"line %s\" d=\"M%d %dL%d %dM%.1f %.1fL%d %dL%.1f %.1f\"/>", class, l[0], l[1], l[2], l[3],
			x-dx-dy*.7, y-dy+dx*.7, l[2], l[3], x-dx+dy*.7, y-dy-dx*.7)
	}
	box("badge "+class, m.Badge)
	if class == "ink" {
		t := m.Label
		if m.N > 0 {
			t = strings.TrimSpace(fmt.Sprintf("%d  %s", m.N, m.Label))
		}
		fmt.Fprintf(w, "<text x=\"%g\" y=\"%g\">%s</text>", m.Badge.X+m.Badge.W/2, m.Badge.Y+m.Badge.H/2, html.EscapeString(t))
	}
}
