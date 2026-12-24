// Package send sends files and folders to a Burrow through a link for receiving files
// (internal/receive says how). It keeps nothing itself: the server knows what arrived,
// so sending the same files again goes on where the last try stopped.
package send

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"burrow/internal/channel"
	"burrow/internal/receive"
)

const (
	streams   = 8
	packFiles = 1000
	aim       = 8 * time.Second // how long one request should take
	maxUnits  = receive.MaxBody/receive.Unit - 1
	fileTries = 6 // how often one file may be refused before it is given up
)

// Phase is what the sender is doing.
type Phase int

const (
	Connecting Phase = iota
	Looking          // listing the files and asking what is there already
	Sending
	Done
	Stopped
)

// Progress is a moment of a transfer.
type Progress struct {
	Phase       Phase
	To          string // the link's name
	Note        string
	Files       int
	Bytes       int64
	FilesDone   int
	BytesDone   int64
	Before      int64         // bytes that were there from an earlier try
	Speed       float64       // bytes a second, lately
	Left        time.Duration // 0 while it can't be told
	Waiting     string        // why nothing moves right now
	Failed      []Failure
	FailedCount int
	Err         error // why it Stopped
}

const failuresKept = 200

// Sender is one transfer.
type Sender struct {
	c     *client
	paths []string

	mu     sync.Mutex
	p      Progress
	works  int // streams that have something to do
	stuck  int // those of them that wait to try again
	why    string
	sent   atomic.Int64 // bytes on their way or there
	rate   atomic.Int64 // bytes a second of one stream
	big    atomic.Int64 // units in one request at most
	stop   context.CancelCauseFunc
	marks  []mark
	jobs   chan job
	active sync.WaitGroup
}

type mark struct {
	at time.Time
	n  int64
}

func New(code receive.Code, paths []string) *Sender {
	s := &Sender{c: newClient(code, streams+2), paths: paths}
	s.big.Store(maxUnits)
	return s
}

// Progress can be asked at any time, about once a second to get a steady speed.
func (s *Sender) Progress() Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.p
	p.Failed = slices.Clone(p.Failed)
	p.BytesDone = min(s.sent.Load(), p.Bytes)
	if p.Phase != Sending {
		return p
	}
	if s.stuck > 0 && s.stuck >= s.works {
		p.Waiting = s.why
	}
	t := time.Now()
	s.marks = append(s.marks, mark{t, p.BytesDone})
	for len(s.marks) > 2 && t.Sub(s.marks[0].at) > 12*time.Second {
		s.marks = s.marks[1:]
	}
	if first := s.marks[0]; t.Sub(first.at) > time.Second {
		p.Speed = max(float64(p.BytesDone-first.n)/t.Sub(first.at).Seconds(), 0)
	}
	if p.Speed > 1 && t.Sub(s.marks[0].at) > 4*time.Second {
		p.Left = time.Duration(float64(p.Bytes-p.BytesDone) / p.Speed * float64(time.Second))
	}
	return p
}

func (s *Sender) set(f func(p *Progress)) {
	s.mu.Lock()
	f(&s.p)
	s.mu.Unlock()
}

func (s *Sender) fail(path, why string) {
	s.set(func(p *Progress) {
		p.FailedCount++
		if len(p.Failed) < failuresKept {
			p.Failed = append(p.Failed, Failure{path, why})
		}
	})
}

// Run sends everything and returns once it is there. A lost connection is waited out;
// it ends early only when ctx does or the link can't take any more.
func (s *Sender) Run(ctx context.Context) error {
	ctx, s.stop = context.WithCancelCause(ctx)
	err := s.run(ctx)
	if c := context.Cause(ctx); err != nil && c != nil {
		err = c
	}
	s.stop(nil)
	s.set(func(p *Progress) {
		p.Phase = Done
		if err != nil {
			p.Phase, p.Err = Stopped, err
		}
	})
	s.c.hc.CloseIdleConnections()
	return err
}

