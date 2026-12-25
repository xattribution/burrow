package broker

import (
	"encoding/binary"
	"net/netip"
	"testing"
)

func TestSTUNAnswer(t *testing.T) {
	q := binary.BigEndian.AppendUint32([]byte{0, 1, 0, 0}, stunMagic)
	q = append(q, "abcdefghijkl"...)
	a := stunAnswer(q, netip.MustParseAddrPort("192.0.2.1:32853"))
	// the example of RFC 5769, 2.2: a213 for the port and e112a643 for the address
	if len(a) != 32 || string(a[8:20]) != "abcdefghijkl" || string(a[24:32]) != "\x00\x01\xa1\x47\xe1\x12\xa6\x43" {
		t.Fatalf("%x", a)
	}
	if a := stunAnswer(q, netip.MustParseAddrPort("[2001:db8::1]:9")); len(a) != 44 || a[25] != 2 {
		t.Fatalf("%x", a)
	}
	for _, bad := range [][]byte{nil, q[:19], append(append([]byte{}, q...), 0), a} {
		if stunAnswer(bad, netip.MustParseAddrPort("192.0.2.1:1")) != nil {
			t.Errorf("answered %x", bad)
		}
	}
}
