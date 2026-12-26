//go:build nowiki

package broker

import "net/http"

// The apps carry no wiki, not even by way of the Connect server that every program has in it.
func wikiFor(string) http.Handler { return http.NotFoundHandler() }
