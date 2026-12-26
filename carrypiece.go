package main

import (
	"context"
	"io"
	"maps"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// A file for a visitor is asked for in pieces. What a device sends waits on this server until
// the visitor takes it, up to 4 MB for each connection, and the device's own connection waits
// with it. So a piece is never more than the visitor took in a few seconds before: someone
// slow costs little, someone fast gets pieces that grow until they don't matter.
const (
	firstPiece = 512 << 10
	mostPiece  = 256 << 20
	pieceTime  = 5 * time.Second
	growsAfter = 8 << 20 // that much can go into the buffers of a connection before it says anything about the visitor
)

type piecesOf struct {
	ctx       context.Context
	p         *peer
	uri       string
	body      io.ReadCloser
	off, to   int64 // what comes next, and where the piece ends
	end, size int64
	taken     int64
	piece     int64
	began     time.Time
	mark, tag string
}

// plainRange reads "bytes=5-" as 5, -1 and "bytes=5-9" as 5, 9. Anything else isn't ok.
func plainRange(s string) (from, to int64, ok bool) {
	span, isBytes := strings.CutPrefix(s, "bytes=")
	a, b, cut := strings.Cut(span, "-")
	from, err := strconv.ParseInt(a, 10, 64)
	if !isBytes || !cut || err != nil || from < 0 || from > math.MaxInt64-firstPiece {
		return 0, -1, false
	}
	if b == "" {
		return from, -1, true
	}
	to, err = strconv.ParseInt(b, 10, 64)
	return from, min(to, math.MaxInt64-1), err == nil && to >= from
}

// getPieces is get for a visitor's request. The answer is the one to that request, also
// where the device was only asked for the first part of it.
func (p *peer) getPieces(ctx context.Context, uri string, hdr map[string]string) (*peerResp, error) {
	h := maps.Clone(hdr)
	from, to, ranged := int64(0), int64(-1), hdr["Range"] != ""
	ok := true
	if ranged {
		from, to, ok = plainRange(hdr["Range"])
	}
	if !ranged {
		delete(h, "If-Range")
	} else if !ok || hdr["If-Range"] != "" { // which part that is, or whether it's all of it, the device says first
		resp, err := p.do(ctx, http.MethodHead, uri, hdr, nil, 0)
		if err != nil {
			return nil, err
		}
		_ = resp.Body.Close()
		switch resp.Status {
		case http.StatusPartialContent:
			if from, to, _, err = spanOf(resp.Header["Content-Range"]); err != nil || from < 0 || to <= from { // of an empty file, for one
				return p.get(ctx, uri, hdr)
			}
			to--
		case http.StatusOK:
			from, to, ranged = 0, -1, false
		default: // short, with nothing of the file in it
			return p.get(ctx, uri, hdr)
		}
		delete(h, "If-Range")
	}
	last := from + firstPiece - 1
	if to >= 0 {
		last = min(last, to)
	}
	h["Range"] = "bytes=" + strconv.FormatInt(from, 10) + "-" + strconv.FormatInt(last, 10)
	resp, err := p.get(ctx, uri, h)
	if err != nil || resp.Status != http.StatusPartialContent {
		return resp, err // not changed, past the end, or all of it because it is another version
	}
	s := &piecesOf{ctx: ctx, p: p, uri: uri, body: resp.Body, piece: firstPiece, began: time.Now(), mark: resp.Header["Last-Modified"], tag: resp.Header["Etag"]}
	if s.off, s.to, s.size, err = spanOf(resp.Header["Content-Range"]); err != nil || s.off != from || s.mark == "" {
		resp.Body.Close()
		return nil, errPeerOffline
	}
	s.end = s.size
	if to >= 0 {
		s.end = min(s.end, to+1)
	}
	out := maps.Clone(resp.Header)
	out["Content-Length"] = strconv.FormatInt(s.end-from, 10)
	if ranged {
		out["Content-Range"] = "bytes " + strconv.FormatInt(from, 10) + "-" + strconv.FormatInt(s.end-1, 10) + "/" + strconv.FormatInt(s.size, 10)
	} else {
		delete(out, "Content-Range")
		resp.Status = http.StatusOK
	}
	resp.Header, resp.Body = out, s
	return resp, nil
}

func (s *piecesOf) Read(b []byte) (int, error) {
	for {
		if s.off >= s.end {
			return 0, io.EOF
		}
		if s.off >= s.to {
			if err := s.next(); err != nil {
				return 0, err
			}
		}
		n, err := s.body.Read(b)
		s.off, s.taken = s.off+int64(n), s.taken+int64(n)
		if n > 0 {
			return n, nil
		}
		if err == io.EOF && s.off < s.to {
			err = io.ErrUnexpectedEOF
		}
		if err != nil && err != io.EOF {
			return 0, err
		}
	}
}

func (s *piecesOf) next() error {
	_ = s.body.Close()
	if took := time.Since(s.began); took < pieceTime {
		if s.taken >= growsAfter {
			s.piece = min(2*s.piece, mostPiece)
		}
	} else {
		s.piece = max(s.piece/2, firstPiece/2)
	}
	s.began = time.Now()
	to := min(s.off+s.piece, s.end)
	resp, err := s.p.get(s.ctx, s.uri, map[string]string{"Range": "bytes=" + strconv.FormatInt(s.off, 10) + "-" + strconv.FormatInt(to-1, 10)})
	if err != nil {
		return err
	}
	s.body = resp.Body
	from, end, size, err := spanOf(resp.Header["Content-Range"])
	if resp.Status != http.StatusPartialContent || err != nil || from != s.off || end != to || size != s.size || resp.Header["Last-Modified"] != s.mark || resp.Header["Etag"] != s.tag {
		return errCopyChanged
	}
	s.to = to
	return nil
}

func (s *piecesOf) Close() error { return s.body.Close() }
