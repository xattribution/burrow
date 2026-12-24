package ws

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestAccept(t *testing.T) { // the example in RFC 6455, section 1.3
	if a := Accept("dGhlIHNhbXBsZSBub25jZQ=="); a != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatal(a)
	}
}

func pair(t *testing.T) (client, server *Conn) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	a, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	b, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close(); b.Close() })
	return New(a, true), New(b, false)
}

func TestBothWays(t *testing.T) {
	client, server := pair(t)
	for _, d := range [][2]*Conn{{client, server}, {server, client}} {
		var all []byte
		sizes := []int{0, 1, 3, 125, 126, 127, 65535, 65536, 65537, 1<<20 + 5}
		for _, n := range sizes {
			b := make([]byte, n)
			_, _ = rand.Read(b)
			all = append(all, b...)
		}
		go func() {
			rest := bytes.Clone(all)
			for _, n := range sizes {
				own := bytes.Clone(rest[:n])
				if _, err := d[0].Write(own); err != nil || !bytes.Equal(own, rest[:n]) { // a Writer leaves p alone
					t.Error("write:", err)
				}
				rest = rest[n:]
			}
		}()
		got := make([]byte, 0, len(all))
		for i := 1; len(got) < len(all); i = i%5000 + 7 { // reads that end anywhere in the mask
			b := make([]byte, i)
			n, err := d[1].Read(b)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, b[:n]...)
		}
		if !bytes.Equal(got, all) {
			t.Fatal("came out differently")
		}
	}
	client.Close()
	if _, err := server.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal("after a close:", err)
	}
	if _, err := client.Write([]byte("x")); err == nil {
		t.Fatal("wrote after closing")
	}
}

func TestControlFrames(t *testing.T) {
	client, srv := pair(t)
	// a message in two pieces with a ping between them, unmasked as from a server
	go func() {
		_, _ = srv.Conn.Write([]byte{0x02, 3, 'a', 'b', 'c', 0x89, 2, 'h', 'i', 0x80, 0, 0x82, 0, 0x82, 1, 'd'})
	}()
	b := make([]byte, 4)
	if _, err := io.ReadFull(client, b); err != nil || string(b) != "abcd" {
		t.Fatal(string(b), err)
	}
	_ = srv.Conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	f := make([]byte, 8)
	if _, err := io.ReadFull(srv.Conn, f); err != nil || f[0] != 0x8a || f[1] != 0x82 || f[6]^f[2] != 'h' || f[7]^f[3] != 'i' {
		t.Fatalf("no pong: %x %v", f, err)
	}
}

func TestRefusesBadFrames(t *testing.T) {
	for name, f := range map[string][]byte{
		"a masked frame from a server": {0x82, 0x81, 1, 2, 3, 4, 5},
		"text":                         {0x81, 1, 'a'},
		"a reserved bit":               {0xc2, 1, 'a'},
		"an unknown kind":              {0x83, 1, 'a'},
		"a piece of nothing":           {0x80, 1, 'a'},
		"a new message in another":     {0x02, 1, 'a', 0x82, 1, 'b'},
		"a ping in pieces":             {0x09, 0},
		"a ping that is too long":      {0x89, 126, 0, 126},
		"a length written too long":    {0x82, 126, 0, 5},
		"the same with eight bytes":    {0x82, 127, 0, 0, 0, 0, 0, 0, 0xff, 0xff},
		"a length below zero":          {0x82, 127, 0x80, 0, 0, 0, 0, 0, 0, 0},
		"half a close code":            {0x88, 1, 3},
	} {
		client, srv := pair(t)
		_, _ = srv.Conn.Write(f)
		if _, err := io.Copy(io.Discard, client); !errors.Is(err, errFrame) {
			t.Error(name, "got", err)
		}
	}
	client, srv := pair(t)
	_, _ = client.Conn.Write([]byte{0x82, 1, 'a'})
	if _, err := srv.Read(make([]byte, 1)); !errors.Is(err, errFrame) {
		t.Error("an unmasked frame from a client:", err)
	}
}

// Close must not wait for someone who stopped reading.
func TestCloseWhileStuck(t *testing.T) {
	client, _ := pair(t)
	go func() { _, _ = client.Write(make([]byte, 64<<20)) }()
	time.Sleep(200 * time.Millisecond)
	began := time.Now()
	client.Close()
	if d := time.Since(began); d > 2*time.Second {
		t.Fatal("took", d)
	}
}

func BenchmarkMaskedWrite(b *testing.B) {
	a, z := net.Pipe()
	go func() { _, _ = io.Copy(io.Discard, z) }()
	c, p := New(a, true), make([]byte, 64<<10)
	b.SetBytes(int64(len(p)))
	for b.Loop() {
		_, _ = c.Write(p)
	}
}
