package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"burrow/internal/edge"
)

func TestCacheControlBehindCloudflare(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "private, no-transform",
		"private":                "private, no-transform",
		"private, no-store":      "private, no-store, no-transform",
		"private, max-age=86400": "private, max-age=86400, no-transform",
		"no-cache":               "private, no-cache, no-transform",
		"public, max-age=300":    "public, max-age=300",
		"no-store, no-transform": "no-store, no-transform",
	} {
		if got := edge.Control(in); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
	h := edge.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) }))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Header().Get("Cache-Control") != "" {
		t.Fatal("changed although nothing is in between")
	}
	h = edge.Handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})) // an empty answer is one too
	w = httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Cf-Ray", "1")
	h.ServeHTTP(w, r)
	if cc := w.Result().Header.Get("Cache-Control"); cc != "private, no-transform" {
		t.Fatalf("an empty answer: %q", cc)
	}
}

// An answer that takes longer than Cloudflare waits: asked again, it is there, and the
// work was done once.
func TestAnswerInTime(t *testing.T) {
	defer func(d time.Duration) { answerWithin = d }(answerWithin)
	answerWithin = 100 * time.Millisecond
	a := &App{}
	var runs atomic.Int32
	h := a.answerInTime(func(*http.Request) string { return "k" }, func(w http.ResponseWriter, r *http.Request) {
		runs.Add(1)
		var in struct{ N int }
		if err := readJSON(r, &in); err != nil || r.Context().Err() != nil {
			t.Error(err, r.Context().Err())
		}
		time.Sleep(350 * time.Millisecond)
		if in.N == 0 {
			panic("boom")
		}
		w.WriteHeader(http.StatusConflict)
		writeJSON(w, in)
	})
	ask := func(body string) (int, map[string]any) {
		w, r := httptest.NewRecorder(), httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("Cf-Ray", "1")
		h(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	for _, c := range []struct {
		body string
		code int
	}{{`{"N":7}`, 409}, {`{}`, 500}} {
		runs.Store(0)
		code, out := ask(c.body)
		if code != 503 || out["code"] != "saving" {
			t.Fatal(code, out)
		}
		for code == 503 {
			code, out = ask(c.body)
		}
		if code != c.code || runs.Load() != 1 || code == 409 && out["N"] != 7.0 {
			t.Fatal(code, out, runs.Load())
		}
	}
	w := httptest.NewRecorder()
	h(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"N":7}`)))
	if w.Code != 409 {
		t.Fatal("without Cloudflare it answers when it is done:", w.Code)
	}
}

func TestOwnerUploadInPieces(t *testing.T) {
	e := setup(t)
	var s Share
	_ = json.Unmarshal(e.do("POST", "/api/shares", map[string]any{"mode": "collection", "label": "Trip"}, 200), &s)
	var up struct {
		ID, Name string
		Offset   int
		Done     bool
	}
	at := "/api/shares/" + s.ID
	_ = json.Unmarshal(e.do("POST", at+"/upload-start", map[string]any{"name": "a.txt", "size": 6}, 200), &up)
	for _, part := range []string{"abc", "def"} {
		code, b := e.put(at+"/upload-part?u="+up.ID+"&offset="+map[bool]string{true: "0", false: "3"}[part == "abc"], []byte(part))
		if code != 200 || json.Unmarshal(b, &up) != nil {
			t.Fatal(code, string(b))
		}
	}
	if !up.Done || up.Name != "a.txt" {
		t.Fatalf("%+v", up)
	}
	if b := e.do("GET", at+"/items", nil, 200); !strings.Contains(string(b), "a.txt") {
		t.Fatal(string(b))
	}
}

func TestUnnamedProxyInSettings(t *testing.T) {
	e := setup(t)
	if b := e.do("GET", "/api/settings", nil, 200); strings.Contains(string(b), "unnamed") {
		t.Fatal(string(b))
	}
	for _, from := range []string{"172.16.3.1", "203.0.113.4"} { // a public address that sends this is a visitor
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = from + ":1234"
		r.Header.Set("X-Forwarded-For", "198.51.100.7")
		if ip := e.app.clientIP(r); ip != from {
			t.Fatal("believed", from, ip)
		}
	}
	e.app.cfg.TrustedProxies = append(e.app.cfg.TrustedProxies, "192.168.1.5")
	var st Settings
	_ = json.Unmarshal(e.do("GET", "/api/settings", nil, 200), &st)
	if st.Unnamed == nil || len(st.Unnamed.Addresses) != 1 || st.Unnamed.Line != "BURROW_TRUSTED_PROXIES: 192.168.1.5,172.16.3.1" {
		t.Fatalf("%+v", st.Unnamed)
	}
}
