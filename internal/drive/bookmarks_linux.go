package drive

import (
	"encoding/xml"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"burrow/internal/product"
)

// The drive's entry in the side bar of file managers. GNOME, Cinnamon, MATE and Xfce
// read GTK's list; KDE has its own. Both files belong to the person, so only our own
// line is ever touched, and only if the desktop already has such a file or is
// running.

func fileURL(path string) string { return (&url.URL{Scheme: "file", Path: path}).String() }

func configHome() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(d) {
		return d
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".config")
}

func dataHome() string {
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		return d
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "share")
}

func addBookmarks(path string) {
	gtk := filepath.Join(configHome(), "gtk-3.0", "bookmarks")
	b, err := os.ReadFile(gtk)
	if err == nil || os.IsNotExist(err) && os.Getenv("XDG_CURRENT_DESKTOP") != "" && !strings.Contains(os.Getenv("XDG_CURRENT_DESKTOP"), "KDE") {
		if s := gtkWith(string(b), path); s != string(b) && os.MkdirAll(filepath.Dir(gtk), 0o700) == nil {
			_ = replaceKept(gtk, s)
		}
	}
	kde := filepath.Join(dataHome(), "user-places.xbel")
	if b, err := os.ReadFile(kde); err == nil {
		if s := kdeWith(string(b), path); s != string(b) {
			_ = replaceKept(kde, s)
		}
	}
}

func removeBookmarks(path string) {
	gtk := filepath.Join(configHome(), "gtk-3.0", "bookmarks")
	if b, err := os.ReadFile(gtk); err == nil {
		if s := gtkWithout(string(b), path); s != string(b) {
			_ = replaceKept(gtk, s)
		}
	}
	kde := filepath.Join(dataHome(), "user-places.xbel")
	if b, err := os.ReadFile(kde); err == nil {
		if s := kdeWithout(string(b), path); s != string(b) {
			_ = replaceKept(kde, s)
		}
	}
}

// replaceKept swaps in a new content in one step, through a link if the file is one
// and with the permissions it had.
func replaceKept(file, content string) error {
	if real, err := filepath.EvalSymlinks(file); err == nil {
		file = real
	}
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(file); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := writeFile(file, []byte(content), true); err != nil {
		return err
	}
	return os.Chmod(file, mode)
}

func gtkWithout(s, path string) string {
	u := fileURL(path)
	var out []string
	for _, l := range strings.SplitAfter(s, "\n") {
		first, _, _ := strings.Cut(strings.TrimRight(l, "\n"), " ")
		if first != u {
			out = append(out, l)
		}
	}
	return strings.Join(out, "")
}

func gtkWith(s, path string) string {
	u := fileURL(path)
	for _, l := range strings.Split(s, "\n") {
		if first, _, _ := strings.Cut(l, " "); first == u {
			return s
		}
	}
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return s + u + " " + product.Name + "\n"
}

func xmlText(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func kdeWith(s, path string) string {
	end := strings.LastIndex(s, "</xbel>")
	if end < 0 || kdeWithout(s, path) != s {
		return s
	}
	icon := ""
	if strings.Contains(s, "xmlns:bookmark=") {
		icon = `
   <metadata owner="http://freedesktop.org">
    <bookmark:icon name="folder-cloud"/>
   </metadata>`
	}
	return s[:end] + ` <bookmark href="` + xmlText(fileURL(path)) + `">
  <title>` + product.Name + `</title>
  <info>` + icon + `
   <metadata owner="http://www.kde.org">
    <ID>` + product.ID + `-drive</ID>
   </metadata>
  </info>
 </bookmark>
` + s[end:]
}

func kdeWithout(s, path string) string {
	start := strings.Index(s, `<bookmark href="`+xmlText(fileURL(path))+`"`)
	if start < 0 {
		return s
	}
	end := strings.Index(s[start:], "</bookmark>")
	if end < 0 {
		return s
	}
	end += start + len("</bookmark>")
	for start > 0 && (s[start-1] == ' ' || s[start-1] == '\t') {
		start--
	}
	if end < len(s) && s[end] == '\n' {
		end++
	}
	return s[:start] + s[end:]
}
