package main

// Sending a file to another Burrow through its resumable uploads: what the drive, the
// connected NAS and the copies between devices have in common. The other side counts:
// after any trouble it is asked how far the file got, and sending goes on there, also
// after a restart of either side and over another route. Both sides hash what they send
// and store, and the other one puts the file in place only when the two agree.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var (
	errUploadGone    = errors.New("the other device no longer has the part that was sent")
	errKeepsBreaking = errors.New("the connection keeps breaking off")
	errDamaged       = errors.New("the file arrived damaged; it is sent again")
)

const (
	pieceMin   = 256 << 10
	pieceFirst = 4 << 20
	pieceMax   = 16 << 20 // held in memory, and well below what proxies take
	wholeMax   = 1 << 20  // a file of this size goes in one request
)

// upMark is what the sender remembers of a file on its way: enough to go on after a
// restart without reading again what has arrived.
type upMark struct {
	ID    string `json:"id"`
	Size  int64  `json:"size"`
	Mtime int64  `json:"mtime"`
	Req   string `json:"req,omitempty"` // where it was to go and what it was to replace
	Off   int64  `json:"off"`
	State []byte `json:"state,omitempty"` // of the SHA-256 of what comes before Off
}

// upSource is the file being sent. The piece on its way is kept until the other side has
// it, so a source that is itself far away isn't asked twice.
type upSource struct {
	mark upMark
	open func(off int64) (io.Reader, error)
	keep func(upMark) // can be nil

	h      hash.Hash
	r      io.Reader
	buf, b []byte // b, a part of buf, is what follows mark.Off
}

// spoiled: a request with the piece failed. One that was refused early, as proxies do with
// what is too large, may still be reading buf, so nothing is written there any more.
func (s *upSource) spoiled() { s.buf = nil }

// next is the piece that follows, of at most n bytes.
func (s *upSource) next(n int64) ([]byte, error) {
	n = min(n, s.mark.Size-s.mark.Off)
	have := int64(len(s.b))
	if have >= n && have > 0 {
		return s.b[:n], nil
	}
	if s.r == nil {
		r, err := s.open(s.mark.Off + have)
		if err != nil {
			return nil, err
		}
		s.r = r
	}
	if int64(cap(s.buf)) < n {
		s.buf = append(make([]byte, 0, n), s.b...)
	} else {
		s.buf = append(s.buf[:0], s.b...)
	}
	s.b = s.buf[:n]
	m, err := io.ReadFull(s.r, s.b[have:])
	if err != nil {
		s.b, s.r = s.b[:have+int64(m)], nil
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			err = errCopyChanged // shorter than it was
		}
		return nil, err
	}
	if s.mark.Off+n == s.mark.Size {
		if m, err := io.ReadFull(s.r, make([]byte, 1)); m > 0 {
			return nil, errCopyChanged // longer than it was
		} else if err != io.EOF {
			s.r = nil
			return nil, err
		}
	}
	return s.b, nil
}

func (s *upSource) hashes() error {
	if s.h == nil {
		s.h = sha256.New()
		if len(s.mark.State) > 0 {
			return s.h.(encoding.BinaryUnmarshaler).UnmarshalBinary(s.mark.State)
		}
	}
	return nil
}

// arrived: the other side has the file up to off. That is within the piece, or somewhere
// else when one of the two was stopped before it could write down how far it was.
func (s *upSource) arrived(off int64) error {
	if off < 0 || off > s.mark.Size {
		return errUploadGone
	}
	if off < s.mark.Off || s.hashes() != nil {
		s.mark.Off, s.mark.State, s.h, s.r, s.b = 0, nil, sha256.New(), nil, nil
	}
	if d := off - s.mark.Off; d <= int64(len(s.b)) {
		s.h.Write(s.b[:d])
		s.b = s.b[d:]
	} else {
		r, err := s.open(s.mark.Off)
		if err != nil {
			return err
		}
		s.b, s.r = nil, r
		if _, err := io.CopyN(s.h, r, d); err != nil {
			s.h, s.r = nil, nil
			if err == io.EOF {
				err = errCopyChanged
			}
			return err
		}
	}
	s.mark.Off = off
	s.mark.State, _ = s.h.(encoding.BinaryMarshaler).MarshalBinary()
	return nil
}

