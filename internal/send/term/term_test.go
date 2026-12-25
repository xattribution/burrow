package term

import (
	"bufio"
	"burrow/internal/receive"
	"io"
	"os"
	"reflect"
	"testing"
	"time"
)

func TestWords(t *testing.T) {
	cases := map[string][]string{`/a/b "/c d/e"  /f`: {"/a/b", "/c d/e", "/f"}, "": nil, `"C:\My files\x"`: {`C:\My files\x`}}
	if os.PathSeparator == '/' {
		cases = map[string][]string{`/a\ b '/c d' "/e'f" `: {"/a b", "/c d", "/e'f"}, `/it\'s`: {"/it's"}, "": nil}
	}
	for in, want := range cases {
		if got := words(in); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// Each answer is taken when it is given: the next question doesn't wait for another key.
func TestAskTakesOneLine(t *testing.T) {
	r, w := io.Pipe()
	stdin = bufio.NewReader(r)
	c := receive.Code{Secret: receive.NewSecret()}
	got := make(chan []string, 1)
	go func() { _, p := ask(&c, nil); got <- p }()
	_, _ = io.WriteString(w, "/a\n")
	select {
	case p := <-got:
		if !reflect.DeepEqual(p, []string{"/a"}) {
			t.Error(p)
		}
	case <-time.After(5 * time.Second):
		t.Error("still waiting")
	}
}
