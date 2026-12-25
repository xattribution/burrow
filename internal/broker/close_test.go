package broker

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Closed means that nothing is written to the file any more, also not by someone who was in
// the middle of using the database.
func TestCloseWaitsForTheLastOne(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.db")
	st, err := openStore(p)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := st.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`CREATE TABLE late(a)`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() { time.Sleep(200 * time.Millisecond); done <- tx.Commit() }()
	if err := CloseDB(st.db); err != nil {
		t.Fatal(err)
	}
	if n := st.db.Stats().OpenConnections; n != 0 {
		t.Fatalf("%d connections are still open", n)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p + "-wal"); !os.IsNotExist(err) {
		t.Fatal("changes are left beside the database:", err)
	}
}
