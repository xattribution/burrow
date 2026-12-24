package main

import (
	"bytes"
	"context"
	"io"
	"log"
	"net/http"
	"runtime/debug"
	"sync"
	"time"

	"burrow/internal/edge"
)

// Work that can take minutes before there is an answer, like handing a big upload on to
// another NAS. Behind Cloudflare the request would be cut off, and the person told that it
// failed although it went well. So there it goes on by itself, whoever asked hears in time
// that it isn't done, and asks again.

var (
	answerWithin = 80 * time.Second // Cloudflare waits a little over 100
	answerKept   = 10 * time.Minute // for someone who was cut off all the same
)

const stillSaving = "saving"

type slowAnswer struct {
	done chan struct{}
	code int
	h    http.Header
	body bytes.Buffer
}

func (s *slowAnswer) Header() http.Header         { return s.h }
func (s *slowAnswer) WriteHeader(code int)        { s.code = code }
func (s *slowAnswer) Write(p []byte) (int, error) { return s.body.Write(p) }

type slowAnswers struct {
	mu sync.Mutex
	m  map[string]*slowAnswer
}

// answerInTime runs h under key(r). A request that comes while an earlier one with the
// same key is still at work waits for that one's answer.
func (a *App) answerInTime(key func(*http.Request) string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !edge.Behind(r) {
			h(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			httpErr(w, 400, "bad request")
			return
		}
		k, all := key(r), &a.slow
		all.mu.Lock()
		s := all.m[k]
		if s == nil {
			s = &slowAnswer{done: make(chan struct{}), code: 200, h: http.Header{}}
			if all.m == nil {
				all.m = map[string]*slowAnswer{}
			}
			all.m[k] = s
			own := r.Clone(context.WithoutCancel(r.Context()))
			own.Body = io.NopCloser(bytes.NewReader(body))
			go func() {
				defer func() {
					if v := recover(); v != nil { // here nobody else catches it
						log.Printf("bug: %v\n%s", v, debug.Stack())
						s.code = 500
						s.body.Reset()
						_ = jsonEncode(&s.body, map[string]string{"error": "something went wrong here"})
					}
					close(s.done)
					time.AfterFunc(answerKept, func() { all.drop(k, s) })
				}()
				h(s, own)
			}()
		}
		all.mu.Unlock()
		t := time.NewTimer(answerWithin)
		defer t.Stop()
		select {
		case <-s.done:
		case <-r.Context().Done():
			return
		case <-t.C:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = jsonEncode(w, map[string]string{"error": "this takes a while and isn't done yet", "code": stillSaving})
			return
		}
		all.drop(k, s)
		for n, v := range s.h {
			w.Header()[n] = v
		}
		w.WriteHeader(s.code)
		_, _ = w.Write(s.body.Bytes())
	}
}

func (l *slowAnswers) drop(k string, s *slowAnswer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m[k] == s {
		delete(l.m, k)
	}
}