// keep repeats f until it works, the transfer ends, or f says it is final.
func (s *Sender) keep(ctx context.Context, f func() error) error {
	for try := 0; ; try++ {
		err := f()
		var fa *Fatal
		if err == nil || errors.As(err, &fa) || ctx.Err() != nil {
			return err
		}
		s.set(func(p *Progress) { p.Waiting = whyNot(err) })
		wait(ctx, try)
		s.set(func(p *Progress) { p.Waiting = "" })
	}
}

func wait(ctx context.Context, try int) {
	d := 200 * time.Millisecond << min(try, 6) // up to 13 seconds
	select {
	case <-time.After(d):
	case <-ctx.Done():
	}
}

func whyNot(err error) string {
	var r *refused
	var h *httpError
	switch {
	case errors.As(err, &r) && r.Msg != "":
		return "The other side says: " + r.Msg + "."
	case errors.As(err, &h):
		return fmt.Sprintf("The server isn't ready (error %d).", h.code)
	}
	return "The connection is lost."
}

func (s *Sender) run(ctx context.Context) error {
	if err := s.keep(ctx, func() error { _, err := s.c.session(ctx); return err }); err != nil {
		return err
	}
	s.set(func(p *Progress) { p.Phase, p.To, p.Note = Looking, s.c.info.Name, s.c.info.Note })
	var all []item
	if err := scan(ctx, s.paths, func(it item) {
		all = append(all, it)
		s.set(func(p *Progress) { p.Files++; p.Bytes += it.Size })
	}, func(f Failure) { s.fail(f.Path, f.Why) }); err != nil {
		return err
	}
	todo, err := s.check(ctx, all)
	if err != nil {
		return err
	}
	s.set(func(p *Progress) { p.Before, p.Phase = s.sent.Load(), Sending })

	s.jobs = make(chan job)
	for range streams {
		s.active.Add(1)
		go func() {
			defer s.active.Done()
			for j := range s.jobs {
				s.busy(1)
				if err := j.run(ctx, s); err != nil {
					s.stop(err)
				}
				s.busy(-1)
			}
		}()
	}
	err = s.feed(ctx, todo)
	close(s.jobs)
	s.active.Wait()
	if err == nil {
		err = context.Cause(ctx)
	}
	return err
}

// check asks which of the files are there already and returns the others.
func (s *Sender) check(ctx context.Context, all []item) ([]item, error) {
	var todo []item
	for part := range slices.Chunk(all, receive.MaxCheck) {
		var sts []receive.Status
		if err := s.keep(ctx, func() (err error) { sts, err = s.ask(ctx, part); return }); err != nil {
			return nil, err
		}
		for i, st := range sts {
			switch {
			case st.Err != "":
				s.lost(part[i], st.Err)
			case st.Done:
				s.sent.Add(part[i].Size)
				s.set(func(p *Progress) { p.FilesDone++ })
			default:
				todo = append(todo, part[i])
			}
		}
	}
	return todo, nil
}

func (s *Sender) ask(ctx context.Context, files []item) ([]receive.Status, error) {
	var in receive.CheckIn
	for _, it := range files {
		in.Files = append(in.Files, it.File)
	}
	var out receive.CheckOut
	err := s.c.json(ctx, "check", in, &out)
	if err == nil && len(out.Files) != len(files) {
		err = channel.ErrFrame
	}
	return out.Files, err
}

// lost gives up on a file that was counted.
func (s *Sender) lost(it item, why string) {
	s.fail(it.Path, why)
	s.set(func(p *Progress) { p.Files--; p.Bytes -= it.Size })
}

// ---- cutting the work into requests ----

type job interface {
	run(ctx context.Context, s *Sender) error
}

// room is how much one request should carry, from how fast they have been.
func (s *Sender) room() int64 {
	n := int64(aim.Seconds()) * s.rate.Load()
	return min(max(n, 2*receive.Unit), s.big.Load()*receive.Unit)
}

