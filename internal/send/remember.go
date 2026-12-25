package send

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"burrow/internal/product"
)

// What the small program was sending, so that opening it again after a restart can offer
// to go on. It is gone once everything is sent. Only a random number stays, by which the
// other side can tell this computer's files from someone else's of the same name.

const rememberFor = 7 * 24 * time.Hour // as long as the other side keeps half a file

// Last is a transfer that didn't end.
type Last struct {
	Code  string    `json:"code"`
	Who   string    `json:"who"`
	Paths []string  `json:"paths"`
	Began time.Time `json:"began"`
}

func lastFile() (string, error) {
	d, err := os.UserConfigDir()
	return filepath.Join(d, product.ID+"-send", "last.json"), err
}

// computer is that number, made the first time.
func computer() string {
	host, _ := os.Hostname()
	home, _ := os.UserHomeDir()
	p, err := lastFile()
	if err != nil {
		return host + "\n" + home
	}
	p = filepath.Join(filepath.Dir(p), "id")
	for range 2 {
		if b, err := os.ReadFile(p); err == nil && len(b) == 32 {
			return string(b)
		}
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		if f, err := os.CreateTemp(filepath.Dir(p), "id-"); err == nil {
			_, err = f.WriteString(hex.EncodeToString(b))
			if err = errors.Join(err, f.Close()); err == nil {
				_ = os.Link(f.Name(), p) // unless another window was faster
				if _, err := os.Stat(p); err != nil {
					_ = os.Rename(f.Name(), p)
				}
			}
			_ = os.Remove(f.Name())
		}
	}
	return host + "\n" + home // nothing can be written there
}

func Remember(l Last) error {
	p, err := lastFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	l.Began = time.Now()
	b, _ := json.Marshal(l)
	return errors.Join(os.WriteFile(p+".new", b, 0o600), os.Rename(p+".new", p)) // it holds the code
}

// Recall is the transfer that didn't end, if there is one.
func Recall() (l Last, ok bool) {
	p, err := lastFile()
	if err != nil {
		return l, false
	}
	b, err := os.ReadFile(p)
	if err != nil || json.Unmarshal(b, &l) != nil || l.Code == "" || len(l.Paths) == 0 {
		return Last{}, false
	}
	if time.Since(l.Began) > rememberFor {
		Forget()
		return Last{}, false
	}
	return l, true
}

func Forget() {
	if p, err := lastFile(); err == nil {
		_ = os.Remove(p)
		_ = os.Remove(filepath.Dir(p))
	}
}
