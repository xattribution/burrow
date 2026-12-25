// The sending program with a window: for someone who was given a code or a link and has
// files to send. One file, nothing to install and no account. cmd/burrow-send is the same
// for a terminal, and what this one falls back to where no window can be opened.
package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"burrow/internal/product"
	"burrow/internal/send/term"
)

var (
	version    = "dev"
	connectURL = "" // the server of codes that name none; set with -ldflags as in the app
)

func main() {
	if !canShow() {
		terminal()
		term.Main(version, connectURL)
		return
	}
	u := newUI(connectURL, os.Args[1:])
	name := product.Name + " Send"
	data := ""
	if d, err := os.UserCacheDir(); err == nil { // the usual place would be named after this file, and so after the code
		data = filepath.Join(d, product.ID+"-send")
	}
	app := application.New(application.Options{
		Name:        name,
		Description: "Sends files to someone who gave you a code",
		Assets:      application.AssetOptions{Handler: u.routes(), DisableLogging: true},
		Mac:         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		Windows:     application.WindowsOptions{WebviewUserDataPath: data},
		Linux:       application.LinuxOptions{ProgramName: product.ID + "-send"},
	})
	if runtime.GOOS == "darwin" { // without it there is no Command-V
		app.Menu.Set(application.DefaultApplicationMenu())
	}
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: name, Width: 480, Height: 680, MinWidth: 360, MinHeight: 440, URL: "/", EnableFileDrop: true,
		BackgroundColour: application.NewRGB(242, 242, 247),
	})
	win.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) { u.add(e.Context().DroppedFiles()...) })
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !u.closing() { // the page asks
			e.Cancel()
		}
	})
	u.quit = app.Quit
	u.pick = func(dir bool) []string {
		d := app.Dialog.OpenFile().CanChooseFiles(!dir).CanChooseDirectories(dir).AttachToWindow(win)
		if dir {
			d.SetTitle("Choose a folder to send")
		} else {
			d.SetTitle("Choose files to send")
		}
		p, err := d.PromptForMultipleSelection()
		if err != nil {
			log.Print(err)
		}
		return p
	}
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
