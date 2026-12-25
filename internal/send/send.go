// Package send sends files and folders to a device whose owner gave out a code for it
// (internal/receive says how). It keeps nothing itself: the other side knows what
// arrived, so sending the same files again goes on where the last try stopped.
package send

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"burrow/internal/awake"
	"burrow/internal/channel"
	"burrow/internal/receive"
)

const (
	streamsMin = 8
	streamsMax = 48
	packFiles  = 1000
	openFiles  = 64              // large files opened with one request
	aim        = 8 * time.Second // how long one request should take
	maxUnits   = receive.MaxBody/receive.Unit - 1
	fileTries  = 6                      // how often one file may be refused before it is given up
	rounds     = 4                      // how often a file that changed meanwhile is sent again
	calm       = 500 * time.Millisecond // nothing written to it for this long
	calmMax    = 15 * time.Second
	touchesMax = 5 // after so many the system's own change time is no use for this file
	beatEvery  = 2 * time.Second
)

// Phase is what the sender is doing.
type Phase string

const (
	Connecting Phase = "connecting"
	Looking    Phase = "looking" // listing the files and asking what is there already
	Sending    Phase = "sending"
	Done       Phase = "done"
	Stopped    Phase = "stopped"
)

// Progress is a moment of a transfer.
type Progress struct {
	Phase       Phase         `json:"phase"`
	To          string        `json:"to"` // what the other side called it
	Note        string        `json:"note"`
	Files       int           `json:"files"`
	Bytes       int64         `json:"bytes"`
	FilesDone   int           `json:"files_done"`
	BytesDone   int64         `json:"bytes_done"`
	Before      int64         `json:"before"`  // bytes that were there from an earlier try
	Speed       float64       `json:"speed"`   // bytes a second, lately
	Left        time.Duration `json:"-"`       // 0 while it can't be told
	Link        string        `json:"link"`    // Home, Direct or Relay
	Paused      string        `json:"paused"`  // "here" or "there"
	Waiting     string        `json:"waiting"` // why nothing moves right now
	Failed      []Failure     `json:"failed"`
	FailedCount int           `json:"failed_count"`
	Err         error         `json:"-"` // why it Stopped
}

const failuresKept = 200

// Sender is one transfer.
type Sender struct {
	c     *client
	id    string
	me    string // this computer and the code, in the files' keys
	who   string
	paths []string

	mu      sync.Mutex
	p       Progress
	works   int // streams that have something to do
	stuck   int // those of them that wait to try again
	why     string
	here    bool // paused by the person who sends
	there   bool // or the one who receives
	over    bool // Stop was called
	halt    context.CancelFunc
	open    context.Context // of the requests under way; ends when paused
	marks   []mark
	changed []item
	items   map[string]item // what is to be there in the end

	sent   atomic.Int64 // bytes on their way or there
	rate   atomic.Int64 // bytes a second of one stream
	big    atomic.Int64 // units in one request at most
	limit  atomic.Int64 // streams in use at most
	stop   context.CancelCauseFunc
	jobs   chan job
	active sync.WaitGroup
	todo   sync.WaitGroup
}

type mark struct {
	at time.Time
	n  int64
}

// New prepares a transfer. The code names its server; who is what the other side sees.
func New(code receive.Code, paths []string, who string) *Sender {
	s := &Sender{c: newClient(code, streamsMax+2), who: who}
	h := sha256.New()
	s.me = code.Handle() + "\n" + computer() + "\n"
	_, _ = io.WriteString(h, s.me)
	for _, p := range paths {
		if a, err := filepath.Abs(p); err == nil {
			p = a
		}
		s.paths = append(s.paths, p)
	}
	for _, p := range slices.Sorted(slices.Values(s.paths)) {
		fmt.Fprintf(h, "%s\n", p)
	}
	s.id = hex.EncodeToString(h.Sum(nil)[:8]) // the same when it is started again
	s.big.Store(maxUnits)
	s.limit.Store(streamsMin)
	s.p.Phase = Connecting
	return s
}

