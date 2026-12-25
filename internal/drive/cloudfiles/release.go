package cloudfiles

import (
	"os"
	"path/filepath"
)

// Release empties the folder at root once it is no longer on demand: files their
// owner has go, whether their bytes are here or not. What was made or changed here
// and never sent stays, as an ordinary file. It returns the files that stay. root
// itself is not touched. junk names files that nobody misses, and edited tells
// whether a file isn't what its owner has.
//
// No provider may be connected to root: with one connected, every deletion here
// would be a deletion on the owner's side.
func Release(root string, junk func(name string) bool, edited func(os.FileInfo, State) bool) ([]string, error) {
	// A root Windows never listed holds nothing, and reading it with no provider
	// connected fails.
	if st, err := GetState(root); err == nil && st.Partial {
		if _, err := os.ReadDir(root); err != nil {
			return nil, nil
		}
	}
	return release(root, junk, edited)
}

func release(dir string, junk func(string) bool, edited func(os.FileInfo, State) bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var stay []string
	var first error
	keep := func(p string, err error) {
		stay = append(stay, p)
		if first == nil {
			first = err
		}
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if junk(e.Name()) && !e.IsDir() {
			_ = os.Chmod(p, 0o600)
			if os.Remove(p) == nil {
				continue
			}
		}
		st, err := GetState(p)
		if err != nil {
			keep(p, err)
			continue
		}
		if e.IsDir() {
			// A folder Windows never listed goes as it is. Any other becomes an ordinary
			// one first, so reading it never asks for a listing.
			if st.Placeholder && st.Partial && os.Remove(p) == nil {
				continue
			}
			if st.Placeholder {
				if err := Revert(p); err != nil {
					keep(p, err)
					continue
				}
			}
			inside, err := release(p, junk, edited)
			if first == nil {
				first = err
			}
			stay = append(stay, inside...)
			if len(inside) == 0 && err == nil {
				if err := os.Remove(p); err != nil {
					keep(p, err)
				}
			}
			continue
		}
		if !st.Placeholder {
			keep(p, nil) // made here
			continue
		}
		fi, err := e.Info()
		if err != nil {
			keep(p, err)
			continue
		}
		if !edited(fi, st) {
			_ = os.Chmod(p, 0o600) // Windows doesn't delete a read-only file
			if err := os.Remove(p); err != nil {
				keep(p, err)
			}
			continue
		}
		keep(p, Revert(p)) // changed here
	}
	return stay, first
}
