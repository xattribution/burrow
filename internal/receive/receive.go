// Package receive is what a device that receives files and the program that sends them
// agree on: the code, and the requests (receive.go in the main package answers them,
// internal/send makes them).
//
// A code is a 112-bit secret and the address of the server that knows the way to the
// device. Two things follow from the secret: a handle, which is all that server ever
// learns, and a key, which both ends prove to each other, so nothing between can read
// along or change anything. The secret itself is made from a public key whose private
// half never leaves the device. With it the device signs each session, so not even
// someone else who was given the same code can receive in its place.
//
// Requests go to https://server/send/<handle>/: "hello" opens a session and "x" carries
// one sealed request (internal/channel). Inside:
//
//	POST beat   BeatIn, BeatOut     every two seconds: how far the sender is; may it go on
//	POST check  CheckIn, CheckOut   which files are there already
//	POST open   CheckIn, OpenOut    files larger than one unit: which units are missing
//	POST prove  ProveIn, OpenOut    units that came before the file was touched: are they still right
//	POST dirs   DirsIn, DirsOut     folders with nothing in them
//	PUT  put    ?f=<id>&k=<file's key>&n=<first unit>, then units one after another, each after its SHA-256
//	POST pack   small files one after another, each after its PackHead; PackOut
//	POST punch  PunchIn, PunchOut   a direct connection through both routers
//
// All but punch take ?t=<transfer>, and what writes only works once a beat has said who
// that is. A file is known by its path, size and time and by a key only its sender knows,
// so a sender that starts over goes on where it stopped, and two files of the same name
// never get in each other's way. A sender that lost its keys, or goes on from another
// computer or browser, shows with a Proof that it has the file, and is told the key.
package receive

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"
)

const (
	Unit     = 2 << 20 // a file is sent and recorded in pieces of this size
	MaxBody  = 64 << 20
	MaxCheck = 1000 // files in one check

	SecretLen = 14
	Prefix    = "BS"
	Path      = "/send" // of the page behind a link; requests are below it
)

// File is one file as the sender knows it: its path below what was picked, with /.
type File struct {
	Path  string `json:"p"`
	Size  int64  `json:"s"`
	Mtime int64  `json:"m"` // milliseconds
	Key   string `json:"k"` // stands for the sender's computer and the file's place on it
	// State changes whenever the system says the file was touched, also when its time was put
	// back. Only for files larger than one unit, and "" where it can't be told.
	State string `json:"v,omitempty"`
	Proof string `json:"x,omitempty"` // see Same
}

const sameEnd = 64 << 10

