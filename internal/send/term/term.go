// Package term is the sending program in a terminal (cmd/burrow-send). The one with a
// window (desktop/send) is this as well where it can't open one.
package term

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"burrow/internal/product"
	"burrow/internal/receive"
	"burrow/internal/send"
)

const usage = `Sends files and folders to the person who gave you a code.

  %[1]s CODE FILE-OR-FOLDER...
  %[1]s --as "Your name" CODE FILE-OR-FOLDER...

A link works in place of a code; put it in quotes. If this stops for any reason, start
it again with the same files: it goes on where it stopped, for a week.
`

// Main is the whole program. connectURL is the server of codes that name none.
func Main(version, connectURL string) {
	stdin = bufio.NewReader(os.Stdin) // which may only just have been opened
	var paths []string
	var code *receive.Code
	who, alone := "", len(os.Args) == 1
	for i := 1; i < len(os.Args); i++ {
		switch a := os.Args[i]; {
		case a == "-h" || a == "--help" || a == "/?":
			fmt.Printf(usage, filepath.Base(os.Args[0]))
			return
		case a == "--version":
			fmt.Println(product.Name, "Send", version)
			return
		case a == "--as" && i+1 < len(os.Args):
			i++
			who = os.Args[i]
		default:
			if code == nil {
				if c, err := receive.ParseCode(a); err == nil {
					code = &c
					continue
				} else if strings.HasPrefix(a, "https://") || strings.HasPrefix(strings.ToUpper(a), receive.Prefix+"-") {
					fail(err)
				}
			}
			paths = append(paths, a)
		}
	}
	if l, ok := send.Recall(); ok && alone && yes(fmt.Sprintf("Last time this didn't finish: %s. Go on with it?", What(l.Paths))) {
		if c, err := receive.ParseCode(l.Code); err == nil {
			code, paths, who = &c, l.Paths, l.Who
		}
	}
	asked := code == nil || len(paths) == 0
	if code == nil {
		if c, ok := receive.InName(os.Args[0]); ok {
			code = &c
		}
	}
	code, paths = ask(code, paths)
	if code.Server == "" {
		if code.Server = connectURL; code.Server == "" {
			fail(errors.New("this code doesn't say which server it is for. Ask for the link instead"))
		}
	}
	if who == "" {
		who = UserName()
		if asked {
			if s := line(fmt.Sprintf("Your name, for the other side [%s]: ", who)); s != "" {
				who = s
			}
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	n := run(ctx, *code, paths, who)
	if asked { // the window this opened in would close with the last words
		line("Press Return to close this. ")
	}
	os.Exit(n)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// UserName is what this computer calls the person using it.
func UserName() string {
	u, err := user.Current()
	if err != nil {
		h, _ := os.Hostname()
		return h
	}
	if u.Name != "" {
		return u.Name
	}
	return u.Username[strings.LastIndex(u.Username, `\`)+1:]
}

// What names what was picked: "Trip and 2 more".
func What(paths []string) string {
	s := filepath.Base(paths[0])
	if n := len(paths) - 1; n > 0 {
		s += fmt.Sprintf(" and %d more", n)
	}
	return s
}

var (
	stdin *bufio.Reader
	over  bool // there is nothing more to read
)

func line(q string) string {
	fmt.Print(q)
	s, err := stdin.ReadString('\n')
	s = strings.TrimSpace(s)
	if err != nil && s == "" {
		fmt.Println()
		over = true
	}
	return s
}

func yes(q string) bool {
	s := strings.ToLower(line(q + " [Y/n] "))
	return s == "" || strings.HasPrefix(s, "y")
}

// ask gets what is missing in the terminal.
func ask(code *receive.Code, paths []string) (*receive.Code, []string) {
	need := func(q string) string {
		s := line(q)
		if over {
			fail(errors.New("nothing was sent"))
		}
		return s
	}
	for code == nil {
		c, err := receive.ParseCode(need("Paste the code or link you were given: "))
		if err != nil {
			fmt.Println(upper(err.Error()) + ".")
			continue
		}
		code = &c
	}
	for len(paths) == 0 {
		paths = words(need("Drag the files or folders into this window and press Return: "))
	}
	return code, paths
}

func upper(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// words takes a line apart the way a terminal writes dropped files into it: with
// quotes, or a backslash before each odd character.
func words(s string) (out []string) {
	var b strings.Builder
	var quote rune
	esc, any := false, false
	for _, r := range s {
		switch {
		case esc:
			b.WriteRune(r)
			esc = false
		case r == '\\' && quote != '\'' && os.PathSeparator != '\\':
			esc, any = true, true
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '\'' && os.PathSeparator != '\\' || r == '"'):
			quote, any = r, true
		case quote == 0 && (r == ' ' || r == '\t'):
			if any {
				out = append(out, b.String())
			}
			b.Reset()
			any = false
		default:
			b.WriteRune(r)
			any = true
		}
	}
	if any {
		out = append(out, b.String())
	}
	return out
}

// run sends and shows how it goes, a line that changes in a terminal and one line now
// and then elsewhere. It returns the exit code: 0 for everything sent, 2 for all but
// some files, 1 for stopped.
func run(ctx context.Context, code receive.Code, paths []string, who string) int {
	s := send.New(code, paths, who)
	_ = send.Remember(send.Last{Code: code.String(), Who: who, Paths: s.Paths()})
	end := make(chan error, 1)
	go func() { end <- s.Run(ctx) }()
	fi, err := os.Stdout.Stat()
	tty := err == nil && fi.Mode()&os.ModeCharDevice != 0
	t := time.NewTicker(time.Second)
	defer t.Stop()
	title, said := "", time.Time{}
	wide := 0
	for {
		select {
		case <-t.C:
			p := s.Progress()
			if h := head(p); h != title {
				if wide > 0 {
					fmt.Println()
				}
				title, wide, said = h, 0, time.Time{}
				fmt.Println(title)
			}
			l := p.Detail()
			if c := p.Count(); c != "" && p.Waiting == "" && p.Paused == "" {
				l += " (" + c + ")"
			}
			if tty {
				fmt.Printf("\r%-*s", wide, l)
				wide = max(wide, len(l))
			} else if time.Since(said) > 30*time.Second && l != "" {
				fmt.Println(l)
				said = time.Now()
			}
		case err := <-end:
			p := s.Progress()
			if wide > 0 {
				fmt.Println()
			}
			fmt.Println(p.Title())
			if ctx.Err() == nil || err == nil {
				fmt.Println(p.Detail())
			} else {
				fmt.Println("Start it again with the same files to go on where it stopped.")
			}
			for _, f := range p.Failed {
				fmt.Printf("  not sent: %s: %s\n", f.Path, f.Why)
			}
			if n := p.FailedCount - len(p.Failed); n > 0 {
				fmt.Printf("  and %d more\n", n)
			}
			switch {
			case err != nil:
				return 1
			case p.FailedCount > 0:
				return 2
			}
			send.Forget()
			return 0
		}
	}
}

func head(p send.Progress) string {
	if w := p.Way(); w != "" {
		return p.Title() + ", " + w
	}
	return p.Title()
}