func (s *Sender) took(n int64, d time.Duration) {
	if n < receive.Unit/4 || d <= 0 {
		return
	}
	now := int64(float64(n) / d.Seconds())
	if old := s.rate.Load(); old > 0 {
		now = (3*old + now) / 4
	}
	s.rate.Store(now)
}

func (s *Sender) feed(ctx context.Context, todo []item) error {
	give := func(j job) error {
		select {
		case s.jobs <- j:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	var pk pack
	var size int64
	flush := func() error {
		if len(pk) == 0 {
			return nil
		}
		j := pk
		pk, size = nil, 0
		return give(j)
	}
	for _, it := range todo {
		if it.Size <= receive.Unit {
			if pk = append(pk, it); len(pk) >= packFiles || size+it.Size >= s.room() {
				if err := flush(); err != nil {
					return err
				}
				continue
			}
			size += it.Size
			continue
		}
		f := &large{item: it}
		s.busy(1)
		have, err := f.open(ctx, s)
		s.busy(-1)
		if err != nil {
			return err
		}
		if f.over.Load() {
			continue
		}
		for _, gap := range gaps(have.Have, 0, it.Units()) {
			for from := gap[0]; from < gap[1] && !f.over.Load(); {
				to := min(from+max(s.room()/receive.Unit, 1), gap[1])
				if err := give(&run{f, have.ID, from, to}); err != nil {
					return err
				}
				from = to
			}
		}
	}
	return flush()
}

// gaps is what is missing between from and to.
func gaps(have [][2]int64, from, to int64) (out [][2]int64) {
	for _, h := range have {
		if h[0] >= to {
			break
		}
		if h[0] > from {
			out = append(out, [2]int64{from, h[0]})
		}
		from = max(from, h[1])
	}
	if from < to {
		out = append(out, [2]int64{from, to})
	}
	return out
}

func (s *Sender) busy(d int) {
	s.mu.Lock()
	s.works += d
	s.mu.Unlock()
}

func (s *Sender) stall(err error, d int) {
	s.mu.Lock()
	s.stuck, s.why = s.stuck+d, whyNot(err)
	s.mu.Unlock()
}

// again decides what to do about a request that didn't work: end everything, give up
// on this file, or wait and repeat it.
func (s *Sender) again(ctx context.Context, err error, try int, refusals *int) (giveUp bool, fatal error) {
	var fa *Fatal
	var r *refused
	switch {
	case ctx.Err() != nil:
		return false, ctx.Err()
	case errors.As(err, &fa):
		return false, err
	case errors.Is(err, errSession):
		return false, nil
	case errors.Is(err, errTooBig):
		if s.big.Load() <= 1 {
			return false, &Fatal{"A proxy in front of that server doesn't let uploads of 4 MB through. Its owner can raise the limit (in nginx: client_max_body_size 100m)."}
		}
		s.big.Store(max(s.big.Load()/4, 1))
		return false, nil
	case errors.As(err, &r):
		switch r.Code {
		case 413:
			return false, &Fatal{"This link has taken as much as it may. Ask the person who sent it to raise the limit."}
		case 507:
			return false, &Fatal{"The other side is out of space. Start this again once there is room; it goes on where it stopped."}
		case 503, 409, 422:
		default:
			if *refusals++; *refusals >= fileTries {
				return true, nil
			}
		}
	}
	s.stall(err, 1)
	wait(ctx, try)
	s.stall(err, -1)
	return false, ctx.Err()
}

// ---- large files ----

type large struct {
	item
	mu   sync.Mutex
	n    int64       // bytes counted for it
	over atomic.Bool // it is there, or given up
	bad  bool
}

func (f *large) count(s *Sender, n int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.bad {
		f.n += n
		s.sent.Add(n)
	}
}

// end is called when the file is there, or can't be sent: then why says so.
func (f *large) end(s *Sender, why string) {
	if f.over.Swap(true) {
		return
	}
	if why != "" {
		f.mu.Lock()
		f.bad = true
		s.sent.Add(-f.n)
		f.mu.Unlock()
		s.lost(f.item, why)
		return
	}
	if fi, err := os.Stat(f.src); err != nil || fi.Size() != f.Size || fi.ModTime().UnixMilli() != f.Mtime {
		s.fail(f.Path, "it changed while it was being sent; send it again")
	}
	s.set(func(p *Progress) { p.FilesDone++ })
}

func (f *large) open(ctx context.Context, s *Sender) (out receive.OpenOut, err error) {
	refusals := 0
	for try := 0; ; try++ {
		out = receive.OpenOut{}
		if err = s.c.json(ctx, "open", f.File, &out); err == nil {
			break
		}
		giveUp, fatal := s.again(ctx, err, try, &refusals)
		if fatal != nil {
			return out, fatal
		}
		if giveUp {
			f.end(s, "the other side can't take it")
			return out, nil
		}
	}
	switch {
	case out.Err != "":
		f.end(s, out.Err)
	case out.Done:
		f.count(s, f.Size)
		f.end(s, "")
	default:
		f.count(s, out.Got)
	}
	return out, nil
}

// run is some units of a large file.
type run struct {
	f        *large
	id       int64
	from, to int64
}

func (r *run) size(g [2]int64) int64 { return min(g[1]*receive.Unit, r.f.Size) - g[0]*receive.Unit }

func (r *run) run(ctx context.Context, s *Sender) error {
	todo := [][2]int64{{r.from, r.to}}
	refusals, try := 0, 0
	for len(todo) > 0 && !r.f.over.Load() {
		g := [2]int64{todo[0][0], min(todo[0][1], todo[0][0]+s.big.Load())}
		done, counted, bad, err := r.put(ctx, s, g)
		switch {
		case bad != nil:
			r.f.end(s, "it can't be read, or changed while it was being sent")
			return nil
		case err == nil && done:
			r.f.end(s, "")
			return nil
		case err == nil:
			if todo[0][0] = g[1]; g[1] == todo[0][1] {
				todo = todo[1:]
			}
			try = 0
			continue
		}
		r.f.count(s, -counted)
		giveUp, fatal := s.again(ctx, err, try, &refusals)
		if fatal != nil {
			return fatal
		}
		if giveUp {
			r.f.end(s, "the other side can't write it")
			return nil
		}
		try++
		var out receive.OpenOut // some of it may have arrived
		if s.c.json(ctx, "open", r.f.File, &out) != nil {
			continue
		}
		var left [][2]int64
		for _, g := range todo {
			r.f.count(s, r.size(g))
			if !out.Done {
				for _, m := range gaps(out.Have, g[0], g[1]) {
					left = append(left, m)
					r.f.count(s, -r.size(m))
				}
			}
		}
		if out.Done {
			r.f.end(s, "")
			return nil
		}
		todo, r.id = left, out.ID
	}
	return nil
}

func (r *run) put(ctx context.Context, s *Sender, g [2]int64) (done bool, counted int64, bad, err error) {
	f, bad := os.Open(r.f.src)
	if bad != nil {
		return false, 0, bad, nil
	}
	defer f.Close()
	bp := bufs.Get().(*[]byte)
	defer bufs.Put(bp)
	began := time.Now()
	var out receive.PutOut
	err = s.c.do(ctx, "PUT", fmt.Sprintf("put?f=%d&n=%d", r.id, g[0]), r.size(g)+(g[1]-g[0])*sha256.Size, func(w io.Writer) error {
		for n := g[0]; n < g[1]; n++ {
			b := (*bp)[:r.size([2]int64{n, n + 1})]
			if k, err := f.ReadAt(b, n*receive.Unit); k < len(b) {
				bad = err
				return err
			}
			sum := sha256.Sum256(b)
			if _, err := w.Write(sum[:]); err != nil {
				return err
			}
			for len(b) > 0 {
				k, err := w.Write(b[:min(len(b), channel.SegMax)])
				if err != nil {
					return err
				}
				b = b[k:]
				counted += int64(k)
				r.f.count(s, int64(k))
			}
		}
		return nil
	}, &out)
	if err == nil {
		s.took(counted, time.Since(began))
	}
	return out.Done, counted, bad, err
}

var bufs = sync.Pool{New: func() any { b := make([]byte, receive.Unit+1); return &b }}

// ---- small files ----

type pack []item

func (pk pack) run(ctx context.Context, s *Sender) error {
	refusals, try := 0, 0
	for len(pk) > 0 {
		n, size := 0, int64(0) // a proxy may have turned out to allow less than was planned
		for n < len(pk) && (n == 0 || size+pk[n].Size <= s.big.Load()*receive.Unit) {
			size += pk[n].Size
			n++
		}
		part, rest := pk[:n], pk[n:]
		counted, skipped, out, err := part.send(ctx, s)
		var left pack
		if err == nil && len(out.Files) != len(part) {
			err = channel.ErrFrame
		}
		if err == nil {
			for i, res := range out.Files {
				switch it := part[i]; {
				case skipped[i]:
					s.lost(it, "it can't be read, or changed while it was being sent")
				case res.Again:
					s.sent.Add(-it.Size)
					left = append(left, it)
				case res.Err != "":
					s.sent.Add(-it.Size)
					s.lost(it, res.Err)
				default:
					s.set(func(p *Progress) { p.FilesDone++ })
				}
			}
			try = 0
			if len(left) > 0 {
				wait(ctx, 3)
			}
			pk = append(left, rest...)
			continue
		}
		s.sent.Add(-counted)
		giveUp, fatal := s.again(ctx, err, try, &refusals)
		if fatal != nil {
			return fatal
		}
		if giveUp {
			for _, it := range part {
				s.lost(it, "the other side can't save it")
			}
			pk, refusals = rest, 0
			continue
		}
		try++
		if sts, err := s.ask(ctx, part); err == nil { // some of it may have arrived
			for i, st := range sts {
				if st.Done {
					s.sent.Add(part[i].Size)
					s.set(func(p *Progress) { p.FilesDone++ })
				} else {
					left = append(left, part[i])
				}
			}
			pk = append(left, rest...)
		}
	}
	return nil
}

func (pk pack) send(ctx context.Context, s *Sender) (counted int64, skipped map[int]bool, out receive.PackOut, err error) {
	skipped = map[int]bool{}
	var length int64
	for _, it := range pk {
		h, err := json.Marshal(receive.PackHead{File: it.File, Sum: receive.Skip})
		if err != nil {
			return 0, nil, out, err
		}
		length += 4 + int64(len(h)) + it.Size
	}
	bp := bufs.Get().(*[]byte)
	defer bufs.Put(bp)
	began := time.Now()
	err = s.c.do(ctx, "POST", "pack", length, func(w io.Writer) error {
		for i, it := range pk {
			h := receive.PackHead{File: it.File, Sum: receive.Skip}
			b := (*bp)[:it.Size]
			if whole(it, *bp) {
				sum := sha256.Sum256(b)
				h.Sum = hex.EncodeToString(sum[:])
			} else {
				skipped[i] = true
			}
			hb, err := json.Marshal(h)
			if err != nil {
				return err
			}
			if err := channel.WriteFrame(w, hb); err != nil {
				return err
			}
			if _, err := w.Write(b); err != nil {
				return err
			}
			if !skipped[i] {
				counted += it.Size
				s.sent.Add(it.Size)
			}
		}
		return nil
	}, &out)
	if err == nil {
		s.took(counted, time.Since(began))
	}
	return
}

// whole reads a file into b, which has room for one byte more than it should have.
func whole(it item, b []byte) bool {
	f, err := os.Open(it.src)
	if err != nil {
		return false
	}
	defer f.Close()
	n, err := io.ReadFull(f, b[:it.Size+1])
	return int64(n) == it.Size && (err == io.EOF || err == io.ErrUnexpectedEOF)
}