// Progress can be asked at any time, about once a second to get a steady speed.
func (s *Sender) Progress() Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.p
	p.Failed = slices.Clone(p.Failed)
	p.BytesDone = min(s.sent.Load(), p.Bytes)
	p.Link = s.c.link()
	if s.here && (p.Phase == Sending || p.Phase == Looking) {
		p.Paused = "here"
	} else if s.there && (p.Phase == Sending || p.Phase == Looking) {
		p.Paused = "there"
	}
	if p.Paused != "" {
		s.marks = nil
		return p
	}
	if p.Phase != Sending {
		return p
	}
	if s.stuck > 0 && s.stuck >= s.works {
		p.Waiting = s.why
	}
	t := time.Now()
	if len(s.marks) == 0 || t.Sub(s.marks[len(s.marks)-1].at) > 200*time.Millisecond { // several may be asking
		s.marks = append(s.marks, mark{t, p.BytesDone})
	}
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

// ErrStopped is what Run returns after Stop.
var ErrStopped = errors.New("stopped")

// Run sends everything and returns once it is there. A lost connection is waited out;
// it ends early only when ctx does, after Stop, or when the code can't take any more.
func (s *Sender) Run(ctx context.Context) error {
	defer awake.Keep("Files are being sent")()
	ctx, stop := context.WithCancelCause(ctx)
	s.mu.Lock()
	if s.over {
		stop(ErrStopped)
	}
	s.stop = stop
	s.open, s.halt = context.WithCancel(ctx)
	s.mu.Unlock()
	err := s.run(ctx)
	if c := context.Cause(ctx); err != nil && c != nil {
		err = c
	}
	stop(nil)
	s.set(func(p *Progress) {
		p.Phase = Done
		if err != nil {
			p.Phase, p.Err = Stopped, err
		}
	})
	s.last()
	s.c.close()
	return err
}

// Stop ends the transfer. What arrived stays there, and the same files go on from it.
func (s *Sender) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.over = true; s.stop != nil {
		s.stop(ErrStopped)
	}
}

// Pause holds the transfer, or lets it go on.
func (s *Sender) Pause(on bool) { s.hold(func() { s.here = on }) }

func (s *Sender) hold(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.here || s.there
	f()
	if is := s.here || s.there; is && !was && s.halt != nil {
		s.halt()
	}
}

// pass waits while the transfer is paused, and returns a context that ends with the
// next pause.
func (s *Sender) pass(ctx context.Context) (context.Context, error) {
	for {
		s.mu.Lock()
		if !s.here && !s.there {
			if s.open.Err() != nil {
				s.open, s.halt = context.WithCancel(ctx)
			}
			o := s.open
			s.mu.Unlock()
			return o, ctx.Err()
		}
		s.mu.Unlock()
		select {
		case <-time.After(200 * time.Millisecond):
		case <-ctx.Done():
			return ctx, ctx.Err()
		}
	}
}

// keep repeats f until it works, the transfer ends, or f says it is final.
func (s *Sender) keep(ctx context.Context, f func(ctx context.Context) error) error {
	for try := 0; ; try++ {
		c, err := s.pass(ctx)
		if err != nil {
			return err
		}
		err = f(c)
		var fa *Fatal
		if err == nil || errors.As(err, &fa) || ctx.Err() != nil {
			return err
		}
		if s.heldBack(err, c) {
			continue
		}
		s.set(func(p *Progress) { p.Waiting = whyNot(err) })
		wait(ctx, try)
		s.set(func(p *Progress) { p.Waiting = "" })
	}
}

// heldBack: a request ended because of a pause, on this side or the other.
func (s *Sender) heldBack(err error, c context.Context) bool {
	if errors.Is(err, errPaused) {
		s.hold(func() { s.there = true })
		return true
	}
	return c.Err() != nil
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
	case errors.Is(err, errNobody):
		return "The other computer is off, asleep or offline, or the code was turned off."
	case errors.As(err, &r) && r.Msg != "":
		return "The other side says: " + r.Msg + "."
	case errors.As(err, &h):
		return fmt.Sprintf("The server isn't ready (error %d).", h.code)
	}
	return "The connection is lost."
}