func (s *upSource) save() {
	if s.keep != nil {
		s.keep(s.mark)
	}
}

func (s *upSource) forget() {
	s.mark = upMark{Size: s.mark.Size, Mtime: s.mark.Mtime}
	s.h, s.r, s.b = nil, nil, nil
	s.save()
}

func (s *upSource) sum() string { return hex.EncodeToString(s.h.Sum(nil)) }

// upWire takes requests to the other Burrow. An answer that isn't a success is an *errStatus.
type upWire interface {
	ask(ctx context.Context, method, uri string, in, out any) error
	put(ctx context.Context, uri string, body io.Reader, n int64, out any) error
	// old: the other side only takes files in three requests, as it once was.
	old() *atomic.Bool
	// again returns nil once it is worth trying again after err, which came for the
	// try'th time in a row without anything having arrived; else what to give up with.
	again(ctx context.Context, err error, try int) error
}

// askLimit is how long an answer may take. One that is lost, on a line that went silent, is
// asked for again. Only putting a file in place can take a while, on a NAS that is
// connected over there.
func askLimit(uri string) time.Duration {
	if strings.HasSuffix(uri, "/finish") {
		return 3 * time.Minute
	}
	return copyStall / 2
}

// sendWhole sends a small file in one request. over is false if it has to go the long way,
// because the other side doesn't know that request or its answer was lost.
func sendWhole(ctx context.Context, w upWire, src *upSource, to upTo) (done upDone, over bool, err error) {
	b, err := src.next(max(src.mark.Size, 1))
	if err != nil {
		return done, true, err
	}
	h := sha256.Sum256(b)
	sum := hex.EncodeToString(h[:])
	n := func(i int64) []string { return []string{strconv.FormatInt(i, 10)} }
	q := url.Values{"dir": {to.Dir}, "name": {to.Name}, "size": n(src.mark.Size), "mtime": n(src.mark.Mtime), "sha256": {sum}, "conflict": {to.Conflict}, "expect_size": n(to.ExpectSize), "expect_mtime": n(to.ExpectMtime)}
	err = w.put(ctx, "/api/uploads?"+q.Encode(), bytes.NewReader(b), int64(len(b)), &done)
	if err != nil {
		src.spoiled()
	}
	var es *errStatus
	switch {
	case err == nil && done.SHA256 == sum:
		return done, true, nil
	case err == nil, answered(err, http.StatusUnprocessableEntity):
		return done, true, errDamaged
	case answered(err, http.StatusNotFound), answered(err, http.StatusMethodNotAllowed), answered(err, http.StatusRequestEntityTooLarge):
		return done, false, err
	case errors.As(err, &es) && es.Status < 500:
		return done, true, err
	}
	werr := w.again(ctx, err, 0)
	return done, werr != nil, werr
}

type upTo struct {
	Dir, Name, Conflict     string
	ExpectSize, ExpectMtime int64 // -1 without one
}

type upDone struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Mtime  int64  `json:"mtime"`
	SHA256 string `json:"sha256"`
}

