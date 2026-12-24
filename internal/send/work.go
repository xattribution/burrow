package send

import (
	"cmp"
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

// Cutting the work into requests, one after another on each stream: runs of units of a
// large file, and packs of small files.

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
		s.todo.Add(1)
		select {
		case s.jobs <- j:
			return nil
		case <-ctx.Done():
			s.todo.Done()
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
	var big []item
	openBig := func() error {
		its := big
		big = nil
		if len(its) == 0 {
			return nil
		}
		// from now on any change is noticed
		readable := its[:0]
		for _, it := range its {
			state, err := "", error(nil)
			if it.touches < touchesMax {
				state, err = stateOf(it.src)
			}
			if err != nil {
				s.lost(it, reason(err))
				continue
			}
			it.State = state
			readable = append(readable, it)
		}
		if its = readable; len(its) == 0 {
			return nil
		}
		s.busy(1)
		var have []receive.Opened
		err := s.stubborn(ctx, func(ctx context.Context) (err error) { have, err = s.openAll(ctx, its); return })
		s.busy(-1)
		if err != nil {
			return err
		}
		for i, it := range its {
			f := &large{item: it}
			if f.opened(s, have[i]) {
				continue
			}
			for _, u := range have[i].Unsure {
				for from := u[0]; from < u[1] && !f.over.Load(); from += proveUnits {
					if err := give(&prove{f, have[i].ID, from, min(from+proveUnits, u[1])}); err != nil {
						return err
					}
				}
			}
			known := slices.Concat(have[i].Have, have[i].Unsure)
			slices.SortFunc(known, func(a, b [2]int64) int { return cmp.Compare(a[0], b[0]) })
			for _, gap := range gaps(known, 0, it.Units()) {
				for from := gap[0]; from < gap[1] && !f.over.Load(); {
					to := min(from+max(s.room()/receive.Unit, 1), gap[1])
					if err := give(&run{f, have[i].ID, from, to}); err != nil {
						return err
					}
					from = to
				}
			}
		}
		return nil
	}
	for _, it := range todo {
		if it.Size > receive.Unit {
			if big = append(big, it); len(big) >= openFiles || it.Size > receive.MaxBody {
				if err := openBig(); err != nil {
					return err
				}
			}
			continue
		}
		pk = append(pk, it)
		if size += it.Size; len(pk) >= packFiles || size >= s.room() {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := openBig(); err != nil {
		return err
	}
	return flush()
}

// stubborn repeats a request about several files until it is answered.
func (s *Sender) stubborn(ctx context.Context, f func(ctx context.Context) error) error {
	refusals := 0
	for try := 0; ; try++ {
		c, err := s.pass(ctx)
		if err != nil {
			return err
		}
		if err = f(c); err == nil {
			return nil
		}
		giveUp, fatal := s.again(ctx, c, err, try, &refusals)
		if giveUp {
			return &Fatal{"The other side can't take these files right now. Try again later."}
		}
		if fatal != nil {
			return fatal
		}
	}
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

// again decides what to do about a request, made with the context c, that didn't work:
// end everything, give up on this file, or wait and repeat it.
func (s *Sender) again(ctx, c context.Context, err error, try int, refusals *int) (giveUp bool, fatal error) {
	var fa *Fatal
	var r *refused
	switch {
	case ctx.Err() != nil:
		return false, ctx.Err()
	case errors.As(err, &fa):
		return false, err
	case s.heldBack(err, c), errors.Is(err, errSession):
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
			return false, &Fatal{"This code has taken as much as it may. Ask the person who gave it to you to raise the limit."}
		case 507:
			return false, &Fatal{"The other side is out of space. Start this again once there is room; it goes on where it stopped."}
		case 503, 409, 422, 428:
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

func (f *large) drop(s *Sender) bool {
	if f.over.Swap(true) {
		return false
	}
	f.mu.Lock()
	f.bad = true
	s.sent.Add(-f.n)
	f.mu.Unlock()
	return true
}

func (f *large) lost(s *Sender, why string) {
	if f.drop(s) {
		s.lost(f.item, why)
	}
}

func (f *large) moved(s *Sender) {
	if f.drop(s) {
		s.moved(f.item)
	}
}

func (f *large) there(s *Sender) {
	if !f.over.Swap(true) {
		s.set(func(p *Progress) { p.FilesDone++ })
	}
}

// opened takes in the answer to open, and says whether there is nothing left to send.
func (f *large) opened(s *Sender, o receive.Opened) bool {
	switch {
	case o.Err != "":
		f.lost(s, o.Err)
	case o.Done:
		f.count(s, f.Size)
		f.there(s)
	default:
		f.count(s, o.Got)
		return false
	}
	return true
}

// run is some units of a large file.
type run struct {
	f        *large
	id       int64
	from, to int64
}

func (r *run) size(g [2]int64) int64 { return min(g[1]*receive.Unit, r.f.Size) - g[0]*receive.Unit }

func (r *run) run(ctx context.Context, s *Sender) error {
	return r.send(ctx, s, [][2]int64{{r.from, r.to}})
}

func (r *run) send(ctx context.Context, s *Sender, todo [][2]int64) error {
	refusals, try := 0, 0
	for len(todo) > 0 && !r.f.over.Load() {
		c, err := s.pass(ctx)
		if err != nil {
			return err
		}
		g := [2]int64{todo[0][0], min(todo[0][1], todo[0][0]+s.big.Load())}
		done, counted, bad, err := r.put(c, s, g)
		switch {
		case errors.Is(bad, errMoved):
			r.f.moved(s)
			return nil
		case bad != nil:
			r.f.lost(s, reason(bad))
			return nil
		case err == nil && done:
			r.f.there(s)
			return nil
		case err == nil:
			if todo[0][0] = g[1]; g[1] == todo[0][1] {
				todo = todo[1:]
			}
			try = 0
			continue
		}
		r.f.count(s, -counted)
		giveUp, fatal := s.again(ctx, c, err, try, &refusals)
		if fatal != nil {
			return fatal
		}
		if giveUp {
			r.f.lost(s, "the other side can't write it")
			return nil
		}
		try++
		if c, err = s.pass(ctx); err != nil {
			return err
		}
		out, err := s.openAll(c, []item{r.f.item}) // some of it may have arrived
		if err != nil {
			continue
		}
		o := out[0]
		var left [][2]int64
		for _, g := range todo {
			r.f.count(s, r.size(g))
			if !o.Done {
				for _, m := range gaps(o.Have, g[0], g[1]) {
					left = append(left, m)
					r.f.count(s, -r.size(m))
				}
			}
		}
		if o.Done {
			r.f.there(s)
			return nil
		}
		todo, r.id = left, o.ID
	}
	return nil
}

// prove is units that were sent before the file was touched. They are read again, and
// only those that aren't the same any more are sent again.
type prove run

const proveUnits = 64

func (pr *prove) run(ctx context.Context, s *Sender) error {
	p := (*run)(pr)
	in := receive.ProveIn{ID: p.id, Key: p.f.Key, From: p.from}
	bad := func() error {
		f, err := os.Open(p.f.src)
		if err != nil {
			return err
		}
		defer f.Close()
		bp := bufs.Get().(*[]byte)
		defer bufs.Put(bp)
		for n := p.from; n < p.to && ctx.Err() == nil; n++ {
			b := (*bp)[:p.size([2]int64{n, n + 1})]
			k, err := f.ReadAt(b, n*receive.Unit)
			if !same(f, p.f.item) {
				return errMoved
			}
			if k < len(b) {
				return err
			}
			sum := sha256.Sum256(b)
			in.Sums = append(in.Sums, sum[:])
		}
		return ctx.Err()
	}()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(bad, errMoved):
		p.f.moved(s)
		return nil
	case bad != nil:
		p.f.lost(s, reason(bad))
		return nil
	}
	var out receive.Opened
	for try := 0; ; try++ {
		c, err := s.pass(ctx)
		if err != nil {
			return err
		}
		if err = s.call(c, "prove", in, &out); err == nil {
			break
		}
		var r *refused
		if errors.As(err, &r) && r.Code != 503 && r.Code != 428 { // the look at the end finds what is missing then
			return nil
		}
		if _, fatal := s.again(ctx, c, err, try, new(int)); fatal != nil {
			return fatal
		}
	}
	if out.Done {
		p.f.there(s)
		return nil
	}
	p.f.count(s, p.size([2]int64{p.from, p.to}))
	todo := gaps(out.Have, p.from, p.to)
	for _, g := range todo {
		p.f.count(s, -p.size(g))
	}
	return p.send(ctx, s, todo)
}

var errMoved = errors.New("the file changed")

// same reports whether the open file f is still the one that was looked at.
func same(f *os.File, it item) bool {
	fi, err := f.Stat()
	return err == nil && fi.Size() == it.Size && fi.ModTime().UnixMilli() == it.Mtime && (it.State == "" || it.State == state(f, fi))
}

// stateOf is what changes whenever the file is touched, "" where that can't be told.
func stateOf(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	return state(f, fi), nil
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
	err = s.c.do(ctx, "PUT", fmt.Sprintf("put?t=%s&f=%d&k=%s&n=%d", s.id, r.id, r.f.Key, g[0]), r.size(g)+(g[1]-g[0])*sha256.Size, func(w io.Writer) error {
		for n := g[0]; n < g[1]; n++ {
			b := (*bp)[:r.size([2]int64{n, n + 1})]
			k, err := f.ReadAt(b, n*receive.Unit)
			// Looked at after each read and before it is sent: whoever sends the last unit
			// sees a change made while any of the others were read, so a file that is part
			// old and part new is never completed.
			if !same(f, r.f.item) {
				bad = errMoved
				return bad
			}
			if k < len(b) {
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
		c, err := s.pass(ctx)
		if err != nil {
			return err
		}
		n, size := 0, int64(0) // a proxy may have turned out to allow less than was planned
		for n < len(pk) && (n == 0 || size+pk[n].Size <= s.big.Load()*receive.Unit) {
			size += pk[n].Size
			n++
		}
		part, rest := pk[:n], pk[n:]
		counted, skipped, out, err := part.send(c, s)
		var left pack
		if err == nil && len(out.Files) != len(part) {
			err = channel.ErrFrame
		}
		if err == nil {
			for i, res := range out.Files {
				switch it := part[i]; {
				case skipped[i] == errMoved:
					s.moved(it)
				case skipped[i] != nil:
					s.lost(it, reason(skipped[i]))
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
		giveUp, fatal := s.again(ctx, c, err, try, &refusals)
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
		if c, err = s.pass(ctx); err != nil {
			return err
		}
		if sts, err := s.ask(c, part); err == nil { // some of it may have arrived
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

func (pk pack) send(ctx context.Context, s *Sender) (counted int64, skipped map[int]error, out receive.PackOut, err error) {
	skipped = map[int]error{}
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
	err = s.c.do(ctx, "POST", "pack?t="+s.id, length, func(w io.Writer) error {
		for i, it := range pk {
			h := receive.PackHead{File: it.File, Sum: receive.Skip}
			b := (*bp)[:it.Size]
			if err := whole(it, *bp); err != nil {
				skipped[i] = err
			} else {
				sum := sha256.Sum256(b)
				h.Sum = hex.EncodeToString(sum[:])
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
			if skipped[i] == nil {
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
func whole(it item, b []byte) error {
	f, err := os.Open(it.src)
	if err != nil {
		return err
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && it.touches < touchesMax {
		it.State = state(f, fi) // for same, after it was read
	}
	n, err := io.ReadFull(f, b[:it.Size+1])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return err
	}
	if int64(n) != it.Size || !same(f, it) {
		return errMoved
	}
	return nil
}
