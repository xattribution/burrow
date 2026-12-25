package broker_test

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"burrow/internal/broker/brokertest"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

// A device gets a certificate for its share hostname through the server, which
// never holds the key. Needs a local ACME server that resolves every name to
// 127.0.0.1, such as Pebble with pebble-challtestsrv:
//
//	BURROW_TEST_ACME=https://127.0.0.1:14000/dir BURROW_TEST_ACME_PORT=5001 SSL_CERT_FILE=pebble.minica.pem go test -run ACME
func TestACMEThroughTheTunnel(t *testing.T) {
	dir := os.Getenv("BURROW_TEST_ACME")
	if dir == "" {
		t.Skip("BURROW_TEST_ACME isn't set")
	}
	s := brokertest.NewTest(t)
	ln, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("BURROW_TEST_ACME_PORT")) // where the ACME server looks
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = s.Serve(ctx, ln, &tls.Config{}) }()

	d, _ := first(t, s, "ann@example.test")
	name := host(t, d)
	m := &autocert.Manager{Prompt: autocert.AcceptTOS, HostPolicy: autocert.HostWhitelist(name), Client: &acme.Client{DirectoryURL: dir}}
	sess, _ := d.dialTunnel()
	serve(sess, nil, func(c net.Conn) {
		srv := tls.Server(c, m.TLSConfig())
		defer srv.Close()
		if srv.Handshake() == nil && srv.ConnectionState().NegotiatedProtocol != acme.ALPNProto {
			_, _ = io.WriteString(srv, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nhi")
		}
	})
	hc := &http.Client{Timeout: time.Minute, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // the test CA's root is new each time
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
		},
	}}
	res, err := hc.Get("https://" + name + "/s/x")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	leaf := res.TLS.PeerCertificates[0]
	if b, _ := io.ReadAll(res.Body); string(b) != "hi" || leaf.VerifyHostname(name) != nil {
		t.Fatal(string(b), leaf.DNSNames)
	}
	t.Logf("certificate for %v by %s", leaf.DNSNames, leaf.Issuer)
}
