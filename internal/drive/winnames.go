package drive

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// Windows can't have every name another system can: some characters, endings and
// words are taken, and "Notes" and "notes" are the same. winNames gives each entry a
// name Windows accepts, the same one every time.

// winName replaces what Windows refuses with characters that look alike.
func winName(name string) string {
	s := strings.Map(func(r rune) rune {
		switch r {
		case '<', '>', ':', '"', '|', '?', '*', '\\':
			return r + 0xFEE0 // the full-width form
		}
		if r < 32 {
			return 0x2400 + r // the picture of the control character
		}
		return r
	}, name)
	if strings.HasSuffix(s, ".") {
		s = s[:len(s)-1] + "\uFF0E"
	} else if strings.HasSuffix(s, " ") {
		s = s[:len(s)-1] + "\u2007"
	}
	stem, _, _ := strings.Cut(s, ".")
	switch u := strings.ToUpper(strings.TrimRight(stem, " ")); u {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		s = "_" + s
	default:
		if len(u) == 4 && (strings.HasPrefix(u, "COM") || strings.HasPrefix(u, "LPT")) && u[3] >= '0' && u[3] <= '9' {
			s = "_" + s
		}
	}
	return s
}

// winNames returns the entries by the name they get on Windows.
func winNames(list []Info) map[string]Info {
	list = append([]Info(nil), list...)
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	out := make(map[string]Info, len(list))
	taken := make(map[string]bool, len(list))
	var rest []Info
	for _, i := range list { // names that need no change come first
		if w := winName(i.Name); w == i.Name && !taken[strings.ToLower(w)] {
			taken[strings.ToLower(w)] = true
			out[w] = i
		} else {
			rest = append(rest, i)
		}
	}
	for _, i := range rest {
		w := winName(i.Name)
		ext := path.Ext(w)
		stem := w[:len(w)-len(ext)]
		if stem == "" {
			stem, ext = w, ""
		}
		for n := 2; taken[strings.ToLower(w)]; n++ {
			w = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		taken[strings.ToLower(w)] = true
		out[w] = i
	}
	return out
}

// ---------- how much to send ----------

type sequence struct{ from, next, window int64 }

const (
	widenFirst = 4 * blockSize  // 2 MB, once a second question follows the first
	widenMost  = 64 * blockSize // 32 MB
)

// widen decides how much of a file to send when a program asks for length bytes at
// off: the rest of the block, or a growing window when it goes on where the last
// answer ends. s is what is known about the reader, updated.
func (s *sequence) widen(off, length int64) int64 {
	n := (off+length+blockSize-1)/blockSize*blockSize - off
	if s.next > 0 && off > s.from && off+n < s.next {
		return n // on its way already, just not here yet: nothing more is needed
	}
	window := int64(0)
	if s.next > 0 && off > s.from && off <= s.next {
		window = min(max(s.window*2, widenFirst), widenMost)
		n = max(n, window)
	}
	*s = sequence{off, off + n, window}
	return n
}
