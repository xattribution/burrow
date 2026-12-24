// Package receive is what a Burrow that receives files and the program that sends them
// agree on: the code, and the requests (receive.go in the main package answers them,
// internal/send makes them).
//
// The code is the link itself, https://server/s/<id>#<key>. What follows the # stays
// with whoever has the link: it is the key both ends prove to each other, so the
// program knows it reached the right server and nothing between them can read along.
//
//	POST check  CheckIn, CheckOut   which files are there already
//	POST open   File, OpenOut       a file larger than one unit: which units are missing
//	PUT  put    ?f=<id>&n=<first unit>, then units one after another, each after its SHA-256
//	POST pack   small files one after another, each after its PackHead; PackOut
//
// A file is known by its path, size and time, so a sender that starts over goes on
// where it stopped without keeping anything itself.
package receive

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"regexp"
	"strings"
)

const (
	Unit     = 4 << 20 // a file is sent and recorded in pieces of this size
	MaxBody  = 64 << 20
	MaxCheck = 1000 // files in one check
)

// File is one file as the sender knows it: its path below what was picked, with /.
type File struct {
	Path  string `json:"p"`
	Size  int64  `json:"s"`
	Mtime int64  `json:"m"` // milliseconds
}

// Units is how many pieces a file has.
func (f File) Units() int64 { return (f.Size + Unit - 1) / Unit }

type CheckIn struct {
	Files []File `json:"files"`
}

// Status says how far a file is. Err means that it can't be taken at all.
type Status struct {
	Done bool   `json:"done,omitempty"`
	Got  int64  `json:"got,omitempty"`
	Err  string `json:"err,omitempty"`
}

type CheckOut struct {
	Files []Status `json:"files"`
}

type OpenOut struct {
	Status
	ID   int64      `json:"id"`
	Have [][2]int64 `json:"have"` // units that are there, as [from, to)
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

// Info is what the sender is told once both ends know each other.
type Info struct {
	Name string `json:"name"`
	Note string `json:"note"`
	Left int64  `json:"left"` // bytes the link still takes, -1 for no limit
	Ends int64  `json:"ends"`
}

// LinkHeader tells the program why a link doesn't work; people read the page.
const LinkHeader = "X-Burrow-Link"

// Code is a link taken apart.
type Code struct {
	Base string // https://server/s/<id>
	ID   string
	Key  []byte
}

var (
	ErrCode = errors.New("that isn't a code for sending files; copy the whole link again")
	link    = regexp.MustCompile(`https://[^\s"'<>]+/s/[A-Za-z0-9_-]+#[A-Za-z0-9_-]{43}`)
)

// ParseCode finds the code in what someone pasted.
func ParseCode(s string) (Code, error) {
	u, err := url.Parse(link.FindString(s))
	if err != nil || u.Host == "" {
		return Code{}, ErrCode
	}
	key, err := base64.RawURLEncoding.DecodeString(u.Fragment)
	if err != nil || len(key) != 32 {
		return Code{}, ErrCode
	}
	u.Fragment, u.User = "", nil
	return Code{Base: u.String(), ID: u.Path[strings.LastIndex(u.Path, "/")+1:], Key: key}, nil
}

// Fragment is a key as it stands after the # of a link.
func Fragment(key []byte) string { return base64.RawURLEncoding.EncodeToString(key) }

// SessionID names a link in the channel's handshake.
func SessionID(share string) []byte {
	s := sha256.Sum256([]byte("burrow-v1 receive id" + share))
	return s[:16]
}

// PageKey is what the page in a browser shows instead of the key: that it has the
// whole link. The page has only HTTPS around it, so the key itself is never sent.
func PageKey(key []byte) string {
	s := sha256.Sum256(append([]byte("burrow-v1 receive page"), key...))
	return base64.RawURLEncoding.EncodeToString(s[:])
}
