package cloudfiles

import "strings"

// asRoot gives path the spelling of root if it is in it. Windows names a folder now one way,
// now the other: C:\Users\RUNNER~1 or C:\Users\runneradmin, however a program opened it. long
// spells out a folder that is as deep as root; it is never asked about anything deeper,
// because looking there could make Windows wait for the very answer being given.
func asRoot(path, root string, long func(string) string) string {
	is := func(p string) (string, bool) {
		if len(p) < len(root) || !strings.EqualFold(p[:len(root)], root) || len(p) > len(root) && p[len(root)] != '\\' {
			return "", false
		}
		return root + p[len(root):], true
	}
	if p, ok := is(path); ok {
		return p
	}
	end := 0
	for range strings.Count(root, `\`) + 1 {
		if end >= len(path) {
			return path // not as deep
		}
		if i := strings.IndexByte(path[end+1:], '\\'); i >= 0 {
			end += 1 + i
		} else {
			end = len(path)
		}
	}
	if !strings.Contains(path[:end], "~") {
		return path
	}
	if p, ok := is(long(path[:end]) + path[end:]); ok {
		return p
	}
	return path
}
