package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func env(kv ...string) func(string) string {
	m := map[string]string{}
	for i := 0; i < len(kv); i += 2 {
		m["BURROW_CONNECT_"+kv[i]] = kv[i+1]
	}
	return func(k string) string { return m[k] }
}

func TestSettings(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "google")
	key := filepath.Join(dir, "AuthKey.p8")
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	_ = os.WriteFile(secret, []byte("from-a-file\n"), 0o600)
	_ = os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600)
	base := []string{"URL", "https://connect.example.com", "GOOGLE_CLIENT_ID", "id", "GOOGLE_CLIENT_SECRET", "x"}

	s, err := load(env("URL", "https://connect.example.com/", "GOOGLE_CLIENT_ID", "id", "GOOGLE_CLIENT_SECRET_FILE", secret,
		"APPLE_SERVICES_ID", "a", "APPLE_TEAM_ID", "b", "APPLE_KEY_ID", "c", "APPLE_KEY_FILE", key, "LINKS_DOMAIN", "links.example.net"))
	if err != nil {
		t.Fatal(err)
	}
	if s.addr != defaultAddr || s.httpAddr != "" || len(s.Providers) != 2 || s.Providers[0].ClientSecret != "from-a-file" || s.Limits.MonthlyRelay != 0 || s.DBPath != "/data/connect.db" {
		t.Fatalf("%+v", s)
	}
	s, err = load(env(append(base, "STRIPE_KEY", "k", "STRIPE_WEBHOOK_SECRET", "w", "STRIPE_PRICE_MONTHLY", "m", "STRIPE_PRICE_YEARLY", "y")...))
	if err != nil || s.Limits.MonthlyRelay != 100e9 || len(s.notes()) == 0 {
		t.Fatal(err)
	}
	if s, err = load(env("DEV", "1")); err != nil || s.addr != "" || s.httpAddr != devAddr || s.URL != "http://"+devAddr {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		env  []string
		says string
	}{
		"nothing":              {nil, "BURROW_CONNECT_URL"},
		"half of Google":       {[]string{"URL", "https://c.example.com", "GOOGLE_CLIENT_ID", "id"}, "GOOGLE_CLIENT_SECRET"},
		"half of Stripe":       {append(base, "STRIPE_KEY", "k"), "STRIPE_WEBHOOK_SECRET"},
		"links behind a proxy": {append(base, "HTTP_ADDR", ":1", "LINKS_DOMAIN", "links.example.net"), "BURROW_CONNECT_ADDR"},
		"half a certificate":   {append(base, "TLS_CERT", "x"), "TLS_KEY"},
		"dev in public":        {append(base, "DEV", "1"), "127.0.0.1"},
		"a port for ACME":      {[]string{"URL", "https://c.example.com:8443", "GOOGLE_CLIENT_ID", "id", "GOOGLE_CLIENT_SECRET", "x"}, "443"},
		"a word for a number":  {append(base, "RELAY_GB", "lots"), "RELAY_GB"},
		"a bad proxy":          {append(base, "TRUSTED_PROXIES", "nginx"), "TRUSTED_PROXIES"},
	} {
		if _, err := load(env(c.env...)); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
