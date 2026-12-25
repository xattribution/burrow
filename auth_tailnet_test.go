package main

import "testing"

// Tailscale gives each machine one IPv6 address, all of them out of one /64. Someone who
// guesses passwords there mustn't lock the others out.
func TestLimitsApartInTailnet(t *testing.T) {
	for _, c := range [][3]string{
		{"fd7a:115c:a1e0::1", "fd7a:115c:a1e0::2", "apart"},
		{"2001:db8::1", "2001:db8::2", "together"},
		{"100.64.0.1", "100.64.0.2", "apart"},
	} {
		if same := limitIP(c[0]) == limitIP(c[1]); same != (c[2] == "together") {
			t.Errorf("%s and %s aren't %s", c[0], c[1], c[2])
		}
	}
}
