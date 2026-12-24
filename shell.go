package main

// What the app's page can't do by itself inside a desktop window, and asks Burrow
// for: opening the person's browser, saving a file to Downloads, and starting with
// the computer (which the desktop shell knows how to do).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"burrow/internal/product"
)

type shellAnswer struct {
	ID    int    `json:"id"`
	Value any    `json:"value"`
	Error string `json:"error"`
}

// shellLink asks the shell things over stdout; answers come back on stdin.
type shellLink struct {
	say  func(any)
	mu   sync.Mutex
	next int
	wait map[int]chan shellAnswer
}

func (l *shellLink) ask(what string, extra map[string]any) (any, error) {
	l.mu.Lock()
	l.next++
	id := l.next
	ch := make(chan shellAnswer, 1)
	l.wait[id] = ch
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.wait, id)
		l.mu.Unlock()
	}()
	m := map[string]any{"ask": what, "id": id}
	for k, v := range extra {
		m[k] = v
	}
	l.say(m)
	select {
	case a := <-ch:
		if a.Error != "" {
			return nil, errors.New(a.Error)
		}
		return a.Value, nil
	case <-time.After(5 * time.Second):
		return nil, errors.New("the " + product.Name + " window didn't answer")
	}
}

func (l *shellLink) answer(a shellAnswer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ch := l.wait[a.ID]; ch != nil {
		select {
		case ch <- a:
		default:
		}
	}
}

func (s *appServer) autostart(w http.ResponseWriter, r *http.Request) {
	if s.shell == nil {
		httpErr(w, 404, "Only the desktop app can start with the computer")
		return
	}
	extra := map[string]any{}
	if r.Method == http.MethodPost {
		var in struct{ On bool }
		if readJSON(r, &in) != nil {
			httpErr(w, 400, "bad request")
			return
		}
		extra["on"] = in.On
	}
	v, err := s.shell.ask("autostart", extra)
	if err != nil {
		s.reply(w, err)
		return
	}
	writeJSON(w, map[string]any{"on": v})
}

// openLink shows a web page in the person's own browser. Only https, so nothing on
// this computer can be started through it, and plain http to a Connect server on
// this machine, or to the help pages.
func (s *appServer) openLink(w http.ResponseWriter, r *http.Request) {
	var in struct{ URL string }
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	u, err := url.Parse(in.URL)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Host == hostOf(s.c.server()) || s.isHelp(u)))) {
		httpErr(w, 400, "That isn't a web address")
		return
	}
	if s.open != nil {
		s.open(u.String())
	}
	ok(w)
}

// isHelp reports whether u is this program's own help, which reads better next to the app
// than in place of it. Only that: other addresses here could do something.
func (s *appServer) isHelp(u *url.URL) bool {
	return s.host != "" && u.Host == s.host && u.RawQuery == "" && helpPage.MatchString(u.Path)
}

var helpPage = regexp.MustCompile(`^/help(/[a-z0-9-]+)?$`)

// ---- saving to Downloads ----

type saving struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"` // -1: not known (a folder, zipped as it is sent)
	State string `json:"state"` // saving, done, failed
	Error string `json:"error,omitempty"`
	path  string
	ended time.Time
}

type saves struct {
	mu   sync.Mutex
	next int
	all  []*saving
}

func (s *saves) list() []saving {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []saving{}
	keep := s.all[:0]
	for _, x := range s.all {
		if x.State != "saving" && time.Since(x.ended) > 10*time.Minute {
			continue
		}
		keep = append(keep, x)
		out = append(out, *x)
	}
	s.all = keep
	return out
}

func (s *saves) set(x *saving, f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

func downloadsDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "linux" {
		if b, err := exec.Command("xdg-user-dir", "DOWNLOAD").Output(); err == nil {
			if d := strings.TrimSpace(string(b)); filepath.IsAbs(d) && d != home {
				home, _ = filepath.Split(d)
				return d, os.MkdirAll(d, 0o755)
			}
		}
	}
	d := filepath.Join(home, "Downloads")
	return d, os.MkdirAll(d, 0o755)
}

// save copies a file, or a folder as a zip, from any device to Downloads.
func (s *appServer) save(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Device, Path string
		Zip          bool
	}
	if readJSON(r, &in) != nil || cleanRel(in.Path) == "" {
		httpErr(w, 400, "bad request")
		return
	}
	dir, err := downloadsDir()
	if err != nil {
		httpErr(w, 500, product.Name+" can't open your Downloads folder")
		return
	}
	name := path.Base(cleanRel(in.Path))
	if in.Zip {
		name += ".zip"
	}
	name = saveName(name)
	s.saves.mu.Lock()
	s.saves.next++
	x := &saving{ID: s.saves.next, Name: name, Total: -1, State: "saving"}
	s.saves.all = append(s.saves.all, x)
	s.saves.mu.Unlock()
	u := userOf(r)
	go func() {
		err := s.fetchTo(u, in.Device, in.Path, in.Zip, dir, x)
		s.saves.set(x, func() {
			x.ended, x.State = time.Now(), "done"
			if err != nil {
				x.State, x.Error = "failed", sentence(err)
			}
		})
		s.c.changed()
	}()
	s.c.changed()
	writeJSON(w, map[string]int{"id": x.ID})
}

