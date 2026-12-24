package channel

import (
	"crypto/ecdh"
	"crypto/mlkem"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"io"
	"slices"
	"time"
)

// KemPair is the client side of the key exchange KemReply answers.
type KemPair struct {
	dk *mlkem.DecapsulationKey768
	x  *ecdh.PrivateKey
}

func NewKemPair() (KemPair, error) {
	dk, err := mlkem.GenerateKey768()
	if err != nil {
		return KemPair{}, err
	}
	x, err := ecdh.X25519().GenerateKey(rand.Reader)
	return KemPair{dk, x}, err
}

func (k KemPair) Offer() []byte {
	return slices.Concat(k.dk.EncapsulationKey().Bytes(), k.x.PublicKey().Bytes())
}

func (k KemPair) Finish(ct, sx []byte) ([]byte, error) {
	s1, err := k.dk.Decapsulate(ct)
	if err != nil {
		return nil, ErrFrame
	}
	pub, err := ecdh.X25519().NewPublicKey(sx)
	if err != nil {
		return nil, ErrFrame
	}
	s2, err := k.x.ECDH(pub)
	if err != nil {
		return nil, ErrFrame
	}
	return append(s1, s2...), nil
}

// Session is one the other side opened for us with its reply to Hello.
type Session struct {
	ID, Key []byte
	Expires time.Time // by the other side's clock
	Payload []byte
	// Transcript is the hash of the whole handshake, the same at both ends and nowhere else.
	Transcript []byte
}

// Hello proves to the other side that we hold the key known there as id, and checks
// that it holds the key too. post sends the request and returns the reply; a reply
// with another code than 200 is given back as it is, with no session.
func Hello(id, key []byte, post func(body []byte) (int, []byte, error)) (*Session, int, error) {
	kp, err := NewKemPair()
	if err != nil {
		return nil, 0, err
	}
	nonce := make([]byte, NonceLen)
	_, _ = rand.Read(nonce)
	body := slices.Concat([]byte{Version}, id, nonce, kp.Offer())
	req := slices.Concat(body, Mac(Key(key, "burrow-v1 hello auth"), body))
	code, reply, err := post(req)
	if err != nil || code != 200 {
		return nil, code, err
	}
	const rh = 1 + IDLen + NonceLen + CTLen + XLen + 8
	if len(reply) < rh+TagLen {
		return nil, code, ErrFrame
	}
	ss, err := kp.Finish(reply[1+IDLen+NonceLen:1+IDLen+NonceLen+CTLen], reply[rh-8-XLen:rh-8])
	if err != nil {
		return nil, code, err
	}
	prk, th := PRK(key, ss, req, reply[:rh])
	payload, err := Open(Expand(prk, "burrow-v1 hello payload"), reply[rh:], th)
	if err != nil {
		return nil, code, err
	}
	return &Session{ID: reply[1 : 1+IDLen], Key: Expand(prk, "burrow-v1 session"),
		Expires: time.Unix(int64(binary.BigEndian.Uint64(reply[rh-8:rh])), 0), Payload: payload, Transcript: th}, code, nil
}

func head(id []byte, n uint64) []byte {
	return binary.BigEndian.AppendUint64(append([]byte{Version}, id...), n)
}

// Request writes request number n of a session to w: header as JSON, then what body
// writes. A number may be used once.
func (s *Session) Request(w io.Writer, n uint64, header any, body func(io.Writer) error) error {
	hd := head(s.ID, n)
	h, err := json.Marshal(header)
	if err != nil {
		return err
	}
	if _, err := w.Write(hd); err != nil {
		return err
	}
	sw := NewWriter(w, Expand(s.Key, "burrow-v1 c2s "+string(hd[1+IDLen:])), hd, nil)
	if err := WriteFrame(sw, h); err != nil {
		return err
	}
	if body != nil {
		if err := body(sw); err != nil {
			return err
		}
	}
	return sw.Close()
}

// RequestLen is how many bytes Request writes for a body of n bytes.
func RequestLen(header any, n int64) (int64, error) {
	h, err := json.Marshal(header)
	n += 4 + int64(len(h))
	return 1 + IDLen + 8 + n + max(1, (n+SegMax-1)/SegMax)*(4+TagLen), err
}

// Reply opens the reply to request number n: its status and headers, and its body.
func (s *Session) Reply(r io.Reader, n uint64) (int, map[string]string, io.Reader, error) {
	var ver [1]byte
	if _, err := io.ReadFull(r, ver[:]); err != nil || ver[0] != Version {
		return 0, nil, nil, ErrFrame
	}
	hd := head(s.ID, n)
	sr := NewReader(r, Expand(s.Key, "burrow-v1 s2c "+string(hd[1+IDLen:])), hd, nil)
	b, err := ReadFrame(sr)
	if err != nil {
		return 0, nil, nil, err
	}
	var h struct {
		S int               `json:"s"`
		H map[string]string `json:"h"`
	}
	err = json.Unmarshal(b, &h)
	return h.S, h.H, sr, err
}
