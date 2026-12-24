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
