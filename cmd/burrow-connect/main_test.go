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

	"burrow/internal/broker"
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

	// usernames and passwords: on by themselves when nothing else is set up
	stripe := []string{"STRIPE_KEY", "k", "STRIPE_WEBHOOK_SECRET", "w", "STRIPE_PRICE_MONTHLY", "m", "STRIPE_PRICE_YEARLY", "y"}
	for _, c := range []struct {
		env  []string
		on   bool
		says string
	}{
		{[]string{"URL", "https://connect.example.com"}, true, "username and password"},
		{base, false, "Google"},
		{append(base, "PASSWORDS", "1"), true, "username and password, Google"},
		{append(base, "PASSWORDS", "0"), false, "Google"},
		{append(base, stripe...), false, "Google"},
		{[]string{"DEV", "1"}, false, "developer sign-in"},
		{[]string{"DEV", "1", "PASSWORDS", "1"}, true, "username and password, developer sign-in"},
	} {
		s, err := load(env(c.env...))
		if err != nil || s.Passwords != c.on || s.ways() != "ways to sign in: "+c.says {
			t.Errorf("%v: %v %+v", c.env, err, s)
		}
	}

	for name, c := range map[string]struct {
		env  []string
		says string
	}{
		"nothing":                {nil, "BURROW_CONNECT_URL"},
		"half of Google":         {[]string{"URL", "https://c.example.com", "GOOGLE_CLIENT_ID", "id"}, "GOOGLE_CLIENT_SECRET"},
		"half of Stripe":         {append(base, "STRIPE_KEY", "k"), "STRIPE_WEBHOOK_SECRET"},
		"links behind a proxy":   {append(base, "HTTP_ADDR", ":1", "LINKS_DOMAIN", "links.example.net"), "BURROW_CONNECT_ADDR"},
		"half a certificate":     {append(base, "TLS_CERT", "x"), "TLS_KEY"},
		"dev in public":          {append(base, "DEV", "1"), "127.0.0.1"},
		"a port for ACME":        {[]string{"URL", "https://c.example.com:8443", "GOOGLE_CLIENT_ID", "id", "GOOGLE_CLIENT_SECRET", "x"}, "443"},
		"a word for a number":    {append(base, "RELAY_GB", "lots"), "RELAY_GB"},
		"passwords and payments": {append(append(base, stripe...), "PASSWORDS", "1"), "doesn't take passwords"},
		"payments and no way in": {append([]string{"URL", "https://c.example.com"}, stripe...), "needs Google or Apple"},
		"no way to sign in":      {[]string{"URL", "https://c.example.com", "PASSWORDS", "0"}, "at least one way"},
		"a word for passwords":   {append(base, "PASSWORDS", "yes"), "PASSWORDS"},
		"a bad proxy":            {append(base, "TRUSTED_PROXIES", "nginx"), "TRUSTED_PROXIES"},
	} {
		if _, err := load(env(c.env...)); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The commands an owner types next to a running server.
func TestLoginCommands(t *testing.T) {
	data := t.TempDir()
	t.Setenv("BURROW_CONNECT_DATA", data)
	t.Setenv("BURROW_CONNECT_URL", "https://connect.example.com/")
	var out strings.Builder
	if err := invite(&out); err == nil {
		t.Fatal("no server ever ran here")
	}
	set, err := load(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	s, err := broker.New(set.Config)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := invite(&out); err != nil || !strings.Contains(out.String(), "Nobody has a login here yet") || !strings.Contains(out.String(), "  https://connect.example.com/setup#") {
		t.Fatal(err, out.String())
	}
	if err := resetPassword(&out, "ann"); err == nil || !strings.Contains(err.Error(), `"ann"`) {
		t.Fatal(err)
	}
	t.Setenv("BURROW_CONNECT_PASSWORDS", "0")
	t.Setenv("BURROW_CONNECT_DEV", "1")
	t.Setenv("BURROW_CONNECT_URL", "")
	if err := invite(&out); err == nil || !strings.Contains(err.Error(), "BURROW_CONNECT_PASSWORDS=1") {
		t.Fatal(err)
	}
}
