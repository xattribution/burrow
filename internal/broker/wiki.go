//go:build !nowiki

package broker

import (
	"net/http"

	"burrow/internal/help"
)

func wikiFor(name string) http.Handler {
	return help.Handler(help.Options{App: name, Nav: []help.Link{{Text: "Start", URL: "/"}, {Text: "Account", URL: "/account"}}})
}
