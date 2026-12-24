// Command preview shows the wiki while you write it: every reload reads the pages again.
//
//	go run ./internal/help/preview
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"

	"burrow/internal/help"
)

func main() {
	const dir = "internal/help"
	if _, err := os.Stat(dir + "/pages"); err != nil {
		log.Fatal("run this from the top of the repository")
	}
	addr := "127.0.0.1:47950"
	if len(os.Args) > 1 {
		addr = os.Args[1]
	}
	fmt.Println("http://" + addr + help.Path)
	log.Fatal(http.ListenAndServe(addr, help.Handler(help.Options{Live: os.DirFS(dir)})))
}
