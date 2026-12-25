package send

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"testing"
)

func TestGaps(t *testing.T) {
	have := [][2]int64{{0, 2}, {5, 6}, {9, 12}}
	for _, c := range []struct {
		from, to int64
		want     [][2]int64
	}{
		{0, 12, [][2]int64{{2, 5}, {6, 9}}}, {1, 5, [][2]int64{{2, 5}}}, {5, 6, nil}, {6, 20, [][2]int64{{6, 9}, {12, 20}}}, {3, 4, [][2]int64{{3, 4}}},
	} {
		if got := gaps(have, c.from, c.to); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%d-%d: %v", c.from, c.to, got)
		}
	}
}

func TestScan(t *testing.T) {
	d := t.TempDir()
	put := func(p string) string {
		p = filepath.Join(d, p)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("same"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	put("A/x/1.txt")
	put("A/.DS_Store")
	put("A/.hidden")
	put("b/A/x/1.txt")
	one := put("one.txt")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(one, filepath.Join(d, "A", "link")); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{"A/x/1.txt", "b/A/x/1.txt"} { // the same in every way but where it was
		fi, _ := os.Stat(one)
		_ = os.Chtimes(filepath.Join(d, p), fi.ModTime(), fi.ModTime())
	}
	if err := os.MkdirAll(filepath.Join(d, "A", "nothing", "here"), 0o755); err != nil {
		t.Fatal(err)
	}
	var got []string
	bad := 0
	var empty []string
	err := scan(context.Background(), []string{filepath.Join(d, "A"), one, filepath.Join(d, "b", "A"), filepath.Join(d, "nope")}, func(it item) { got = append(got, it.Path) }, func(Failure) { bad++ }, func(d string) { empty = append(empty, d) })
	sort.Strings(got)
	if want := []string{"A/.hidden", "A/x/1 (2).txt", "A/x/1.txt", "one.txt"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(err, got)
	}
	if !reflect.DeepEqual(empty, []string{"A/nothing/here"}) {
		t.Fatal(empty)
	}
	if want := 2; bad != want && runtime.GOOS != "windows" {
		t.Fatal(bad)
	}
}

func TestRemember(t *testing.T) {
	d := t.TempDir()
	for _, k := range []string{"XDG_CONFIG_HOME", "HOME", "AppData"} {
		t.Setenv(k, d)
	}
	if _, ok := Recall(); ok {
		t.Fatal("nothing yet")
	}
	if err := Remember(Last{Code: "c", Who: "Ann", Paths: []string{"/a"}}); err != nil {
		t.Fatal(err)
	}
	if l, ok := Recall(); !ok || l.Who != "Ann" || l.Paths[0] != "/a" {
		t.Fatal(l, ok)
	}
	Forget()
	if _, ok := Recall(); ok {
		t.Fatal("still there")
	}
}