// Same is a file's Proof: a SHA-256 over the start and the end of what is in it, which
// only someone who has the file can tell.
func Same(handle string, r io.ReaderAt, size int64) (string, error) {
	h := sha256.New()
	_, _ = io.WriteString(h, "burrow-v1 receive same\n"+handle+"\n")
	head := min(size, sameEnd)
	tail := max(head, size-sameEnd)
	for _, p := range [][2]int64{{0, head}, {tail, size - tail}} {
		if n, err := io.Copy(h, io.NewSectionReader(r, p[0], p[1])); err != nil {
			return "", err
		} else if n != p[1] {
			return "", io.ErrUnexpectedEOF
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Units is how many pieces a file has.
func (f File) Units() int64 { return (f.Size + Unit - 1) / Unit }

// States of a transfer, as the sender says it in a beat.
const (
	Looking = "looking"
	Sending = "sending"
	Done    = "done"
	Stopped = "stopped" // the sender gave up
)

type BeatIn struct {
	Who       string `json:"who"` // the name the sender typed
	State     string `json:"state"`
	Files     int    `json:"files"`
	Bytes     int64  `json:"bytes"`
	FilesDone int    `json:"files_done"`
	BytesDone int64  `json:"bytes_done"`
	Failed    int    `json:"failed"`
	Speed     int64  `json:"speed"` // bytes a second, lately
}

type BeatOut struct {
	Paused bool `json:"paused,omitempty"` // by the person who receives
}

type CheckIn struct {
	Files []File `json:"files"`
}

// Status says how far a file is. Err means that it can't be taken at all.
type Status struct {
	Done bool   `json:"done,omitempty"`
	Got  int64  `json:"got,omitempty"`
	Err  string `json:"err,omitempty"`
	Key  string `json:"k,omitempty"` // the one it has here, in answer to a Proof
	// Again: someone else is sending it, or was until seconds ago. Ask once more.
	Again bool `json:"again,omitempty"`
}

type CheckOut struct {
	Files []Status `json:"files"`
}

type DirsIn struct {
	Dirs []string `json:"dirs"` // like the path of a file; MaxCheck at most
}

type DirsOut struct {
	Errs map[string]string `json:"errs,omitempty"`
}

type OpenOut struct {
	Files []Opened `json:"files"`
}

type Opened struct {
	Status
	ID   int64      `json:"id"`
	Have [][2]int64 `json:"have"` // units that are there, as [from, to)
	// Unsure came while the file had another State. They count once the sender has proved
	// that it would send the same again.
	Unsure [][2]int64 `json:"unsure,omitempty"`
}

// ProveIn has the SHA-256 of the units from From on, as they are now. The answer is one
// Opened: Have among those units, and Done.
type ProveIn struct {
	ID   int64    `json:"id"`
	Key  string   `json:"k"`
	From int64    `json:"from"`
	Sums [][]byte `json:"sums"`
}

type PutOut struct {
	Done bool `json:"done"`
}

type PackHead struct {
	File
	Sum string `json:"h"` // SHA-256, in hex
}

// Skip in place of the sum says that the file couldn't be read after all; its size in
// anything follows, because the length of the request was already promised.
const Skip = "0000000000000000000000000000000000000000000000000000000000000000"

// PackOut answers each file of a pack, in order. Again: another request is still
// writing this file; ask later.
type PackOut struct {
	Files []PackResult `json:"files"`
}

type PackResult struct {
	Err   string `json:"err,omitempty"`
	Again bool   `json:"again,omitempty"`
}

// PunchIn is where the sender's socket is seen; both send to each other's addresses at
// once, so that each router takes the other's packets for answers.
type PunchIn struct {
	Token string   `json:"token"` // 16 bytes in hex, in each of those packets
	Addrs []string `json:"addrs"`
}

type PunchOut struct {
	Addrs []string `json:"addrs"`
	Pin   string   `json:"pin"` // SHA-256 of the certificate that answers there
}

// Info is what the sender is told once both ends know each other.
type Info struct {
	Name   string   `json:"name"`
	Note   string   `json:"note"`
	Left   int64    `json:"left"` // bytes the code still takes, -1 for no limit
	Ends   int64    `json:"ends"`
	Direct []string `json:"direct,omitempty"` // https addresses of the device itself
	Pins   []string `json:"pins,omitempty"`   // of its certificate there
	Stun   []string `json:"stun,omitempty"`   // who can tell a socket its public address; none: no punching

	Public []byte `json:"public"` // the key the code was made from
	Proof  []byte `json:"proof"`  // it signs the handshake: see Prove
}

// StateHeader says why a code doesn't work any more: expired, revoked, missing.
const StateHeader = "X-Burrow-Code-State"

// RelayHeader is on every answer that came through a Connect server.
const RelayHeader = "X-Burrow-Relay"

// SessionHeader is how a Connect server asks the device whether it knows a session,
// before it passes the rest of a request on. HelloMax is more than any hello has.
const (
	SessionHeader = "X-Burrow-Session"
	HelloMax      = 4 << 10
)

// Code is what one person gives another.
type Code struct {
	Secret []byte
	Server string // https://connect.example.com, or "" if the code names none
}

// ErrCode is what people see for anything that isn't a whole code.
var ErrCode = errors.New("that isn't a code for sending files. Copy the whole code or link again")

// Crockford's alphabet: no I, L, O or U. Typing i, l or o is read as 1, 1 and 0.
var crockford = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

// NewKey makes a code's secret, and the private key that stays on the device.
func NewKey() (secret []byte, private ed25519.PrivateKey) {
	pub, private, _ := ed25519.GenerateKey(rand.Reader)
	return secretOf(pub), private
}

func NewSecret() []byte { s, _ := NewKey(); return s }

func secretOf(pub []byte) []byte {
	s := sha256.Sum256(append([]byte("burrow-v1 receive secret"), pub...))
	return s[:SecretLen]
}

func proof(transcript []byte) []byte { return append([]byte("burrow-v1 receive proof"), transcript...) }

// Prove signs a handshake as the device the code was made on.
func (in *Info) Prove(private ed25519.PrivateKey, transcript []byte) {
	in.Public, in.Proof = private.Public().(ed25519.PublicKey), ed25519.Sign(private, proof(transcript))
}

// Proved reports whether the device c was made on signed this handshake.
func (in Info) Proved(c Code, transcript []byte) bool {
	return len(in.Public) == ed25519.PublicKeySize && bytes.Equal(secretOf(in.Public), c.Secret) && ed25519.Verify(in.Public, proof(transcript), in.Proof)
}

func check(secret []byte) byte {
	s := sha256.Sum256(append([]byte("burrow-v1 receive check"), secret...))
	return s[0]
}

func (c Code) bare() string {
	s := crockford.EncodeToString(append(append([]byte{}, c.Secret...), check(c.Secret)))
	out := Prefix
	for i := 0; i < len(s); i += 4 {
		out += "-" + s[i:i+4]
	}
	return out
}

// String is the code to type or paste. home is the server a program uses for a code
// that names none.
func (c Code) String() string { return c.For("") }

// For leaves the server out if it is home.
func (c Code) For(home string) string {
	if c.Server == "" || c.Server == home {
		return c.bare()
	}
	return c.bare() + "@" + strings.TrimPrefix(c.Server, "https://")
}

// Link opens a page that says what to do. What follows the # stays in the browser.
func (c Code) Link() string { return c.Server + Path + "#" + c.bare() }

// Handle names the code to the server on the way, which can't get the code from it.
func (c Code) Handle() string {
	s := sha256.Sum256(append([]byte("burrow-v1 receive handle"), c.Secret...))
	return hex.EncodeToString(s[:16])
}

// ID is the handle as the channel's handshake has it.
func (c Code) ID() []byte { b, _ := hex.DecodeString(c.Handle()); return b }

// Key is what both ends prove to each other.
func (c Code) Key() []byte {
	s := sha256.Sum256(append([]byte("burrow-v1 receive key"), c.Secret...))
	return s[:]
}

// PageKey is what the page in a browser shows instead of the key: that it has the
// whole code. The page has only HTTPS around it, so the code itself is never sent.
func (c Code) PageKey() string {
	s := sha256.Sum256(append([]byte("burrow-v1 receive page"), c.Secret...))
	return base64.RawURLEncoding.EncodeToString(s[:])
}

var (
	inLink = regexp.MustCompile(`(https?://[^\s"'<>/#]+)` + Path + `/?#(\S+)`)
	inText = regexp.MustCompile(`(?i)\bBS((?:[ -]*[0-9A-Z]){24})(?:@(https?://[^\s"'<>/]+|[^\s"'<>/]+))?`)
)

// ParseCode finds the code in what someone pasted: a code, a link, or either of them
// in the middle of a message.
func ParseCode(s string) (Code, error) {
	server := ""
	if m := inLink.FindStringSubmatch(s); m != nil {
		server, s = m[1], m[2]
	}
	m := inText.FindStringSubmatch(s)
	if m == nil {
		return Code{}, ErrCode
	}
	if server == "" && m[2] != "" {
		if server = m[2]; !strings.Contains(server, "://") {
			server = "https://" + strings.TrimRight(server, ".,;:!?)")
		}
	}
	b, err := crockford.DecodeString(strings.Map(func(r rune) rune {
		switch r {
		case '-', ' ':
			return -1
		case 'I', 'L':
			return '1'
		case 'O':
			return '0'
		}
		return r
	}, strings.ToUpper(m[1])))
	if err != nil || len(b) != SecretLen+1 || check(b[:SecretLen]) != b[SecretLen] {
		return Code{}, ErrCode
	}
	if server != "" {
		u, err := url.Parse(server)
		if err != nil || u.Host == "" || u.User != nil || u.Scheme == "http" && !loopback(u.Hostname()) {
			return Code{}, ErrCode
		}
		server = u.Scheme + "://" + strings.ToLower(u.Host)
	}
	return Code{Secret: b[:SecretLen], Server: server}, nil
}

// InName is the code in a program's file name, if it has one. The page behind a link
// names what people download like "Netspline Send BS-…@connect.example.com.exe", and the
// browser may add " (1)". A port follows a +, because a file name can't have a colon.
func InName(exe string) (Code, bool) {
	i := strings.Index(exe, Prefix+"-")
	if i < 0 {
		return Code{}, false
	}
	n := strings.TrimSuffix(exe[i:], ".exe")
	n, _, _ = strings.Cut(n, " ")
	n, _, _ = strings.Cut(n, "(")
	c, err := ParseCode(strings.ReplaceAll(n, "+", ":"))
	return c, err == nil
}

func loopback(h string) bool { return h == "localhost" || h == "127.0.0.1" || h == "::1" }
