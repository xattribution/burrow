package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"burrow/internal/broker/brokertest"
	"burrow/internal/product"
)

// The wiki is on the self-hosted server, on the port for the internet only if the owner
// turned the web UI on there. The app has none: it says where its server's is.
func TestHelpIsOnTheServer(t *testing.T) {
	get := func(h http.Handler, host string) (int, string) {
		r := httptest.NewRequest("GET", "/help/drive", nil)
		if host != "" {
			r.Host = host
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	e := setup(t)
	if wiki != nil {
		if code, body := get(e.app.routes(), ""); code != 200 || !strings.Contains(body, "The "+product.Name+" drive") {
			t.Error("the self-hosted server:", code)
		}
		for _, on := range []bool{false, true} {
			e.app.publicUI.Store(on)
			if code, _ := get(e.app.publicRoutes(), ""); (code == 200) != on {
				t.Errorf("the public port, with the web UI %v: %d", on, code)
			}
		}
	}

	srv := brokertest.NewTest(t)
	d := newDevice(t, srv, "A", "linux", true)
	if code, _ := get(d.s.routes(), d.s.host); code != 404 {
		t.Error("the app has the wiki itself:", code)
	}
	var st struct{ Server struct{ Help string } }
	d.do("GET", "/api/app/state", nil, 200, &st)
	if st.Server.Help != srv.URL+"/help" {
		t.Errorf("the app's help is at %q", st.Server.Help)
	}
	var opened string
	d.s.open = func(u string) { opened = u }
	d.do("POST", "/api/app/open", map[string]string{"url": st.Server.Help + "/drive"}, 200, nil)
	if opened != srv.URL+"/help/drive" {
		t.Error("not opened:", opened)
	}
	d.do("POST", "/api/app/open", map[string]string{"url": "http://" + d.s.host + "/help"}, 400, nil)
}