func (s *Sender) run(ctx context.Context) error {
	if err := s.keep(ctx, func(ctx context.Context) error { _, err := s.c.session(ctx); return err }); err != nil {
		return err
	}
	s.set(func(p *Progress) { p.Phase, p.To, p.Note = Looking, s.c.info.Name, s.c.info.Note })
	if err := s.keep(ctx, s.beat); err != nil { // first of all, so the other side knows this is a new start
		return err
	}
	var side sync.WaitGroup
	sctx, end := context.WithCancel(ctx)
	defer side.Wait()
	defer end()
	for _, f := range []func(context.Context){s.beats, s.c.shorten} {
		side.Add(1)
		go func() { defer side.Done(); f(sctx) }()
	}
	var all []item
	var empty []string
	s.items = map[string]item{}
	if err := scan(ctx, s.paths, func(it item) {
		it.Key = s.key(it)
		all = append(all, it)
		s.items[it.at()] = it
		s.set(func(p *Progress) { p.Files++; p.Bytes += it.Size })
	}, func(f Failure) { s.fail(f.Path, f.Why) }, func(d string) { empty = append(empty, d) }); err != nil {
		return err
	}
	todo, err := s.check(ctx, all)
	if err == nil {
		todo, err = s.known(ctx, todo)
	}
	if err != nil {
		return err
	}
	s.set(func(p *Progress) { p.Before, p.Phase = s.sent.Load(), Sending })
	if err := s.keep(ctx, s.beat); err != nil { // is there room for all of it?
		return err
	}
	side.Add(1)
	go func() { defer side.Done(); s.tune(sctx) }()

	s.jobs = make(chan job)
	fed := make(chan struct{})
	for i := range int64(streamsMax) {
		s.active.Add(1)
		go func() {
			defer s.active.Done()
			for {
				for i >= s.limit.Load() {
					select {
					case <-time.After(250 * time.Millisecond):
					case <-fed:
						return
					}
				}
				j, ok := <-s.jobs
				if !ok {
					return
				}
				s.busy(1)
				if err := j.run(ctx, s); err != nil {
					s.stop(err)
				}
				s.busy(-1)
				s.todo.Done()
			}
		}()
	}
	for looks := 0; err == nil; {
		if len(todo) > 0 {
			err = s.feed(ctx, todo)
			s.todo.Wait()
			todo = s.changedNow(ctx)
			continue
		}
		// The other side has the last word on what is there.
		if todo, err = s.missing(ctx); err != nil || len(todo) == 0 {
			break
		}
		if looks++; looks > rounds {
			for _, it := range todo {
				s.lost(it, "it didn't arrive")
			}
			break
		}
	}
	for part := range slices.Chunk(empty, receive.MaxCheck) {
		if err != nil {
			break
		}
		var out receive.DirsOut
		if err = s.keep(ctx, func(ctx context.Context) error {
			return s.call(ctx, "dirs", receive.DirsIn{Dirs: part}, &out)
		}); err == nil {
			for _, d := range slices.Sorted(maps.Keys(out.Errs)) {
				s.fail(d, out.Errs[d])
			}
		}
	}
	close(s.jobs)
	close(fed)
	s.active.Wait()
	if err == nil {
		err = context.Cause(ctx)
	}
	return err
}

// key is what only this computer knows about a file: with it nobody else's file of the
// same name can be taken for this one.
func (s *Sender) key(it item) string {
	h := sha256.Sum256([]byte(s.me + it.src))
	return hex.EncodeToString(h[:16])
}

// known asks again about files that the other side doesn't know from this computer, with a
// proof of what is in them: they may have been sent from another one, or from a browser.
func (s *Sender) known(ctx context.Context, todo []item) ([]item, error) {
	var wg sync.WaitGroup
	next := atomic.Int64{}
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := next.Add(1) - 1; i < int64(len(todo)) && ctx.Err() == nil; i = next.Add(1) - 1 {
				todo[i].Proof = s.proof(todo[i])
			}
		}()
	}
	wg.Wait()
	var left, busy []item
	for try := 0; ; try++ {
		var err error
		if left, busy, err = s.claim(ctx, todo, left); err != nil || len(busy) == 0 || try >= 20 {
			return append(left, busy...), err
		}
		todo = busy
		if wait(ctx, 2); ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
}

