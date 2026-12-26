// The consumer edition's desktop app: a window, a tray icon and "start with the computer" around
// the program itself, which runs next to it as a process of its own. If the window
// crashes the drive goes on working, and if the program stops it is started again.
package main

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed build/appicon.png
var icon []byte

//go:embed build/tray.png
var trayIcon []byte

//go:embed build/tray-mac.png
var trayTemplate []byte

const (
	// The packages, the installers and the connect workflow read these three from here
	// (package/names.sh, package/windows.nsi). docs/DESIGN.md, section 19, says what else to change.
	appName = "Netspline"
	appID   = "com.netspline.desktop"
	scheme  = "netspline://" // without the ://, also the start of the programs' file names
	// shown while the program starts, and if it can't
	starting = `<!doctype html><meta charset="utf-8"><style>:root{color-scheme:light dark}body{font:17px/1.5 system-ui;display:grid;place-items:center;height:96vh;margin:0 32px;text-align:center;background:Canvas;color:CanvasText}</style><p>`
)

var slug = strings.TrimSuffix(scheme, "://")

type shell struct {
	app  *application.App
	win  *application.WebviewWindow
	node *node
}

func main() {
	hidden := false // started with the computer: no window until someone asks
	first := ""
	for _, a := range os.Args[1:] {
		if a == "--hidden" {
			hidden = true
		}
		if strings.HasPrefix(a, scheme) {
			first = a
		}
	}
	s := &shell{}
	s.app = application.New(application.Options{
		Name:        appName,
		Description: "Your devices' files, on all your devices",
		Icon:        icon,
		Mac:         application.MacOptions{ActivationPolicy: application.ActivationPolicyRegular},
		Linux:       application.LinuxOptions{ProgramName: slug},
		SingleInstance: &application.SingleInstanceOptions{UniqueID: appID, OnSecondInstanceLaunch: func(d application.SecondInstanceData) {
			for _, a := range d.Args {
				if strings.HasPrefix(a, scheme) {
					s.open(a)
					return
				}
			}
			s.open("")
		}},
		OnShutdown: func() { s.node.stop() },
	})
	s.app.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(e *application.ApplicationEvent) { s.open(e.Context().URL()) })
	if runtime.GOOS == "darwin" { // a click on the Dock icon
		s.app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { s.open("") })
	}

	s.win = s.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "main", Title: appName, Width: 1120, Height: 760, MinWidth: 380, MinHeight: 480, Hidden: hidden,
		HTML: starting + "Starting", BackgroundColour: application.NewRGB(0, 0, 0),
	})
	s.win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) { // sharing goes on; Quit is in the tray
		s.win.Hide()
		e.Cancel()
	})
	s.tray()

	s.node = &node{said: s.said}
	s.node.up = func() { s.show(first); first = "" }
	s.node.down = func(why string) { s.win.SetHTML(starting + why) }
	// not before the window is there: an address given to it earlier is lost
	var once sync.Once
	s.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) { once.Do(func() { go s.node.run() }) })
	if err := s.app.Run(); err != nil {
		log.Fatal(err)
	}
}

func (s *shell) tray() {
	t := s.app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		t.SetTemplateIcon(trayTemplate)
	} else {
		t.SetIcon(trayIcon)
	}
	t.SetTooltip(appName)
	m := s.app.NewMenu()
	m.Add("Open " + appName).OnClick(func(*application.Context) { s.open("") })
	m.AddSeparator()
	auto := m.AddCheckbox("Start with the computer", s.autostart())
	auto.OnClick(func(*application.Context) {
		if err := s.setAutostart(!s.autostart()); err != nil {
			log.Print(err)
		}
		auto.SetChecked(s.autostart())
	})
	m.AddSeparator()
	m.Add("Quit").OnClick(func(*application.Context) { s.app.Quit() })
	t.SetMenu(m)
	t.OnClick(func() { s.open("") })
}

func (s *shell) autostart() bool {
	st, err := s.app.Autostart.Status()
	return err == nil && st.Enabled
}

func (s *shell) setAutostart(on bool) error {
	if on {
		return s.app.Autostart.EnableWithOptions(application.AutostartOptions{Identifier: appID, Arguments: []string{"--hidden"}})
	}
	return s.app.Autostart.Disable()
}

// open brings the window up, at the place a link names. The app asks before
// it acts on one: any website can open such a link.
func (s *shell) open(link string) {
	s.show(link)
	s.win.Show()
	s.win.Restore()
	s.win.Focus()
}

