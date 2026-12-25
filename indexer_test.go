package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// indexed runs an index over a folder "Docs" with what fill puts in it, and waits for the
// first scan.
func indexed(t *testing.T, fill func(docs string)) (ix *Indexer, docs string) {
	t.Helper()
	dir := t.TempDir()
	docs = filepath.Join(dir, "data", "Docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	fill(docs)
	st, err := openStoreWith(filepath.Join(dir, "x.db"), 4096)
	if err != nil {
		t.Fatal(err)
	}
	st.setJSON("roots", []string{"Docs"})
	ix = newIndexer(Config{DataDir: filepath.Join(dir, "data"), Watch: true, ScanInterval: time.Hour}, st)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); ix.run(ctx) }()
	t.Cleanup(func() { cancel(); <-done; st.db.Close() })
	for end := time.Now().Add(20 * time.Second); ix.Status().LastEnd == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the first scan doesn't end")
		}
	}
	return ix, docs
}

func put(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestDeletedFolderIsLogged: once for each folder that went, whatever its watch says first.
func TestDeletedFolderIsLogged(t *testing.T) {
	const n = 12
	ix, docs := indexed(t, func(docs string) {
		for i := range n {
			put(t, filepath.Join(docs, fmt.Sprint(i), "in", "a.txt"))
		}
		put(t, filepath.Join(docs, "alone", "b.txt"))
	})
	time.Sleep(200 * time.Millisecond)
	for i := range n {
		if err := os.RemoveAll(filepath.Join(docs, fmt.Sprint(i))); err != nil {
			t.Fatal(err)
		}
	}
	count := func(where string) (c int) {
		_ = ix.st.db.QueryRow(`SELECT count(*) FROM changes WHERE kind='deleted' AND ` + where).Scan(&c)
		return c
	}
	for end := time.Now().Add(10 * time.Second); count(`path NOT LIKE 'Docs/%/%'`) < n && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
	}
	time.Sleep(3 * time.Second)
	if c, all := count(`path NOT LIKE 'Docs/%/%'`), count(`1`); c != n || all != n {
		t.Errorf("%d folders were deleted, %d of them were logged, with %d changes in all", n, c, all)
	}
	// only the folder itself is looked at, because its parent comes later or was looked at before
	if err := os.RemoveAll(filepath.Join(docs, "alone")); err != nil {
		t.Fatal(err)
	}
	_ = ix.scanDir("Docs/alone", false, true)
	if c := count(`path='Docs/alone'`); c != 1 {
		t.Errorf("logged %d times", c)
	}
}

func fakeWatch(t *testing.T, f func(ctx context.Context, dir string, began func(), changed func(string)) error) {
	was := watchTree
	watchTree = f
	t.Cleanup(func() { watchTree = was })
}

// TestWatchThatCantKeepUp: everything is looked at, but not over and over, and what Burrow
// does itself doesn't wait for it.
func TestWatchThatCantKeepUp(t *testing.T) {
	missedRest = 6 * time.Second
	t.Cleanup(func() { missedRest = 5 * time.Minute })
	flood := make(chan struct{})
	fakeWatch(t, func(ctx context.Context, dir string, began func(), changed func(string)) error {
		began()
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-flood:
				changed(dir)
			}
		}
	})
	ix, docs := indexed(t, func(docs string) { put(t, filepath.Join(docs, "a", "b", "one.txt")) })
	time.Sleep(200 * time.Millisecond)
	put(t, filepath.Join(docs, "a", "b", "two.txt"))
	first := time.Now()
	scans, last := 0, ix.Status().LastStart
	for time.Since(first) < 10*time.Second {
		flood <- struct{}{}
		time.Sleep(100 * time.Millisecond)
		if s := ix.Status().LastStart; s != last {
			scans, last = scans+1, s
		}
	}
	if scans < 1 || scans > 2 {
		t.Errorf("%d scans in ten seconds", scans)
	}
	var n int
	_ = ix.st.db.QueryRow(`SELECT count(*) FROM files WHERE path='Docs/a/b/two.txt'`).Scan(&n)
	if n != 1 {
		t.Error("it didn't find what the watch missed")
	}
}

// TestFolderThatCantBeWatched: it is tried once in a scan, not for every folder in it.
func TestFolderThatCantBeWatched(t *testing.T) {
	var tries atomic.Int64
	fakeWatch(t, func(context.Context, string, func(), func(string)) error {
		tries.Add(1)
		return errors.New("this disk doesn't tell")
	})
	ix, _ := indexed(t, func(docs string) {
		for i := range 100 {
			put(t, filepath.Join(docs, fmt.Sprint(i), "a.txt"))
		}
	})
	time.Sleep(300 * time.Millisecond)
	if n := tries.Load(); n != 1 {
		t.Errorf("tried %d times", n)
	}
	if ix.Status().WatchNote == "" {
		t.Error("nobody is told")
	}
}

// TestWatchBeginsFirst: a folder is read once its watch runs, or a file saved in between
// would be missed.
func TestWatchBeginsFirst(t *testing.T) {
	fakeWatch(t, func(ctx context.Context, dir string, began func(), _ func(string)) error {
		time.Sleep(300 * time.Millisecond)
		put(t, filepath.Join(dir, "late.txt")) // nobody is told of this one
		began()
		<-ctx.Done()
		return ctx.Err()
	})
	ix, _ := indexed(t, func(docs string) { put(t, filepath.Join(docs, "early.txt")) })
	var n int
	_ = ix.st.db.QueryRow(`SELECT count(*) FROM files WHERE path IN ('Docs/early.txt','Docs/late.txt')`).Scan(&n)
	if n != 2 {
		t.Errorf("%d of 2 files are known", n)
	}
}

// TestSavedDuringTheScan: files that come while the folders are read for the first time.
func TestSavedDuringTheScan(t *testing.T) {
	const n = 300
	stop := make(chan struct{})
	ix, docs := indexed(t, func(docs string) {
		for i := range n {
			put(t, filepath.Join(docs, fmt.Sprint(i), "a.txt"))
		}
		go func() {
			defer close(stop)
			for i := 0; i < n; i++ {
				_ = os.WriteFile(filepath.Join(docs, fmt.Sprint(n-1-i), "b.txt"), nil, 0o600)
				_ = os.WriteFile(filepath.Join(docs, fmt.Sprint(i), "c.txt"), nil, 0o600)
				time.Sleep(200 * time.Microsecond)
			}
		}()
	})
	<-stop
	var got int
	for end := time.Now().Add(15 * time.Second); got != 3*n && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		_ = ix.st.db.QueryRow(`SELECT count(*) FROM files WHERE is_dir=0`).Scan(&got)
	}
	if got != 3*n {
		t.Errorf("%d of %d files are known (%s)", got, 3*n, docs)
	}
}
