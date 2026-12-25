//go:build !nowiki

package main

import "burrow/internal/help"

// wiki is the help the self-hosted server has at /help. The desktop app is built with
// -tags nowiki: it links to the wiki of the server it uses, so it carries no copy.
var wiki = help.Handler(help.Options{Nav: []help.Link{{Text: "Files", URL: "/"}}})