// sendUp brings src over. When it fails, src.mark is where a later call goes on, unless
// the error is errUploadGone or errDamaged, after which it is empty.
func sendUp(ctx context.Context, w upWire, src *upSource, to upTo) (done upDone, err error) {
	where := strings.Join([]string{to.Dir, to.Name, to.Conflict, strconv.FormatInt(to.ExpectSize, 10), strconv.FormatInt(to.ExpectMtime, 10)}, "\x00")
	at := func() string { return "/api/uploads/" + url.PathEscape(src.mark.ID) }
	gone := func(err error) bool {
		return answered(err, http.StatusNotFound) || answered(err, http.StatusGone)
	}
	req := map[string]any{"name": to.Name, "conflict": to.Conflict, "expect_size": to.ExpectSize, "expect_mtime": to.ExpectMtime}
	// how far did it get?
	howFar := func() error {
		var has struct {
			Offset, Size int64
			Dir          string
			Final        bool
		}
		has.Offset, has.Size = -1, src.mark.Size
		err := w.ask(ctx, "GET", at(), nil, &has)
		if gone(err) {
			return errUploadGone
		} else if err != nil {
			return err
		}
		if has.Size != src.mark.Size || src.mark.Req != where && (!has.Final || has.Dir != to.Dir) {
			_ = w.ask(ctx, "DELETE", at(), nil, nil)
			return errUploadGone
		}
		return src.arrived(has.Offset)
	}
	if src.mark.ID != "" {
		if err := howFar(); err != nil {
			if errors.Is(err, errUploadGone) {
				src.forget()
			}
			return done, err
		}
	} else {
		small := src.mark.Size <= wholeMax && !w.old().Load()
		if small {
			var over bool
			if done, over, err = sendWhole(ctx, w, src, to); over {
				return done, err
			}
		}
		start := map[string]any{"dir": to.Dir, "size": src.mark.Size, "mtime": src.mark.Mtime}
		for k, v := range req {
			start[k] = v
		}
		var up struct{ ID string }
		if aerr := w.ask(ctx, "POST", "/api/uploads", start, &up); aerr != nil {
			return done, aerr
		}
		if up.ID == "" {
			return done, errors.New("the other device gave an answer that makes no sense")
		}
		if small && (answered(err, http.StatusNotFound) || answered(err, http.StatusMethodNotAllowed)) {
			w.old().Store(true) // it knows the folder, but not that request
		}
		src.mark.ID = up.ID
		if err := src.arrived(0); err != nil {
			return done, err
		}
	}
	src.mark.Req = where
	src.save()

	size, piece, most := src.mark.Size, int64(pieceFirst), int64(pieceMax)
	for try := 0; src.mark.Off < size; {
		off := src.mark.Off
		b, err := src.next(piece)
		if err != nil {
			return done, err
		}
		began := time.Now()
		err = w.put(ctx, at()+"?offset="+strconv.FormatInt(off, 10), bytes.NewReader(b), int64(len(b)), nil)
		if err == nil {
			if err := src.arrived(off + int64(len(b))); err != nil {
				return done, err
			}
			src.save()
			try = 0
			// as large as goes in a few seconds: fewer waits on a fast line, little to lose on a slow one
			switch took := time.Since(began); {
			case took < 2*time.Second && int64(len(b)) == piece:
				piece = min(piece*2, most)
			case took > 15*time.Second:
				piece = max(piece/2, pieceMin)
			}
			continue
		}
		src.spoiled()
		switch {
		case gone(err):
			src.forget()
			return done, errUploadGone
		case answered(err, http.StatusRequestEntityTooLarge) && piece > pieceMin:
			piece = max(min(piece, int64(len(b)))/2, pieceMin)
			most = piece
			continue
		case answered(err, http.StatusConflict):
			if try >= 8 {
				return done, errKeepsBreaking
			}
		default:
			if err := w.again(ctx, err, try); err != nil {
				return done, err
			}
		}
		if err := howFar(); err != nil {
			if errors.Is(err, errUploadGone) {
				src.forget()
			}
			return done, err
		}
		if try++; src.mark.Off > off {
			try = 0
			src.save()
		}
		piece = max(piece/2, pieceMin) // a proxy that waits for the whole piece passes on nothing of a broken one
	}
	if size == 0 {
		if _, err := src.next(1); err != nil {
			return done, err
		}
	}

	sum := src.sum()
	req["sha256"] = sum
	err = w.ask(ctx, "POST", at()+"/finish", req, &done)
	switch {
	case gone(err):
		src.forget()
		return done, errUploadGone
	case answered(err, http.StatusUnprocessableEntity), err == nil && done.SHA256 != "" && done.SHA256 != sum:
		src.forget()
		return done, errDamaged
	}
	return done, err
}
