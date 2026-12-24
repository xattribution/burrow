package term

import (
	"os"
	"reflect"
	"testing"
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
