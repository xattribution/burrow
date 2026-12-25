package broker

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
)

// ServeSTUN tells whoever asks which address their packet came from (RFC 8489, binding
// requests only), until ctx ends. Two devices need that to reach each other directly
// through their routers. An answer is hardly larger than the question, so it is no use
// to someone who fakes the sender's address.
func (s *Server) ServeSTUN(ctx context.Context, c net.PacketConn) error {
	return ServeSTUN(ctx, c, nil)
}

// ServeSTUN is the same without a server; asked hears of each address that got an answer.
func ServeSTUN(ctx context.Context, c net.PacketConn, asked func(netip.Addr)) error {
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	b := make([]byte, 1500)
	for {
		n, from, err := c.ReadFrom(b)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if n == 0 && errors.Is(err, net.ErrClosed) {
				return err
			}
			continue
		}
		if u, ok := from.(*net.UDPAddr); ok {
			if out := stunAnswer(b[:n], u.AddrPort()); out != nil {
				_, _ = c.WriteTo(out, from)
				if asked != nil {
					asked(u.AddrPort().Addr().Unmap())
				}
			}
		}
	}
}

const stunMagic = 0x2112A442

func stunAnswer(q []byte, from netip.AddrPort) []byte {
	if len(q) < 20 || binary.BigEndian.Uint16(q) != 1 || binary.BigEndian.Uint32(q[4:]) != stunMagic || int(binary.BigEndian.Uint16(q[2:])) != len(q)-20 {
		return nil
	}
	ip, family := from.Addr().Unmap().AsSlice(), byte(1)
	if len(ip) == 16 {
		family = 2
	}
	for i := range ip {
		ip[i] ^= q[4+i]
	}
	out := binary.BigEndian.AppendUint16([]byte{1, 1}, uint16(8+len(ip)))
	out = append(out, q[4:20]...)
	out = binary.BigEndian.AppendUint16(out, 0x0020) // XOR-MAPPED-ADDRESS
	out = binary.BigEndian.AppendUint16(out, uint16(4+len(ip)))
	out = append(out, 0, family)
	out = binary.BigEndian.AppendUint16(out, from.Port()^(stunMagic>>16))
	return append(out, ip...)
}