func (s *shell) show(link string) {
	where := ""
	if u, err := url.Parse(link); err == nil && u.Scheme == slug && u.Host == "join" {
		where = "join?code=" + url.QueryEscape(u.Query().Get("code"))
	}
	s.node.where(where, func(u string) {
		if where != "" || !s.node.shown {
			s.node.shown = true
			s.win.SetURL(u)
		}
	})
}

// said handles a question from the app's own page, which reaches us through the program.
func (s *shell) said(m message) (any, error) {
	switch m.Ask {
	case "autostart":
		if m.On != nil {
			if err := s.setAutostart(*m.On); err != nil {
				return nil, err
			}
		}
		return s.autostart(), nil
	}
	return nil, errors.New("not known here")
}

// ---- the program's process ----

type message struct {
	URL string `json:"url,omitempty"`
	ID  int    `json:"id,omitempty"`
	Ask string `json:"ask,omitempty"`
	On  *bool  `json:"on,omitempty"`
}

type node struct {
	said  func(message) (any, error)
	up    func()
	down  func(string)
	shown bool

	mu     sync.Mutex
	in     io.WriteCloser
	base   string // the address of the running one
	wait   []func(string)
	cancel context.CancelFunc
	ended  bool
}

// program finds the program itself, next to this one.
func program() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", err
	}
	name := slug + "-node"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(filepath.Dir(exe), name)
	if _, err := os.Stat(p); err != nil {
		return "", errors.New("part of " + appName + " is missing. Install it again.")
	}
	return p, nil
}

func (n *node) run() {
	wait := time.Second
	for {
		began := time.Now()
		err := n.once()
		n.mu.Lock()
		ended := n.ended
		n.in, n.base, n.shown = nil, "", false
		n.mu.Unlock()
		if ended {
			return
		}
		log.Printf("%s-node stopped: %v", slug, err)
		if time.Since(began) > time.Minute {
			wait = time.Second
		}
		if wait > 4*time.Second {
			n.down(appName + " keeps stopping. Restart the computer, or install it again. Your files aren't affected.")
		} else {
			n.down("Starting again")
		}
		time.Sleep(wait)
		wait = min(wait*2, time.Minute)
	}
}

func (n *node) once() error {
	p, err := program()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, p, "app", "--shell")
	quiet(cmd)
	if f, err := logFile(); err == nil {
		cmd.Stderr = f
		defer f.Close()
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	n.mu.Lock()
	n.in, n.cancel = in, cancel
	n.mu.Unlock()
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		var m message
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		switch {
		case m.Ask != "":
			v, err := n.said(m)
			ans := map[string]any{"cmd": "answer", "id": m.ID, "value": v}
			if err != nil {
				ans["error"] = err.Error()
			}
			n.send(ans)
		case m.URL != "":
			n.mu.Lock()
			first := n.base == ""
			n.base = m.URL
			ws := n.wait
			n.wait = nil
			n.mu.Unlock()
			for _, w := range ws {
				w(m.URL)
			}
			if first {
				n.up()
			}
		}
	}
	return cmd.Wait()
}

func (n *node) send(v any) {
	b, _ := json.Marshal(v)
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.in != nil {
		_, _ = n.in.Write(append(b, '\n'))
	}
}

// where asks for the address of a place in the app and passes it to use.
func (n *node) where(place string, use func(string)) {
	n.mu.Lock()
	if n.in == nil || n.base == "" { // still starting: up() comes back here
		n.mu.Unlock()
		return
	}
	n.wait = append(n.wait, use)
	n.mu.Unlock()
	n.send(map[string]string{"cmd": "url", "go": place})
}

// stop closes the program's stdin, which it takes as the sign to end, and gives the drive
// time to go away cleanly.
func (n *node) stop() {
	n.mu.Lock()
	n.ended = true
	in, cancel := n.in, n.cancel
	n.in = nil
	n.mu.Unlock()
	if in == nil {
		return
	}
	_ = in.Close()
	for range 80 {
		time.Sleep(100 * time.Millisecond)
		n.mu.Lock()
		gone := n.base == ""
		n.mu.Unlock()
		if gone {
			return
		}
	}
	cancel()
}

// logFile is where the program's own messages go, started over once it gets long.
func logFile() (*os.File, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir = filepath.Join(dir, appName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, slug+".log")
	if fi, err := os.Stat(p); err == nil && fi.Size() > 5<<20 {
		_ = os.Rename(p, p+".old")
	}
	return os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}
