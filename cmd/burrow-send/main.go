// burrow-send sends files and folders to someone's Burrow with the link they made for
// it. Nothing to install and no account: open it, or run it in a terminal.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"burrow/internal/receive"
	"burrow/internal/send"
)

var version = "dev"

const usage = `Sends files and folders to the person who gave you a link for it.

  %s "https://their-server/s/...#..." file-or-folder...

Keep the quotes around the link. Start it again with the same files to go on where
it stopped.
`

func main() {
	var paths []string
	var code *receive.Code
	for _, a := range os.Args[1:] {
		switch a {
		case "-h", "--help", "/?":
			console()
			fmt.Printf(usage, os.Args[0])
			return
		case "--version":
			console()
			fmt.Println(version)
			return
		}
		if c, err := receive.ParseCode(a); err == nil && code == nil {
			code = &c
		} else if strings.HasPrefix(a, "https://") {
			console()
			fail(receive.ErrCode)
		} else {
			paths = append(paths, a)
		}
	}
	if code == nil || len(paths) == 0 {
		if window(code, paths) {
			return
		}
		code, paths = ask(code, paths)
	}
	console()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, *code, paths))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// ask gets what is missing in the terminal.
func ask(code *receive.Code, paths []string) (*receive.Code, []string) {
	in := bufio.NewReader(os.Stdin)
	line := func(q string) string {
		fmt.Print(q)
		s, err := in.ReadString('\n')
		if err != nil && strings.TrimSpace(s) == "" {
			fmt.Println()
			fail(errors.New("nothing was sent"))
		}
		return strings.TrimSpace(s)
	}
	for code == nil {
		c, err := receive.ParseCode(line("Paste the link you were given: "))
		if err != nil {
			fmt.Println(err)
			continue
		}
		code = &c
	}
	for len(paths) == 0 {
		paths = words(line("Drag the files or folders into this window and press Return: "))
	}
	return code, paths
}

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
		case quote == 0 && (r == '\'' || r == '"'):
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
// and then elsewhere. It returns the exit code.
func run(ctx context.Context, code receive.Code, paths []string) int {
	defer awake()()
	s := send.New(code, paths)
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
			if p.Title() != title {
				if wide > 0 {
					fmt.Println()
				}
				title, wide, said = p.Title(), 0, time.Time{}
				fmt.Println(title)
			}
			l := p.Detail()
			if c := p.Count(); c != "" && p.Waiting == "" {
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
			return 0
		}
	}
}
