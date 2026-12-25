//go:build windows && (amd64 || arm64)

package cloudfiles

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// Bounded waits. The Cloud Files calls that change a placeholder take
// an OVERLAPPED: with a handle opened for overlapped I/O they return
// ERROR_IO_PENDING at once, and this package waits for the completion with a
// limit, then cancels (CancelIoEx). The few that take none run on a
// goroutine the caller stops waiting for (bounded).
//
// ⚠ Measured in the lab (runs 2-5): a CfDehydratePlaceholder from a process
// other than the provider, on a root registered without auto-dehydration,
// never completed, not in 20 minutes; a synchronous call there hangs its
// caller with it.

// pendingOp is one overlapped call in flight.
type pendingOp struct {
	h  windows.Handle
	ov windows.Overlapped
	// keep is the call's closure: the Go memory it points Windows at (the
	// metadata, the identity) stays alive as long as the call may read it.
	keep any
}

// progress is asked every second of a wait: alive moves the limit on, stop ends it.
type progress func() (alive, stop bool)

// abandoned keeps the calls Windows would not let go of even after a cancel:
// the OVERLAPPED they write into on completion must outlive the call.
var abandoned struct {
	sync.Mutex
	ops []*pendingOp
}

func (o *pendingOp) close() {
	_ = windows.CloseHandle(o.ov.HEvent)
	_ = windows.CloseHandle(o.h)
}

// result is the call's outcome once its event is set; it frees the call.
func (o *pendingOp) result() error {
	defer o.close()
	var n uint32
	return windows.GetOverlappedResult(o.h, &o.ov, &n, false)
}

// wait waits for the call for up to limit.
func (o *pendingOp) wait(limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		step := time.Until(deadline)
		if step <= 0 {
			break
		}
		if step > time.Second {
			step = time.Second
		}
		ev, err := windows.WaitForSingleObject(o.ov.HEvent, uint32(step/time.Millisecond)+1)
		if err != nil {
			break
		}
		if ev == windows.WAIT_OBJECT_0 {
			return o.result()
		}
	}
	_ = windows.CancelIoEx(o.h, &o.ov)
	if ev, err := windows.WaitForSingleObject(o.ov.HEvent, 5000); err == nil && ev == windows.WAIT_OBJECT_0 {
		if err := o.result(); err == nil {
			return nil // it finished as the cancel arrived
		}
		return fmt.Errorf("%w (%s, cancelled)", ErrTimedOut, limit)
	}
	abandoned.Lock()
	abandoned.ops = append(abandoned.ops, o)
	abandoned.Unlock()
	return fmt.Errorf("%w (%s; Windows did not take the cancel)", ErrTimedOut, limit)
}

// withHandleAsync is withHandle for a call that takes an OVERLAPPED: f gets
// the handle (opened for overlapped I/O) and the OVERLAPPED to pass.
func withHandleAsync(path string, write bool, what string, limit time.Duration, f func(windows.Handle, *windows.Overlapped) uintptr) error {
	return withHandleIf(path, write, nil, 0, what, limit, f)
}

// withHandleIf is withHandleAsync with the file to itself and a last look at it first,
// when there is a check.
func withHandleIf(path string, write bool, check Check, share uint32, what string, limit time.Duration, f func(windows.Handle, *windows.Overlapped) uintptr) (err error) {
	if err := loadAPI(); err != nil {
		return err
	}
	exposed(func() {
		var h windows.Handle
		var oerr error
		if check == nil {
			h, oerr = openFlags(path, write, windows.FILE_FLAG_OVERLAPPED)
		} else {
			h, oerr = openAlone(path, windows.WRITE_DAC, share, windows.FILE_FLAG_OVERLAPPED, check)
		}
		if oerr != nil {
			err = oerr
			return
		}
		ev, eerr := windows.CreateEvent(nil, 1, 0, nil)
		if eerr != nil {
			_ = windows.CloseHandle(h)
			err = fmt.Errorf("cloudfiles: %s %s: event: %w", what, path, eerr)
			return
		}
		op := &pendingOp{h: h, ov: windows.Overlapped{HEvent: ev}, keep: f}
		herr := hresult(f(h, &op.ov))
		switch {
		case herr == nil:
			op.close()
			return
		case !errors.Is(herr, windows.ERROR_IO_PENDING):
			op.close()
			err = fmt.Errorf("cloudfiles: %s %s: %w", what, path, herr)
			return
		}
		if werr := op.wait(limit); werr != nil {
			err = fmt.Errorf("cloudfiles: %s %s: %w", what, path, werr)
		}
	})
	return err
}

// withHandleSync is withHandleIf for the calls that must not be overlapped. ⚠ Windows
// keeps a handle to the calling process open for ever each time CfHydratePlaceholder or
// CfDehydratePlaceholder is called with an OVERLAPPED: one for every file (measured on
// Server 2025). So these run on a thread of their own, which is told to stop from outside.
func withHandleSync(path string, write bool, check Check, what string, limit time.Duration, ask progress, f func(windows.Handle) uintptr) error {
	if err := loadAPI(); err != nil {
		return err
	}
	opened, done := make(chan windows.Handle, 1), make(chan error, 1)
	var mu sync.Mutex // the handle isn't closed while it is being cancelled
	closed := false
	go exposed(func() {
		var h windows.Handle
		var err error
		if check == nil {
			h, err = open(path, write)
		} else {
			h, err = openAlone(path, windows.WRITE_DAC, 0, 0, check)
		}
		if err != nil {
			done <- err
			return
		}
		opened <- h
		if err = hresult(f(h)); err != nil {
			err = fmt.Errorf("cloudfiles: %s %s: %w", what, path, err)
		}
		mu.Lock()
		closed = true
		_ = windows.CloseHandle(h)
		mu.Unlock()
		done <- err
	})
	var h windows.Handle
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for deadline := time.Now().Add(limit); time.Now().Before(deadline); {
		select {
		case err := <-done:
			return err
		case h = <-opened:
			opened = nil
			continue
		case <-tick.C:
		}
		if ask == nil {
			continue
		}
		alive, stop := ask()
		if alive {
			deadline = time.Now().Add(limit)
		}
		if stop {
			deadline = time.Time{}
		}
	}
	mu.Lock()
	if h != 0 && !closed {
		_ = windows.CancelIoEx(h, nil)
	}
	mu.Unlock()
	select {
	case err := <-done:
		if err == nil {
			return nil // it finished as the cancel arrived
		}
	case <-time.After(5 * time.Second): // the thread stays with the call until Windows returns
	}
	return fmt.Errorf("cloudfiles: %s %s: %w", what, path, ErrTimedOut)
}

// bounded runs f, a call that takes no OVERLAPPED, and stops waiting for it
// after limit. The goroutine stays with the call until Windows returns.
func bounded(limit time.Duration, what string, f func() error) error {
	done := make(chan error, 1)
	go func() { done <- f() }()
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case err := <-done:
		return err
	case <-t.C:
		return fmt.Errorf("cloudfiles: %s: %w (%s)", what, ErrTimedOut, limit)
	}
}
