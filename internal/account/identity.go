// Package account is the trust layer of a Burrow account: device identities, the
// signed device list (the roster), and how a new device joins it.
//
// The Connect server stores all of this and can forge none of it. It signs people
// in and passes messages along, but which devices belong to an account is decided
// by signatures only the devices can make, and every device checks them itself.
// docs/CONNECT.md has the whole picture.
package account

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"filippo.io/edwards25519"
)

const (
	SeedLen = 32
	KeyLen  = 32
	IDLen   = 16 // bytes; ids are written as 32 hex digits
	NonceN  = 32
)

var (
	ErrKey  = errors.New("that isn't a valid device key")
	ErrOpen = errors.New("couldn't decrypt: wrong key or damaged data")
	ErrCode = errors.New("that code isn't complete or has a typo")
)

// Public is the public half of an identity. Its id is a hash of the keys, so an id
// can't be pointed at different keys.
type Public struct {
	Sign []byte `json:"sign"` // Ed25519
	KEM  []byte `json:"kem"`  // ML-KEM-768 encapsulation key
	X    []byte `json:"x"`    // X25519
}

// Identity is a device (or an invite, or a recovery code): one 32-byte seed from
// which every key is derived.
type Identity struct {
	Public
	seed []byte
	sign ed25519.PrivateKey
	kem  *mlkem.DecapsulationKey768
	x    *ecdh.PrivateKey
}

func derive(secret, salt []byte, label string, n int) []byte {
	k, err := hkdf.Key(sha256.New, secret, salt, "burrow-account-v1 "+label, n)
	if err != nil {
		panic(err)
	}
	return k
}

func Random(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func NewIdentity() *Identity {
	id, err := IdentityFromSeed(Random(SeedLen))
	if err != nil {
		panic(err)
	}
	return id
}

func IdentityFromSeed(seed []byte) (*Identity, error) {
	if len(seed) != SeedLen {
		return nil, ErrKey
	}
	i := &Identity{seed: append([]byte{}, seed...)}
	i.sign = ed25519.NewKeyFromSeed(derive(seed, nil, "sign", ed25519.SeedSize))
	var err error
	if i.kem, err = mlkem.NewDecapsulationKey768(derive(seed, nil, "kem", mlkem.SeedSize)); err != nil {
		return nil, err
	}
	if i.x, err = ecdh.X25519().NewPrivateKey(derive(seed, nil, "x25519", 32)); err != nil {
		return nil, err
	}
	i.Public = Public{Sign: i.sign.Public().(ed25519.PublicKey), KEM: i.kem.EncapsulationKey().Bytes(), X: i.x.PublicKey().Bytes()}
	return i, nil
}

// Seed is the secret everything derives from. Store it like a private key.
func (i *Identity) Seed() []byte { return append([]byte{}, i.seed...) }

func (i *Identity) SignMsg(label string, msg []byte) []byte {
	return ed25519.Sign(i.sign, signed(label, msg))
}

// signed separates signatures by purpose, so one made for one thing can't be used for another.
func signed(label string, msg []byte) []byte {
	return append([]byte("burrow-account-v1 "+label+"\x00"), msg...)
}

// Valid refuses keys no honest device has. Libraries disagree about odd ones (points of
// small order, points written two ways), and a key one device takes and another doesn't
// would split the account.
func (p Public) Valid() error {
	if len(p.Sign) != ed25519.PublicKeySize || len(p.KEM) != mlkem.EncapsulationKeySize768 || len(p.X) != 32 {
		return ErrKey
	}
	if _, err := mlkem.NewEncapsulationKey768(p.KEM); err != nil {
		return ErrKey
	}
	if xp, err := ecdh.X25519().NewPublicKey(p.X); err != nil {
		return ErrKey
	} else if _, err := anyX().ECDH(xp); err != nil { // gives the same secret with everyone
		return ErrKey
	}
	if !primePoint(p.Sign) {
		return ErrKey
	}
	return nil
}

var anyX = sync.OnceValue(func() *ecdh.PrivateKey {
	k, err := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		panic(err)
	}
	return k
})

// lessOne is the order of the curve's main group, minus one.
var lessOne = sync.OnceValue(func() *edwards25519.Scalar {
	one, err := edwards25519.NewScalar().SetCanonicalBytes(append([]byte{1}, make([]byte, 31)...))
	if err != nil {
		panic(err)
	}
	return edwards25519.NewScalar().Negate(one)
})

// primePoint reports whether b is the one spelling of a point of the main group, other
// than the neutral one. Every honest public key and signature half is.
func primePoint(b []byte) bool {
	p, err := new(edwards25519.Point).SetBytes(b)
	if err != nil || !bytes.Equal(p.Bytes(), b) || p.Equal(edwards25519.NewIdentityPoint()) == 1 {
		return false
	}
	q := new(edwards25519.Point).VarTimeDoubleScalarBaseMult(lessOne(), p, edwards25519.NewScalar())
	return q.Add(q, p).Equal(edwards25519.NewIdentityPoint()) == 1
}

func (p Public) bytes() []byte {
	return append(append(append([]byte{}, p.Sign...), p.KEM...), p.X...)
}

// ID names the holder of these keys.
func (p Public) ID() string {
	h := sha256.Sum256(append([]byte("burrow-account-v1 id\x00"), p.bytes()...))
	return hex.EncodeToString(h[:IDLen])
}

