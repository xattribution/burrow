package main

import (
	"crypto/tls"
	"log"
	"os"
	"sync"
	"time"
)

// certFiles serves a certificate from files and picks up renewals without a restart.
type certFiles struct {
	cert, key string

	mu      sync.Mutex
	loaded  *tls.Certificate
	stamp   string
	checked time.Time
}

func (c *certFiles) load() error {
	certPEM, err := os.ReadFile(c.cert)
	if err != nil {
		return err
	}
	keyPEM, err := os.ReadFile(c.key)
	if err != nil {
		return err
	}
	if stamp := string(certPEM); stamp != c.stamp {
		k, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			return err
		}
		c.loaded, c.stamp = &k, stamp
	}
	return nil
}

func (c *certFiles) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.checked) > time.Minute {
		c.checked = time.Now()
		if err := c.load(); err != nil { // half-written, perhaps: the old one still works
			log.Printf("keeping the certificate already loaded, the new one didn't load: %v", err)
		}
	}
	return c.loaded, nil
}