// claim sorts files into those that have to be sent, and those another sender is busy with.
func (s *Sender) claim(ctx context.Context, todo, left []item) (_, busy []item, err error) {
	for part := range slices.Chunk(todo, receive.MaxCheck) {
		var got []receive.Status
		if err := s.keep(ctx, func(ctx context.Context) (err error) { got, err = s.ask(ctx, part); return }); err != nil {
			return nil, nil, err
		}
		for i, it := range part {
			if got[i].Key != "" {
				it.Key = got[i].Key
			}
			s.set(func(p *Progress) {
				if s.items[it.at()] = it; got[i].Done {
					p.FilesDone++
				}
			})
			switch {
			case got[i].Done:
				s.sent.Add(it.Size)
			case got[i].Again:
				busy = append(busy, it)
			default:
				left = append(left, it)
			}
		}
	}
	return left, busy, ctx.Err()
}

// proof is "" for a file that can't be read; sending it finds out why.
func (s *Sender) proof(it item) string {
	f, err := os.Open(it.src)
	if err != nil {
		return ""
	}
	defer f.Close()
	p, _ := receive.Same(s.c.code.Handle(), f, it.Size)
	return p
}

// missing asks once more about everything and lists what isn't there.
func (s *Sender) missing(ctx context.Context) ([]item, error) {
	s.mu.Lock()
	all := slices.SortedFunc(maps.Values(s.items), func(a, b item) int { return strings.Compare(a.at(), b.at()) })
	s.mu.Unlock()
	return s.check(ctx, all)
}

// moved is called for a file that changed while it was being sent.
func (s *Sender) moved(it item) {
	s.mu.Lock()
	delete(s.items, it.at())
	s.changed = append(s.changed, it)
	s.p.Files--
	s.p.Bytes -= it.Size
	s.mu.Unlock()
}

// changedNow lists the files that changed, as they are now, to send them once more.
func (s *Sender) changedNow(ctx context.Context) (todo []item) {
	s.mu.Lock()
	ch := s.changed
	s.changed = nil
	s.mu.Unlock()
	settle(ctx, ch)
	for _, it := range ch {
		fi, err := os.Stat(it.src)
		if err != nil {
			s.fail(it.Path, reason(err))
			continue
		}
		if size, mtime := fi.Size(), fi.ModTime().UnixMilli(); size == it.Size && mtime == it.Mtime {
			it.touches++
		} else {
			it.Size, it.Mtime = size, mtime
			it.changes++
			it.Proof = s.proof(it)
		}
		if it.changes >= rounds {
			s.fail(it.Path, "it kept changing while it was being sent")
			continue
		}
		todo = append(todo, it)
		s.set(func(p *Progress) { p.Files++; p.Bytes += it.Size; s.items[it.at()] = it })
	}
	return
}

// settle waits until none of the files has changed for a moment, but not for long: some
// program is probably still writing them, and sending them now would be for nothing.
func settle(ctx context.Context, files []item) {
	look := func() (all []int64) {
		for _, it := range files {
			if fi, err := os.Stat(it.src); err == nil {
				all = append(all, fi.Size(), fi.ModTime().UnixNano())
			}
		}
		return
	}
	for was, end := look(), time.Now().Add(calmMax); len(files) > 0 && time.Now().Before(end); {
		select {
		case <-ctx.Done():
			return
		case <-time.After(calm):
		}
		is := look()
		if slices.Equal(was, is) {
			return
		}
		was = is
	}
}

// check asks which of the files are there, counts those, and returns the others in order.
func (s *Sender) check(ctx context.Context, all []item) ([]item, error) {
	parts := slices.Collect(slices.Chunk(all, receive.MaxCheck))
	got := make([][]receive.Status, len(parts))
	errs := make(chan error, len(parts))
	sem := make(chan struct{}, 6)
	for i, part := range parts {
		go func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			errs <- s.keep(ctx, func(ctx context.Context) (err error) { got[i], err = s.ask(ctx, part); return })
		}()
	}
	var err error
	for range parts {
		if e := <-errs; e != nil && err == nil {
			err = e
			s.stop(e)
		}
	}
	if err != nil {
		return nil, err
	}
	var todo []item
	files, bytes := 0, int64(0)
	for k, part := range parts {
		for i, st := range got[k] {
			switch {
			case st.Err != "":
				s.lost(part[i], st.Err)
			case st.Done:
				bytes += part[i].Size
				files++
			default:
				todo = append(todo, part[i])
			}
		}
	}
	s.sent.Store(bytes)
	s.set(func(p *Progress) { p.FilesDone = files })
	return todo, nil
}