func (p Public) Verify(label string, msg, sig []byte) bool {
	return len(p.Sign) == ed25519.PublicKeySize && len(sig) == ed25519.SignatureSize && primePoint(p.Sign) && primePoint(sig[:32]) && ed25519.Verify(p.Sign, signed(label, msg), sig)
}

// ---- encryption to an identity, and under a shared key ----

func gcm(key []byte) cipher.AEAD {
	b, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	g, err := cipher.NewGCM(b)
	if err != nil {
		panic(err)
	}
	return g
}

// SealTo encrypts to p with ML-KEM-768 and X25519 together, so both would have to be
// broken: ct | ephemeral X25519 | AES-256-GCM. context is authenticated, not sent.
func (p Public) SealTo(plain, context []byte) ([]byte, error) {
	ek, err := mlkem.NewEncapsulationKey768(p.KEM)
	if err != nil {
		return nil, ErrKey
	}
	xp, err := ecdh.X25519().NewPublicKey(p.X)
	if err != nil {
		return nil, ErrKey
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	s2, err := eph.ECDH(xp)
	if err != nil {
		return nil, ErrKey
	}
	s1, ct := ek.Encapsulate()
	head := append(ct, eph.PublicKey().Bytes()...)
	key := sealKey(s1, s2, head, p)
	return gcm(key).Seal(head, make([]byte, 12), plain, context), nil
}

func sealKey(s1, s2, head []byte, p Public) []byte {
	t := sha256.Sum256(append(append([]byte{}, head...), p.bytes()...))
	return derive(append(append([]byte{}, s1...), s2...), t[:], "seal", KeyLen)
}

func (i *Identity) Open(sealed, context []byte) ([]byte, error) {
	const h = mlkem.CiphertextSize768 + 32
	if len(sealed) < h+16 {
		return nil, ErrOpen
	}
	s1, err := i.kem.Decapsulate(sealed[:mlkem.CiphertextSize768])
	if err != nil {
		return nil, ErrOpen
	}
	xp, err := ecdh.X25519().NewPublicKey(sealed[mlkem.CiphertextSize768:h])
	if err != nil {
		return nil, ErrOpen
	}
	s2, err := i.x.ECDH(xp)
	if err != nil {
		return nil, ErrOpen
	}
	p, err := gcm(sealKey(s1, s2, sealed[:h], i.Public)).Open(nil, make([]byte, 12), sealed[h:], context)
	if err != nil {
		return nil, ErrOpen
	}
	return p, nil
}

// SealWith encrypts under the account key with a random 32-byte salt that picks a
// fresh key each time: salt | AES-256-GCM.
func SealWith(key, plain []byte, label string) []byte {
	salt := Random(32)
	return gcm(derive(key, salt, "with "+label, KeyLen)).Seal(salt, make([]byte, 12), plain, nil)
}

func OpenWith(key, sealed []byte, label string) ([]byte, error) {
	if len(sealed) < 48 {
		return nil, ErrOpen
	}
	p, err := gcm(derive(key, sealed[:32], "with "+label, KeyLen)).Open(nil, make([]byte, 12), sealed[32:], nil)
	if err != nil {
		return nil, ErrOpen
	}
	return p, nil
}

func SealJSON(key []byte, v any, label string) []byte {
	b, _ := json.Marshal(v)
	return SealWith(key, b, label)
}

func OpenJSON(key, sealed []byte, label string, v any) error {
	b, err := OpenWith(key, sealed, label)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// ---- codes people carry: recovery codes and join codes ----

// Crockford's alphabet: no I, L, O or U. Typing i, l or o is read as 1, 1 and 0.
var crockford = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

// EncodeCode writes a seed as groups of five with a checksum, e.g. "BR-4K2P9-...".
// prefix says what it is: BR recovery code, BJ join code.
func EncodeCode(prefix string, seed []byte) string {
	sum := sha256.Sum256(append([]byte("burrow-account-v1 code "+prefix), seed...))
	s := crockford.EncodeToString(append(append([]byte{}, seed...), sum[:2]...))
	var b strings.Builder
	b.WriteString(prefix)
	for i := 0; i < len(s); i += 5 {
		b.WriteByte('-')
		b.WriteString(s[i:min(i+5, len(s))])
	}
	return b.String()
}

func DecodeCode(prefix, code string) ([]byte, error) {
	s := strings.Map(func(r rune) rune {
		switch r {
		case '-', ' ', '\n', '\r', '\t':
			return -1
		case 'I', 'L':
			return '1'
		case 'O':
			return '0'
		}
		return r
	}, strings.ToUpper(code))
	s, ok := strings.CutPrefix(s, prefix)
	if !ok {
		return nil, ErrCode
	}
	b, err := crockford.DecodeString(s)
	if err != nil || len(b) != SeedLen+2 {
		return nil, ErrCode
	}
	if !strings.EqualFold(strings.ReplaceAll(EncodeCode(prefix, b[:SeedLen]), "-", ""), prefix+s) {
		return nil, ErrCode
	}
	return b[:SeedLen], nil
}

const (
	RecoveryPrefix = "BR"
	JoinPrefix     = "BJ"
)

// ShortID is for logs.
func ShortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func validID(id string) error {
	if b, err := hex.DecodeString(id); err != nil || len(b) != IDLen || strings.ToLower(id) != id {
		return fmt.Errorf("bad id %q", ShortID(id))
	}
	return nil
}
