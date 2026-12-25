//go:build darwin || drivenfs

package drive_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"burrow/internal/drive"

	client "github.com/willscott/go-nfs-client/nfs"
	"github.com/willscott/go-nfs-client/nfs/rpc"
)

// The NFS server, spoken to over the wire by a client library: what macOS will ask,
// minus macOS. Run it elsewhere with -tags drivenfs.
func TestNFSServer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.d.CloseNow()
	big := make([]byte, 3<<20+5)
	rand.New(rand.NewSource(7)).Read(big)
	w.put("PC/Docs/big.bin", string(big))
	w.put("PC/Docs/.env", "dot")
	w.put("PC/Docs/cafe\u0301.txt", "accent") // as a Mac from long ago would name it
	d, port, export, gate, stop, err := drive.ServeNFS(w.fs, w.opt)
	must(t, err)
	w.d = d
	t.Cleanup(stop)

	c, err := rpc.DialTCP("tcp", fmt.Sprintf("127.0.0.1:%d", port), false)
	must(t, err)
	m := client.Mount{Client: c}
	auth := rpc.NewAuthUnix("mac", 501, 20).Auth()
	if _, err := m.Mount("/", auth); err == nil {
		t.Fatal("mounted without knowing the name of the export")
	}
	gate(false)
	if _, err := m.Mount(export, auth); err == nil {
		t.Fatal("mounted a second time, after we were done mounting")
	}
	gate(true)
	v, err := m.Mount(export, auth)
	must(t, err)

	names := func(p string) string {
		t.Helper()
		l, err := v.ReadDirPlus(p)
		must(t, err)
		var out []string
		for _, e := range l {
			if e.Name() != "." && e.Name() != ".." {
				out = append(out, e.Name())
			}
		}
		sort.Strings(out)
		return strings.Join(out, " ")
	}
	read := func(p string) string {
		t.Helper()
		f, err := v.Open(p)
		must(t, err)
		defer f.Close()
		b, err := io.ReadAll(f)
		must(t, err)
		return string(b)
	}
	write := func(p, s string) {
		t.Helper()
		f, err := v.OpenFile(p, 0o644)
		must(t, err)
		_, err = f.Write([]byte(s))
		must(t, err)
		must(t, f.Close())
	}

	if got := names("/"); got != "NAS PC" {
		t.Fatalf("top: %q", got)
	}
	if got := names("/PC/Docs"); got != ".env Sub a.txt b.txt big.bin cafe\u0301.txt" {
		t.Fatalf("folder: %q", got)
	}
	if read("/PC/Docs/a.txt") != "hello" || read("/PC/Docs/.env") != "dot" || !bytes.Equal([]byte(read("/PC/Docs/big.bin")), big) {
		t.Fatal("wrong content")
	}
	if got := read("/PC/Docs/caf\u00e9.txt"); got != "accent" { // asked for as macOS writes it now
		t.Fatalf("%q", got)
	}
	write("/PC/Docs/new.txt", "fresh")
	if got := read("/PC/Docs/new.txt"); got != "fresh" {
		t.Fatalf("read back %q", got)
	}
	w.arrives("PC/Docs/new.txt", "fresh")

	before, _, err := v.Lookup("/PC/Docs")
	must(t, err)
	write("/PC/Docs/b.tmp", "bee two")
	must(t, v.Rename("/PC/Docs/b.tmp", "/PC/Docs/b.txt"))
	if got := read("/PC/Docs/b.txt"); got != "bee two" {
		t.Fatalf("after a save by rename: %q", got)
	}
	after, _, err := v.Lookup("/PC/Docs", false)
	must(t, err)
	if !after.ModTime().After(before.ModTime()) {
		t.Fatal("the folder's time didn't move, so macOS would keep showing old names")
	}
	w.arrives("PC/Docs/b.txt", "bee two")

	if _, err := v.Mkdir("/PC/Docs/Folder", 0o755); err != nil {
		t.Fatal(err)
	}
	write("/PC/Docs/Folder/in.txt", "in")
	_, h, err := v.Lookup("/PC/Docs/Folder/in.txt")
	must(t, err)
	must(t, v.Rename("/PC/Docs/Folder", "/PC/Docs/Other"))
	if _, err := v.GetAttr(h); err != nil {
		t.Fatalf("a handle from before its folder was renamed: %v", err)
	}
	w.arrives("PC/Docs/Other/in.txt", "in")
	if err := v.RmDir("/PC/Docs/Other"); err == nil {
		t.Fatal("removed a folder that isn't empty")
	}
	must(t, v.Remove("/PC/Docs/Other/in.txt"))
	must(t, v.RmDir("/PC/Docs/Other"))
	if _, err := v.Mkdir("/PC/Share", 0o755); err == nil {
		t.Fatal("made a shared folder")
	}
	if _, err := v.GetAttr(bytes.Repeat([]byte{1}, 24)); err == nil {
		t.Fatal("a made-up handle worked")
	}

	w.fs.Before(func(ctx context.Context, op, p string, off int64) error {
		if op == "read" {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})
	w.put("PC/Photos/film.bin", string(big))
	time.AfterFunc(500*time.Millisecond, func() { w.fs.SetOnline("PC", false) })
	f, err := v.Open("/PC/Photos/film.bin")
	must(t, err)
	start := time.Now()
	_, err = f.Read(make([]byte, 1000))
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, os.ErrNotExist) || time.Since(start) > 3*time.Second {
		t.Fatalf("a device that went away: %v after %s", err, time.Since(start))
	}
	if got := names("/PC/Docs"); !strings.Contains(got, "a.txt") {
		t.Fatalf("names while offline: %q", got)
	}
}
