package receive

import (
	"strings"
	"testing"
)

func TestCodes(t *testing.T) {
	c := Code{Secret: NewSecret(), Server: "https://connect.example.com:8443"}
	for _, s := range []string{c.String(), c.Link(), "Hi, send it here: " + c.Link() + "\nthanks", "use " + strings.ToLower(c.String()) + ".", strings.ReplaceAll(c.String(), "-", " "), strings.Replace(c.String(), "BS-", "bs", 1)} {
		got, err := ParseCode(s)
		if err != nil || got.Handle() != c.Handle() || got.Server != c.Server {
			t.Errorf("%q: %v %+v", s, err, got)
		}
	}
	if s := c.For(c.Server); strings.Contains(s, "@") || len(s) != 32 {
		t.Error(s)
	}
	if got, err := ParseCode(c.For(c.Server)); err != nil || got.Server != "" {
		t.Error(err, got)
	}
	local := Code{Secret: c.Secret, Server: "http://127.0.0.1:99"}
	for _, s := range []string{local.String(), local.Link()} {
		if got, err := ParseCode(s); err != nil || got.Server != local.Server {
			t.Error(s, err, got)
		}
	}
	b := []byte(c.For(c.Server))
	missed := 0
	for i := 3; i < len(b); i++ { // one character wrong
		if b[i] == '-' {
			continue
		}
		x := append([]byte{}, b...)
		if x[i] = '7'; b[i] == '7' {
			x[i] = '8'
		}
		if _, err := ParseCode(string(x)); err == nil {
			missed++
		}
	}
	if missed > 3 {
		t.Error("typos not noticed:", missed)
	}
	for _, s := range []string{"", "BS-", "hello", c.String()[:20], "http://evil.test/send#" + c.For(c.Server), c.For(c.Server) + "@http://evil.test"} {
		if got, err := ParseCode(s); err == nil {
			t.Errorf("%q was taken as %+v", s, got)
		}
	}
	if len(c.ID()) != 16 || len(c.Key()) != 32 {
		t.Error("derivations")
	}
}

func TestInName(t *testing.T) {
	c := Code{Secret: NewSecret(), Server: "https://connect.example.com"}
	p := Code{Secret: c.Secret, Server: "https://nas.example.com:47824"}
	for name, want := range map[string]Code{
		`C:\Users\Bob\Downloads\Netspline Send ` + c.String() + `.exe`:               c,
		"Netspline Send " + c.String() + " (1).exe":                                  c,
		"Netspline Send " + c.String() + "(2).exe":                                   c,
		"Netspline Send " + strings.ReplaceAll(p.String(), ":", "+") + " - Copy.exe": p,
	} {
		if got, ok := InName(name); !ok || got.String() != want.String() {
			t.Errorf("%s: %v %v", name, got, ok)
		}
	}
	if _, ok := InName("/tmp/netspline-send"); ok {
		t.Error("a code out of nothing")
	}
}
