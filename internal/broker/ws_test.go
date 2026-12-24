package broker_test

import (
	"net/http"
	"testing"

	"burrow/internal/broker/brokertest"
	"burrow/internal/ws"
)

// Everything about tunnels once more, over WebSockets.
func TestTunnelsOverWebSocket(t *testing.T) {
	webTunnels.Store(true)
	defer webTunnels.Store(false)
	t.Run("relay", TestTunnelAndRelay)
	t.Run("http2", TestRelayOverTLSAndHTTP2)
	t.Run("shares", TestShareHostnames)
}

func TestTunnelNeedsAnUpgrade(t *testing.T) {
	s := brokertest.NewTest(t)
	d, _ := first(t, s, "ann@example.test")
	for name, change := range map[string]func(http.Header){
		"nothing":          func(h http.Header) { clear(h) },
		"a version before": func(h http.Header) { h.Set("Sec-WebSocket-Version", "8") },
		"a short key":      func(h http.Header) { h.Set("Sec-WebSocket-Key", "c2hvcnQ=") },
		"no connection":    func(h http.Header) { h.Del("Connection") },
	} {
		req, _ := http.NewRequest("GET", s.URL+"/v1/tunnel", nil)
		ws.Offer(req)
		change(req.Header)
		d.SignRequest(req, nil, false)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 426 || !ws.Has(res.Header, "Upgrade", "websocket") || !ws.Has(res.Header, "Upgrade", "burrow-tunnel/1") {
			t.Error(name, res.StatusCode, res.Header)
		}
	}
}
