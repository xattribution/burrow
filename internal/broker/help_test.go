package broker_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"burrow/internal/broker/brokertest"
)

// The wiki is part of the website, and the website's pages lead to it.
func TestHelpOnTheWebsite(t *testing.T) {
	srv := brokertest.NewTest(t)
	for path, want := range map[string]string{"/help": "What do you want to do?", "/help/approve-device": `href="/account"`, "/": `href="/help"`, "/llms.txt": "/help"} {
		r, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != 200 || !strings.Contains(string(b), want) {
			t.Errorf("%s: %d, without %q", path, r.StatusCode, want)
		}
	}
}
