// burrow-send sends files and folders to someone who gave you a code for it, in a
// terminal. No account and nothing to install. It is built under the product's name,
// netspline-send. desktop/send is the same with a window.
package main

import "burrow/internal/send/term"

var (
	version    = "dev"
	connectURL = "" // the server of codes that name none; set with -ldflags as in the app
)

func main() {
	again() // double-clicked: in a terminal of its own
	term.Main(version, connectURL)
}