// saveName makes a file's name fit for this computer's disk without changing what kind
// of file it is: the ending stays, whatever has to go.
func saveName(n string) string {
	n = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r == utf8.RuneError || strings.ContainsRune(`/\<>:"|?*`, r) || unicode.Is(unicode.Bidi_Control, r) {
			return '-'
		}
		return r
	}, n)
	n = strings.Trim(n, " .")
	ext := path.Ext(n)
	if len(ext) > 20 {
		ext = ""
	}
	stem := cutRunes(strings.TrimSuffix(n, ext), 200-len(ext))
	if strings.TrimSpace(stem) == "" {
		stem = "Download"
	}
	if !osNameOK(stem + ext) {
		stem = "_" + stem
	}
	return stem + ext
}

// cutRunes shortens s to at most n bytes without splitting a character.
func cutRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func (s *appServer) fetchTo(u *User, device, p string, zip bool, dir string, x *saving) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	uri := "/api/raw?dl=1&path=" + url.QueryEscape(p)
	if zip {
		uri = "/api/zip?path=" + url.QueryEscape(p)
	}
	var body io.ReadCloser
	var status int
	var length string
	_, me, on := s.c.ready()
	if device == "this" || (on && me.ID() == device) {
		pr, pw := io.Pipe()
		req, err := http.NewRequestWithContext(ctx, "GET", uri, nil)
		if err != nil {
			return err
		}
		pwr := &pipeWriter{h: http.Header{}, w: pw, ready: make(chan struct{})}
		go func() {
			s.a.devMux.ServeHTTP(pwr, withAuth(req, authInfo{user: u}))
			pwr.WriteHeader(200)
			_ = pw.Close()
		}()
		<-pwr.ready
		body, status, length = pr, pwr.code, pwr.h.Get("Content-Length")
	} else {
		pe, err := s.c.peer(device)
		if err != nil {
			return err
		}
		resp, err := pe.do(ctx, "GET", uri, nil, nil, 0)
		if err != nil {
			return err
		}
		body, status, length = resp.Body, resp.Status, resp.Header["Content-Length"]
	}
	defer body.Close()
	if status != 200 {
		return errors.New("that file can't be opened any more")
	}
	total := int64(-1)
	if n, err := strconv.ParseInt(length, 10, 64); err == nil {
		total = n
		if err := s.a.checkSpaceAt(dir, n); err != nil {
			return errors.New("there isn't enough free space on this computer")
		}
	}
	s.saves.set(x, func() { x.Total = total })

	tmp, err := os.CreateTemp(dir, ".burrow-save-*")
	if err != nil {
		return errors.New(product.Name + " can't write to your Downloads folder")
	}
	defer os.Remove(tmp.Name())
	buf := make([]byte, 256<<10)
	var n int64
	last := time.Now()
	for {
		m, rerr := body.Read(buf)
		if m > 0 {
			if _, err := tmp.Write(buf[:m]); err != nil {
				tmp.Close()
				return errors.New("the file couldn't be written; the disk may be full")
			}
			n += int64(m)
			if time.Since(last) > 300*time.Millisecond {
				last = time.Now()
				s.saves.set(x, func() { x.Done = n })
				s.c.changed()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			tmp.Close()
			return errPeerOffline
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if total >= 0 && n != total {
		return errors.New("the connection broke off before the whole file arrived")
	}
	ext := filepath.Ext(x.Name)
	base := strings.TrimSuffix(x.Name, ext)
	for i := 1; i < 1000; i++ {
		name := x.Name
		if i > 1 {
			name = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		dst := filepath.Join(dir, name)
		err := renameNoReplace(tmp.Name(), dst)
		if errors.Is(err, errExists) {
			continue
		}
		if err != nil {
			return err
		}
		_ = os.Chmod(dst, 0o644)
		fromInternet(dst)
		s.saves.set(x, func() { x.Done, x.Name, x.path = n, name, dst })
		return nil
	}
	return errExists
}

type pipeWriter struct {
	h     http.Header
	w     *io.PipeWriter
	code  int
	ready chan struct{}
}

func (p *pipeWriter) Header() http.Header { return p.h }
func (p *pipeWriter) WriteHeader(c int) {
	if p.code == 0 && c >= 200 {
		p.code = c
		close(p.ready)
	}
}
func (p *pipeWriter) Write(b []byte) (int, error) { p.WriteHeader(200); return p.w.Write(b) }

// show opens the folder a saved file is in, or the drive.
func (s *appServer) show(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Save  int
		Drive bool
	}
	if readJSON(r, &in) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	p, sel := "", false
	if in.Drive && s.drive != nil {
		p = s.drive.Status().Path
	}
	s.saves.mu.Lock()
	for _, x := range s.saves.all {
		if x.ID == in.Save && x.path != "" {
			p, sel = x.path, true
		}
	}
	s.saves.mu.Unlock()
	if p == "" {
		httpErr(w, 404, "That's gone")
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = explorer(p, sel)
	case "darwin":
		if cmd = exec.Command("open", p); sel {
			cmd = exec.Command("open", "-R", p)
		}
	default:
		if sel {
			p = filepath.Dir(p)
		}
		cmd = exec.Command("xdg-open", p)
	}
	if err := cmd.Start(); err != nil {
		httpErr(w, 500, "The folder couldn't be opened")
		return
	}
	go func() { _ = cmd.Wait() }()
	ok(w)
}
