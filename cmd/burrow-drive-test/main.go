// Command burrow-drive-test runs the Burrow drive over a local folder, to try the
// drive on an operating system without a second device.
//
//	burrow-drive-test -from ./sample
//
// The folders in ./sample act as devices, and the folders in those as shared
// folders. While it runs, type "off Name" and "on Name" to make a device unreachable
// and back, "status", "outbox", "retry ID", "discard ID", and "quit".
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"burrow/internal/drive"
	"burrow/internal/drive/localfs"
	"burrow/internal/product"
)

func main() {
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	from := flag.String("from", "", "folder to serve; its folders act as devices (required)")
	at := flag.String("at", "", "where the drive appears (default: "+product.Name+" in the home folder)")
	cache := flag.String("cache", "", "folder for the cache and the outbox (default: burrow-drive-test in the user's config folder)")
	limit := flag.Int64("cache-mb", 512, "size of the cache in MB")
	keep := flag.Bool("keep", false, "on quit, leave the drive's folder for the next start (Windows)")
	flag.Parse()
	if *from == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*from, *at, *cache, *limit, *keep); err != nil {
		log.Fatal(err)
	}
}

func run(from, at, cache string, limit int64, keep bool) error {
	from, err := filepath.Abs(from)
	if err != nil {
		return err
	}
	if cache == "" {
		c, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		cache = filepath.Join(c, "burrow-drive-test")
	}
	files, err := localfs.New(from)
	if err != nil {
		return err
	}
	defer files.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := files.Watch(ctx); err != nil {
		return err
	}
	m := drive.NewMounter()
	if err := m.Available(); err != nil {
		return err
	}
	name, _ := os.Hostname()
	path, err := m.Mount(ctx, files, drive.Options{Dir: cache, Path: at, DeviceName: name, CacheLimit: limit << 20, Log: log.Printf})
	if err != nil {
		return err
	}
	log.Printf("the drive is at %s", path)

	lines := make(chan string)
	go func() {
		in := bufio.NewScanner(os.Stdin)
		for in.Scan() {
			lines <- strings.TrimSpace(in.Text())
		}
		// without a terminal it runs until a signal
	}()
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case l := <-lines:
			cmd, arg, _ := strings.Cut(l, " ")
			var err error
			switch cmd {
			case "":
			case "quit", "exit":
				break loop
			case "off", "on":
				files.SetOnline(arg, cmd == "on")
			case "status":
				fmt.Printf("%+v\n", m.Status())
			case "outbox":
				for _, o := range m.Outbox() {
					fmt.Printf("%s  %-8s %d/%d  %s  %s\n", o.ID, o.State, o.Sent, o.Size, o.Path, o.Error)
				}
			case "retry":
				err = m.Retry(arg)
			case "discard":
				err = m.Discard(arg)
			default:
				fmt.Println("commands: on NAME, off NAME, status, outbox, retry ID, discard ID, quit")
			}
			if err != nil {
				fmt.Println(err)
			}
		}
	}
	end, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if keep {
		return m.Close(end)
	}
	return m.Unmount(end)
}
