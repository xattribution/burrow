package drive

import "testing"

func TestWinNames(t *testing.T) {
	for in, want := range map[string]string{
		"plain.txt": "plain.txt", "a:b?.txt": "a：b？.txt", "end.": "end．", "nul": "_nul", "NUL.txt": "_NUL.txt", "com1.log": "_com1.log",
		"common.txt": "common.txt", "console": "console", ".env": ".env", "tab\there": "tab␉here",
	} {
		if got := winName(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
	got := winNames([]Info{{Name: "notes.txt"}, {Name: "Notes.txt"}, {Name: "NOTES.txt"}, {Name: "a:b"}, {Name: "a：b"}})
	for local, real := range map[string]string{"NOTES.txt": "NOTES.txt", "Notes (2).txt": "Notes.txt", "notes (3).txt": "notes.txt", "a：b": "a：b", "a：b (2)": "a:b"} {
		if got[local].Name != real {
			t.Errorf("%q is %q, want %q (all: %v)", local, got[local].Name, real, got)
		}
	}
}

func TestWiden(t *testing.T) {
	const kb, mb = 1 << 10, 1 << 20
	// front to back in 4 KB sips: few questions for a large file
	var s sequence
	asked := 0
	for at := int64(0); at < 200*mb; at = s.next {
		if n := s.widen(at, 4*kb); n < 4*kb || n > widenMost {
			t.Fatalf("%d bytes at %d", n, at)
		}
		asked++
	}
	if asked > 14 {
		t.Fatalf("%d questions for 200 MB", asked)
	}
	// what is on its way isn't sent twice
	was := s
	if n := s.widen(s.from+mb, 4*kb); n > blockSize || s != was {
		t.Fatalf("%d more bytes of what is coming, %+v", n, s)
	}
	// jumping around costs a block, not a window
	for _, at := range []int64{900 * mb, 5 * mb, 400 * mb} {
		if n := s.widen(at, 4*kb); n > blockSize || s.window != 0 {
			t.Fatalf("a jump to %d sends %d", at, n)
		}
	}
}
