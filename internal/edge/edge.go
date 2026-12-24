// Package edge is what a server has to mind behind Cloudflare. Cloudflare keeps copies of
// answers that don't forbid it, may compress or rewrite them on the way, and hangs up when
// an answer takes longer than about 100 seconds to begin.
package edge

import (
	"net/http"
	"strings"
)

// Behind reports whether r came through Cloudflare. Anyone can send this header, so it
// must never open anything.
func Behind(r *http.Request) bool { return r.Header.Get("Cf-Ray") != "" }

// Handler makes next's answers safe to pass through Cloudflare: private unless they say
// they are public, and unchanged. Requests that didn't come that way get what they always got.
func Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !Behind(r) {
			next.ServeHTTP(w, r)
			return
		}
		ew := &writer{ResponseWriter: w}
		next.ServeHTTP(ew, r)
		if !ew.wrote { // an empty answer; its header goes out after this
			h := w.Header()
			h.Set("Cache-Control", Control(h.Get("Cache-Control")))
		}
	})
}

type writer struct {
	http.ResponseWriter
	wrote bool
}

func (w *writer) WriteHeader(code int) {
	if !w.wrote && code >= 200 {
		w.wrote = true
		h := w.Header()
		h.Set("Cache-Control", Control(h.Get("Cache-Control")))
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *writer) Write(p []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

// Unwrap is for http.ResponseController. A flush before the first byte sends the header too.
func (w *writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *writer) FlushError() error {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Control is what a Cache-Control becomes behind Cloudflare.
func Control(cc string) string {
	low := strings.ToLower(cc)
	switch {
	case cc == "":
		return "private, no-transform"
	case strings.Contains(low, "public"), strings.Contains(low, "no-transform"):
		return cc
	case strings.Contains(low, "private"), strings.Contains(low, "no-store"):
		return cc + ", no-transform"
	}
	return "private, " + cc + ", no-transform"
}
