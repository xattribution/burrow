package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"burrow/internal/broker/brokertest"
	"burrow/internal/help"
	"burrow/internal/product"
)

// The wiki is at /help in the app, before anyone signed in too, and on the self-hosted
// server's own port, but not on the one for the internet.
func TestHelpIsServed(t *testing.T) {
	look := func(what string, code, want int, body string) {
		t.Helper()
		if code != want || (want == 200 && !strings.Contains(body, "The "+product.Name+" drive")) {
			t.Errorf("%s: %d, want %d", what, code, want)
		}
	}
	d := newDevice(t, brokertest.NewTest(t), "A", "linux", true)
	r := httptest.NewRequest("GET", help.Path+"/drive", nil)
	r.Host = d.s.host
	w := httptest.NewRecorder()
	d.s.routes().ServeHTTP(w, r)
	look("the app", w.Code, 200, w.Body.String())

	e := setup(t)
	for _, on := range []bool{false, true} {
		e.app.publicUI.Store(on)
		w = httptest.NewRecorder()
		e.app.publicRoutes().ServeHTTP(w, httptest.NewRequest("GET", help.Path+"/drive", nil))
		look("the public port", w.Code, map[bool]int{false: 404, true: 200}[on], w.Body.String())
	}
	w = httptest.NewRecorder()
	e.app.routes().ServeHTTP(w, httptest.NewRequest("GET", help.Path+"/drive", nil))
	look("the self-hosted server", w.Code, 200, w.Body.String())

	// the desktop window hands help pages to the person's browser, and nothing else here
	var opened string
	d.s.open = func(u string) { opened = u }
	at := "http://" + d.s.host
	d.do("POST", "/api/app/open", map[string]string{"url": at + "/help/ai-access"}, 200, nil)
	if opened != at+"/help/ai-access" {
		t.Error("not opened:", opened)
	}
	for _, bad := range []string{"/", "/open?k=x", "/help/../open", "/help/drive?x=1", "/helpful", "/api/app/state"} {
		d.do("POST", "/api/app/open", map[string]string{"url": at + bad}, 400, nil)
	}
}
