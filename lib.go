//go:build applib

package main

// The program as a library inside an app: iPhone and iPad, where nothing may run next to
// the app. The app makes the same calls as the page of the desktop app, but without a
// port: a request goes straight to the handler and the answer comes back piece by piece.
// apple/README.md has the build, apple/Go/netspline.h the other side.

/*
#cgo darwin LDFLAGS: -framework CoreFoundation -framework Security
#include <stdint.h>
#include <stdlib.h>

typedef void (*netspline_on)(void *ctx, int64_t call, int32_t what, const void *bytes, int64_t n);
typedef int32_t (*netspline_key)(void *ctx, const void *seed, int64_t n);

static void on_call(netspline_on f, void *ctx, int64_t call, int32_t what, const void *b, int64_t n) { f(ctx, call, what, b, n); }
static int32_t key_call(netspline_key f, void *ctx, const void *b, int64_t n) { return f(ctx, b, n); }
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"burrow/internal/product"
)

// What the app is told about a call.
const (
	saidHead  = 1 // {"status":200,"headers":{...}}
	saidBytes = 2 // a piece of the answer
	saidSaved = 3 // how many bytes of it are in the file by now, as text
	saidEnd   = 4 // the answer is whole
	saidBroke = 5 // it isn't, and why
)

const settling = 8 * time.Second // how long a call waits for the server after the start and after each wake

type embedded struct {
	n      *node
	s      *appServer
	h      http.Handler
	cookie *http.Cookie
	stop   context.CancelFunc
	unlock func()
	say    func(call int64, what int32, b []byte)

	work  sync.WaitGroup // of calls
	mu    sync.Mutex
	calls map[int64]context.CancelFunc
	since atomic.Int64 // of the last start or wake, in milliseconds
	fresh sync.Mutex   // one look at the session at a time
}

var (
	libMu sync.Mutex
	lib   *embedded
)

type libConfig struct {
	State  string `json:"state"`
	Outbox string `json:"outbox"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Server string `json:"server"` // the build's own Connect server
	Key    []byte `json:"key"`    // this device's, from the Keychain
	Agent  string `json:"version"`
}

// appKey keeps the device's key where the app says: in the Keychain.
type appKey struct {
	mu   sync.Mutex
	seed []byte
	put  func([]byte) bool
}

func (k *appKey) load() ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.seed) == 0 {
		return nil, os.ErrNotExist
	}
	return bytes.Clone(k.seed), nil
}

func (k *appKey) save(seed []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.put(seed) {
		return errSave
	}
	k.seed = bytes.Clone(seed)
	return nil
}

func (k *appKey) drop() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.put(nil)
	k.seed = nil
}

func startLib(in libConfig, keys keyStore, say func(int64, int32, []byte)) (_ *embedded, err error) {
	if in.State == "" || in.Kind == "" {
		return nil, errors.New("no place for the settings")
	}
	if in.Agent != "" {
		version = in.Agent
	}
	if in.Server != "" {
		connectURL = in.Server
	}
	cfg := loadConfig()
	cfg.App, cfg.Watch, cfg.PublicAddr, cfg.Addr = true, false, "", ""
	cfg.StateDir, cfg.SendDir = in.State, in.Outbox
	cfg.Name, cfg.Keys, cfg.Back = in.Name, keys, product.Links+"signin"
	cfg.DataDir, cfg.DropDir = filepath.Join(in.State, "library"), filepath.Join(in.State, "drop")
	for _, d := range []string{in.State, cfg.DataDir, cfg.DropDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	if cfg.DataDir, err = filepath.EvalSymlinks(cfg.DataDir); err != nil {
		return nil, err
	}
	unlock, err := lockState(in.State)
	if err != nil {
		return nil, errors.New(product.Name + " is running already")
	}
	networkWatched()
	ctx, stop := context.WithCancel(context.Background())
	n, err := startNode(ctx, cfg, in.Kind, false)
	if err != nil {
		stop()
		unlock()
		return nil, err
	}
	_, _ = n.st.exec(`DELETE FROM sessions`)
	e := &embedded{n: n, stop: stop, unlock: unlock, say: say, calls: map[int64]context.CancelFunc{}}
	e.s = &appServer{a: n.a, c: n.a.acct, secret: randToken(32), host: product.ID + ".app"}
	e.h = e.s.routes()
	e.since.Store(time.Now().UnixMilli())
	e.s.goOn()
	n.a.acct.goOnCopies()
	e.sweep(in.Outbox)
	return e, nil
}

// sweep takes away what was put into the outbox and never sent: canceled, or the app ended
// before it had asked for it.
func (e *embedded) sweep(dir string) {
	des, _ := os.ReadDir(dir)
	for _, d := range des {
		fi, err := d.Info()
		if err != nil || time.Since(fi.ModTime()) < uploadKeep+24*time.Hour {
			continue
		}
		var n int
		if e.n.st.db.QueryRow(`SELECT count(*) FROM copies WHERE from_dev=? AND (from_path=? OR substr(from_path,1,?)=?)`, fromApp, d.Name(), len(d.Name())+1, d.Name()+"/").Scan(&n) == nil && n == 0 {
			_ = os.RemoveAll(filepath.Join(dir, d.Name()))
		}
	}
}

func (e *embedded) close() {
	e.mu.Lock()
	for _, stop := range e.calls {
		stop()
	}
	e.mu.Unlock()
	e.work.Wait()
	e.s.stopSends()
	e.n.close()
	e.stop()
	e.unlock()
}

// session is the cookie of the app's one session, made the way the desktop window gets its own.
func (e *embedded) session() *http.Cookie {
	e.fresh.Lock()
	defer e.fresh.Unlock()
	if e.cookie != nil {
		r := httptest.NewRequest("GET", "http://"+e.s.host+"/", nil)
		r.AddCookie(e.cookie)
		if e.n.a.sessionUser(r) != nil {
			return e.cookie
		}
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, httptest.NewRequest("GET", e.s.openURL(""), nil))
	if cs := w.Result().Cookies(); len(cs) > 0 {
		e.cookie = cs[0]
	}
	return e.cookie
}

type libCall struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Range  string `json:"range"`
	Body   []byte `json:"body"`
	Into   string `json:"into"` // a file for the answer, if it is one that went well
}

func (e *embedded) call(id int64, c libCall) {
	ctx, stop := context.WithCancel(context.Background())
	e.mu.Lock()
	e.calls[id] = stop
	e.mu.Unlock()
	e.work.Add(1)
	go func() {
		defer e.work.Done()
		w := &libAnswer{e: e, id: id, into: c.Into, h: http.Header{}}
		err := e.serve(ctx, w, c)
		if err == nil {
			err = w.close()
		} else {
			_ = w.close()
		}
		e.mu.Lock()
		delete(e.calls, id)
		e.mu.Unlock()
		stop()
		if err != nil {
			e.say(id, saidBroke, []byte(err.Error()))
			return
		}
		e.say(id, saidEnd, nil)
	}()
}

func (e *embedded) serve(ctx context.Context, w *libAnswer, c libCall) (err error) {
	r, err := http.NewRequestWithContext(ctx, c.Method, "http://"+e.s.host+c.Path, bytes.NewReader(c.Body))
	if err != nil {
		return err
	}
	r.RequestURI, r.RemoteAddr = r.URL.RequestURI(), "127.0.0.1:1"
	r.Header.Set("X-Burrow", "1")
	if len(c.Body) > 0 {
		r.Header.Set("Content-Type", "application/json")
	}
	if c.Range != "" {
		r.Header.Set("Range", c.Range)
	}
	if k := e.session(); k != nil {
		r.AddCookie(k)
	}
	if libAway(c.Path) {
		e.settle(ctx)
	}
	defer func() {
		if x := recover(); x != nil {
			if x != http.ErrAbortHandler {
				log.Printf("%s %s: %v", c.Method, r.URL.Path, x)
			}
			err = errors.New("the connection broke off")
		}
	}()
	e.h.ServeHTTP(w, r)
	return ctx.Err()
}

// libAway: calls that need another device.
func libAway(p string) bool {
	return strings.HasPrefix(p, "/api/peer/") && !strings.HasPrefix(p, "/api/peer/this/") || strings.HasPrefix(p, "/api/app/search") || strings.HasPrefix(p, "/api/app/copy")
}

// settle waits for the server right after a start or a wake. Which devices are there isn't
// known before, and a tap on a folder in the first second must not say that one is off.
func (e *embedded) settle(ctx context.Context) {
	for ctx.Err() == nil && time.Since(time.UnixMilli(e.since.Load())) < settling {
		c := e.s.c
		c.mu.Lock()
		there := !c.onLocked() || c.online && len(c.devices) > 0
		c.mu.Unlock()
		if there {
			return
		}
		sleep(ctx, 50*time.Millisecond)
	}
}

func (e *embedded) wake() {
	e.since.Store(time.Now().UnixMilli())
	e.s.c.wake()
}

// libAnswer is the http.ResponseWriter of one call.
type libAnswer struct {
	e     *embedded
	id    int64
	into  string
	h     http.Header
	code  int
	f     *os.File
	n     int64
	told  time.Time
	wrong error
}

func (w *libAnswer) Header() http.Header { return w.h }

func (w *libAnswer) WriteHeader(code int) {
	if w.code != 0 || code < 200 {
		return
	}
	w.code = code
	if w.into != "" && code < 300 {
		w.f, w.wrong = os.OpenFile(w.into, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	}
	hs := map[string]string{}
	for k := range w.h {
		hs[k] = w.h.Get(k)
	}
	b, _ := json.Marshal(map[string]any{"status": code, "headers": hs})
	w.e.say(w.id, saidHead, b)
}

func (w *libAnswer) Write(b []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	if w.wrong != nil {
		return 0, w.wrong
	}
	if w.f == nil {
		w.e.say(w.id, saidBytes, b)
		return len(b), nil
	}
	n, err := w.f.Write(b)
	w.n, w.wrong = w.n+int64(n), err
	if time.Since(w.told) > 200*time.Millisecond {
		w.told = time.Now()
		w.saved()
	}
	return n, err
}

func (w *libAnswer) saved() {
	b, _ := json.Marshal(w.n)
	w.e.say(w.id, saidSaved, b)
}

func (w *libAnswer) Flush() { w.WriteHeader(http.StatusOK) }

func (w *libAnswer) close() error {
	w.WriteHeader(http.StatusOK)
	if w.f != nil {
		w.saved()
		if err := w.f.Close(); w.wrong == nil {
			w.wrong = err
		}
	}
	return w.wrong
}

var _ io.Writer = (*libAnswer)(nil)

// ---- what the app calls ----

func bytesOf(b []byte) (unsafe.Pointer, C.int64_t) {
	if len(b) == 0 {
		return nil, 0
	}
	return unsafe.Pointer(&b[0]), C.int64_t(len(b))
}

// NetsplineStart gives NULL, or why it didn't start, for NetsplineFree.
//
//export NetsplineStart
func NetsplineStart(config *C.char, on C.netspline_on, key C.netspline_key, ctx unsafe.Pointer) *C.char {
	libMu.Lock()
	defer libMu.Unlock()
	if lib != nil {
		return C.CString(product.Name + " is running already")
	}
	var in libConfig
	if err := json.Unmarshal([]byte(C.GoString(config)), &in); err != nil {
		return C.CString(err.Error())
	}
	keys := &appKey{seed: in.Key, put: func(b []byte) bool {
		p, n := bytesOf(b)
		return C.key_call(key, ctx, p, n) != 0
	}}
	e, err := startLib(in, keys, func(call int64, what int32, b []byte) {
		p, n := bytesOf(b)
		C.on_call(on, ctx, C.int64_t(call), C.int32_t(what), p, n)
	})
	if err != nil {
		return C.CString(err.Error())
	}
	lib = e
	return nil
}

func running() *embedded {
	libMu.Lock()
	defer libMu.Unlock()
	return lib
}

// NetsplineCall answers through the callback given at the start, on any thread. It gives 0
// if nothing will come.
//
//export NetsplineCall
func NetsplineCall(id C.int64_t, request *C.char) C.int32_t {
	e := running()
	var c libCall
	if e == nil || json.Unmarshal([]byte(C.GoString(request)), &c) != nil || !strings.HasPrefix(c.Path, "/api/") {
		return 0
	}
	e.call(int64(id), c)
	return 1
}

//export NetsplineCancel
func NetsplineCancel(id C.int64_t) {
	if e := running(); e != nil {
		e.mu.Lock()
		defer e.mu.Unlock()
		if stop := e.calls[int64(id)]; stop != nil {
			stop()
		}
	}
}

//export NetsplineSleep
func NetsplineSleep() {
	if e := running(); e != nil {
		e.s.c.rest()
	}
}

//export NetsplineWake
func NetsplineWake() {
	if e := running(); e != nil {
		e.wake()
	}
}

// NetsplineMoved: this device is on another network now.
//
//export NetsplineMoved
func NetsplineMoved() { networkMoved() }

//export NetsplineStop
func NetsplineStop() {
	libMu.Lock()
	defer libMu.Unlock()
	if lib != nil {
		lib.close()
		lib = nil
	}
}

//export NetsplineFree
func NetsplineFree(s *C.char) { C.free(unsafe.Pointer(s)) }