func (s *Sender) call(ctx context.Context, what string, in, out any) error {
	return s.c.json(ctx, what+"?t="+s.id, in, out)
}

func files(its []item) (in receive.CheckIn) {
	for _, it := range its {
		in.Files = append(in.Files, it.File)
	}
	return
}

func (s *Sender) ask(ctx context.Context, its []item) ([]receive.Status, error) {
	var out receive.CheckOut
	err := s.call(ctx, "check", files(its), &out)
	if err == nil && len(out.Files) != len(its) {
		err = channel.ErrFrame
	}
	return out.Files, err
}

func (s *Sender) openAll(ctx context.Context, its []item) ([]receive.Opened, error) {
	var out receive.OpenOut
	err := s.call(ctx, "open", files(its), &out)
	if err == nil && len(out.Files) != len(its) {
		err = channel.ErrFrame
	}
	return out.Files, err
}

// lost gives up on a file that was counted.
func (s *Sender) lost(it item, why string) {
	s.fail(it.Path, why)
	s.set(func(p *Progress) { p.Files--; p.Bytes -= it.Size; delete(s.items, it.at()) })
}

// ---- telling the other side ----

func (s *Sender) beat(ctx context.Context) error {
	p := s.Progress()
	in := receive.BeatIn{Who: s.who, State: string(p.Phase), Files: p.Files, Bytes: p.Bytes, FilesDone: p.FilesDone, BytesDone: p.BytesDone, Failed: p.FailedCount, Speed: int64(p.Speed)}
	var out receive.BeatOut
	err := s.call(ctx, "beat", in, &out)
	if err == nil {
		s.hold(func() { s.there = out.Paused })
	}
	return err
}

func (s *Sender) beats(ctx context.Context) {
	t := time.NewTicker(beatEvery)
	defer t.Stop()
	for {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := s.beat(c)
		cancel()
		var fa *Fatal
		if errors.As(err, &fa) {
			s.stop(err)
			return
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}

// last says how it ended. A finished transfer tries for a while, since the person at the
// other end is waiting for that.
func (s *Sender) last() {
	try := 1
	if s.Progress().Phase == Done {
		try = 6
	}
	if s.c.sess == nil {
		return
	}
	for i := range try {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := s.beat(ctx)
		cancel()
		var fa *Fatal
		if err == nil || errors.As(err, &fa) {
			return
		}
		if i+1 < try {
			wait(context.Background(), i)
		}
	}
}

// ---- how many streams ----

// tune adds streams for as long as that makes it faster: a long or lossy line needs
// many, a short one doesn't.
func (s *Sender) tune(ctx context.Context) {
	const every = 4 * time.Second
	var best float64
	link, last, rest, grew := s.c.cur.Load(), s.sent.Load(), 0, int64(0)
	for {
		select {
		case <-time.After(every):
		case <-ctx.Done():
			return
		}
		n := s.sent.Load()
		r := float64(n-last) / every.Seconds()
		last = n
		s.mu.Lock()
		quiet := s.stuck > 0 || s.here || s.there
		s.mu.Unlock()
		if w := s.c.cur.Load(); w != link || quiet {
			link, best, rest, grew = w, 0, 0, 0
			if !quiet {
				s.limit.Store(streamsMin)
			}
			continue
		}
		switch l := s.limit.Load(); {
		case rest > 0:
			rest--
		case best == 0, r > best*1.08:
			best = max(r, 1)
			grew = min(l*2, streamsMax) - l
			s.limit.Store(l + grew)
		case grew > 0: // that was no use
			s.limit.Store(l - grew)
			grew, best, rest = 0, 0, 10
		default:
			rest, best = 10, 0
		}
	}
}

// Paths are what it sends, as absolute paths.
func (s *Sender) Paths() []string { return slices.Clone(s.paths) }
