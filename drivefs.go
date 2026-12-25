package main

// What the OS drive (internal/drive) needs from the node: the files of the
// account's other devices as one tree, "Device/Folder/…". This device's own folders
// are left out: they are already on this computer.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"burrow/internal/drive"
)

type driveFS struct{ c *acct }

// deviceDirs names each device with files. Two with the same name get a number, by
// id so the same one always gets it.
func (f driveFS) deviceDirs() map[string]string {
	r, me, ok := f.c.ready()
	if !ok {
		return nil
	}
	out, taken := map[string]string{}, map[string]bool{}
	f.c.mu.Lock()
	defer f.c.mu.Unlock()
	for _, id := range r.IDs() {
		m := r.Devices[id]
		if id == me.ID() || !hasFiles(m.Kind) {
			continue
		}
		name := ""
		if d := f.c.devices[id]; d != nil {
			name = safeDirName(d.P.Name)
		}
		if name == "" {
			name = kindName(m.Kind)
		}
		base := name
		for i := 2; taken[strings.ToLower(name)]; i++ {
			name = fmt.Sprintf("%s (%d)", base, i)
		}
		taken[strings.ToLower(name)] = true
		out[name] = id
	}
	return out
}

// safeDirName makes a device's name usable as a folder name on every system. The
// name came from another device, so nothing about it is assumed.
func safeDirName(n string) string {
	n = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || strings.ContainsRune(`/\<>:"|?*`, r) {
			return '-'
		}
		return r
	}, n)
	return strings.Trim(cutRunes(n, 60), " .")
}

// at finds the device a path is on and the rest of the path.
func (f driveFS) at(p string) (*peer, string, error) {
	dev, rest, _ := strings.Cut(p, "/")
	id := f.deviceDirs()[dev]
	if id == "" {
		return nil, "", drive.ErrNotExist
	}
	pe, err := f.c.peer(id)
	if err != nil {
		return nil, "", drive.Offline(err)
	}
	return pe, rest, nil
}

func driveErr(err error) error {
	var es *errStatus
	switch {
	case err == nil:
		return nil
	case errors.As(err, &es):
		switch es.Status {
		case 404:
			return drive.ErrNotExist
		case 403:
			return drive.ErrReadOnly
		case 409:
			if strings.Contains(es.Msg, "changed") {
				return drive.ErrChanged
			}
			return drive.ErrExist
		case 507:
			return drive.ErrNoSpace
		case 502, 503:
			return drive.Offline(fmt.Errorf("it answered %d %s", es.Status, es.Msg))
		}
		if es.Msg != "" {
			return errors.New(es.Msg)
		}
		return fmt.Errorf("the device answered with error %d", es.Status)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, errUploadGone), errors.Is(err, errDamaged), errors.Is(err, errKeepsBreaking), errors.Is(err, errCopyChanged), drive.SourceError(err):
		return err // about the file or the line, not about whether the device is there
	}
	var po *peerOffline
	if errors.As(err, &po) {
		err = po.why
	}
	return drive.Offline(err)
}

func infoOf(e Entry) drive.Info {
	ms := e.Ms
	if ms == 0 {
		ms = e.Mtime * 1000
	}
	return drive.Info{Name: e.Name, Dir: e.IsDir, Size: e.Size, Mtime: ms}
}

func (f driveFS) List(ctx context.Context, p string) ([]drive.Info, error) {
	if p == "" {
		if _, _, ok := f.c.ready(); !ok {
			return nil, drive.ErrOffline
		}
		out := []drive.Info{}
		for n := range f.deviceDirs() {
			out = append(out, drive.Info{Name: n, Dir: true})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out, nil
	}
	pe, rest, err := f.at(p)
	if err != nil {
		return nil, err
	}
	var ls struct {
		Entries []Entry `json:"entries"`
	}
	if err := pe.json(ctx, "GET", "/api/ls?path="+url.QueryEscape(rest), nil, &ls); err != nil {
		var es *errStatus
		if errors.As(err, &es) && es.Status == 403 { // "can't open": gone, or not readable
			return nil, drive.ErrNotExist
		}
		return nil, driveErr(err)
	}
	out := make([]drive.Info, 0, len(ls.Entries))
	for _, e := range ls.Entries {
		out = append(out, infoOf(e))
	}
	return out, nil
}

func (f driveFS) Stat(ctx context.Context, p string) (drive.Info, error) {
	dev, rest, _ := strings.Cut(p, "/")
	if rest == "" {
		if _, ok := f.deviceDirs()[dev]; !ok {
			return drive.Info{}, drive.ErrNotExist
		}
		return drive.Info{Name: dev, Dir: true}, nil
	}
	pe, rest, err := f.at(p)
	if err != nil {
		return drive.Info{}, err
	}
	var in struct {
		Entry Entry `json:"entry"`
	}
	if err := pe.json(ctx, "GET", "/api/info?path="+url.QueryEscape(rest), nil, &in); err != nil {
		return drive.Info{}, driveErr(err)
	}
	return infoOf(in.Entry), nil
}

func (f driveFS) ReadAt(ctx context.Context, p string, v drive.Version, b []byte, off int64) (int, error) {
	pe, rest, err := f.at(p)
	if err != nil {
		return 0, err
	}
	if off >= v.Size {
		return 0, io.EOF
	}
	n := min(int64(len(b)), v.Size-off)
	resp, err := pe.get(ctx, "/api/raw?path="+url.QueryEscape(rest), map[string]string{"Range": fmt.Sprintf("bytes=%d-%d", off, off+n-1)})
	if err != nil {
		return 0, driveErr(err)
	}
	defer resp.Body.Close()
	switch resp.Status {
	case http.StatusPartialContent:
	case http.StatusRequestedRangeNotSatisfiable:
		return 0, drive.ErrChanged
	default:
		return 0, driveErr(&errStatus{resp.Status, ""})
	}
	// still the version asked for? the size is exact, the time to the second
	_, total, _ := strings.Cut(resp.Header["Content-Range"], "/")
	size, _ := strconv.ParseInt(total, 10, 64)
	if t, err := http.ParseTime(resp.Header["Last-Modified"]); size != v.Size || (err == nil && t.Unix() != time.UnixMilli(v.Mtime).Unix()) {
		return 0, drive.ErrChanged
	}
	got := 0
	for int64(got) < n {
		m, err := resp.Body.Read(b[got:n])
		if m > 0 {
			got += m
			drive.Progress(ctx)
		}
		if err == io.EOF && int64(got) == n {
			break
		}
		if err != nil {
			if ctx.Err() != nil {
				return got, ctx.Err()
			}
			return got, drive.ErrOffline
		}
	}
	return got, nil
}

func (f driveFS) Create(ctx context.Context, p string, r io.Reader, size int64, mtime time.Time) (drive.Info, error) {
	return f.upload(ctx, p, r, size, mtime, upTo{Conflict: "fail", ExpectSize: -1, ExpectMtime: -1})
}

func (f driveFS) Replace(ctx context.Context, p string, r io.Reader, size int64, mtime time.Time, expect drive.Version) (drive.Info, error) {
	return f.upload(ctx, p, r, size, mtime, upTo{Conflict: "overwrite", ExpectSize: expect.Size, ExpectMtime: expect.Mtime})
}

const driveAskFirst = 16 << 20 // from here on, a conflict is worth finding before everything is sent

// upload goes on where an earlier try stopped if r is a drive.Source. A try that fails
// leaves what has arrived over there for the next one.
func (f driveFS) upload(ctx context.Context, p string, r io.Reader, size int64, mtime time.Time, to upTo) (drive.Info, error) {
	pe, rest, err := f.at(p)
	if err != nil {
		return drive.Info{}, err
	}
	to.Dir, to.Name = path.Dir(rest), path.Base(rest)
	mine := drive.Version{Size: size, Mtime: mtime.UnixMilli()}
	src := &upSource{open: func(off int64) (io.Reader, error) {
		if s, ok := r.(io.Seeker); ok {
			_, err := s.Seek(off, io.SeekStart)
			return r, err
		} else if off > 0 {
			return nil, errUploadGone
		}
		return r, nil
	}}
	if s, ok := r.(drive.Source); ok {
		_ = json.Unmarshal(s.Note(), &src.mark)
		src.keep = func(m upMark) {
			var b []byte
			if m.ID != "" {
				b, _ = json.Marshal(m)
			}
			s.Keep(b)
		}
	}
	if src.mark.ID != "" && (src.mark.Size != size || src.mark.Mtime != mine.Mtime) {
		_ = pe.json(ctx, "DELETE", "/api/uploads/"+url.PathEscape(src.mark.ID), nil, nil)
		src.mark = upMark{}
	}
	src.mark.Size, src.mark.Mtime = size, mine.Mtime
	w := driveWire{f.c, pe.id}
	if size >= driveAskFirst && src.mark.ID == "" {
		switch i, err := f.Stat(ctx, p); {
		case err == nil && (to.ExpectSize < 0 || i.Dir):
			return drive.Info{}, drive.ErrExist
		case err == nil && (i.Size != to.ExpectSize || i.Mtime != to.ExpectMtime), errors.Is(err, drive.ErrNotExist) && to.ExpectSize >= 0:
			return drive.Info{}, drive.ErrChanged
		case err != nil && !errors.Is(err, drive.ErrNotExist):
			return drive.Info{}, err
		}
	}
	began := src.mark.ID == ""
	done, err := sendUp(ctx, w, src, to)
	if errors.Is(err, errUploadGone) { // in place already, and only the answer was lost?
		if i, serr := f.Stat(ctx, p); serr == nil && i.Version() == mine {
			return i, nil
		}
		if !began { // cleared away over there, or in another folder
			done, err = sendUp(ctx, w, src, to)
		}
	}
	if err != nil {
		return drive.Info{}, driveErr(err)
	}
	return drive.Info{Name: done.Name, Size: done.Size, Mtime: done.Mtime}, nil
}

// Forget is drive.Forgetter: the edit was changed or thrown away, so what was sent of it
// is of no use. If the device can't be told, it clears it away after a week.
func (f driveFS) Forget(ctx context.Context, p string, note []byte) {
	var m upMark
	if pe, _, err := f.at(p); err == nil && json.Unmarshal(note, &m) == nil && m.ID != "" {
		_ = pe.json(ctx, "DELETE", "/api/uploads/"+url.PathEscape(m.ID), nil, nil)
	}
}

type driveWire struct {
	c  *acct
	id string
}

func (w driveWire) ask(ctx context.Context, method, uri string, in, out any) error {
	pe, err := w.c.peer(w.id)
	if err == nil {
		actx, cancel := context.WithTimeout(ctx, askLimit(uri))
		err = pe.json(actx, method, uri, in, out)
		cancel()
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			err = errPeerOffline
		}
	}
	if err == nil {
		drive.Progress(ctx)
	}
	return err
}

func (w driveWire) put(ctx context.Context, uri string, body io.Reader, n int64, out any) error {
	return w.c.sendPiece(ctx, w.id, uri, &driveBody{ctx, body}, n, out)
}

func (w driveWire) old() *atomic.Bool { return w.c.oldUploads(w.id) }

// again gives a line that broke a moment to come back; the outbox waits for longer.
func (w driveWire) again(ctx context.Context, err error, try int) error {
	if try >= 3 || !lost(ctx, err) || !sleep(ctx, 300*time.Millisecond<<try) {
		return err
	}
	return nil
}

type driveBody struct {
	ctx context.Context
	r   io.Reader
}

func (p *driveBody) Seek(off int64, whence int) (int64, error) { return seekIn(p.r, off, whence) }

func (p *driveBody) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		drive.Progress(p.ctx)
	}
	return n, err
}

func (f driveFS) Mkdir(ctx context.Context, p string) (drive.Info, error) {
	pe, rest, err := f.at(p)
	if err != nil {
		return drive.Info{}, err
	}
	var e Entry
	if err := pe.json(ctx, "POST", "/api/fs/mkdir", map[string]any{"path": rest}, &e); err != nil {
		return drive.Info{}, driveErr(err)
	}
	return infoOf(e), nil
}

func (f driveFS) Rename(ctx context.Context, from, to string) error {
	pe, a, err := f.at(from)
	if err != nil {
		return err
	}
	pt, b, err := f.at(to)
	if err != nil {
		return err
	}
	if pe != pt {
		return drive.ErrCrossDevice
	}
	var out struct{ Job string }
	if err := pe.json(ctx, "POST", "/api/fs/move", map[string]string{"from": a, "to": b}, &out); err != nil {
		return driveErr(err)
	}
	// between two disks the owner copies in the background; the move isn't done before that is
	for out.Job != "" {
		var j job
		if err := pe.json(ctx, "GET", "/api/jobs/"+out.Job, nil, &j); err != nil {
			return driveErr(err)
		}
		switch j.State {
		case "done":
			return nil
		case "failed":
			return errors.New(j.Error)
		}
		drive.Progress(ctx)
		if !sleep(ctx, 500*time.Millisecond) {
			return ctx.Err()
		}
	}
	return nil
}

func (f driveFS) Remove(ctx context.Context, p string) error {
	pe, rest, err := f.at(p)
	if err != nil {
		return err
	}
	var res []struct {
		OK    bool
		Error string
		Code  int
	}
	if err := pe.json(ctx, "POST", "/api/fs/delete", map[string]any{"paths": []string{rest}}, &res); err != nil {
		return driveErr(err)
	}
	if len(res) == 1 && !res[0].OK {
		return driveErr(&errStatus{res[0].Code, res[0].Error})
	}
	return nil
}

func (f driveFS) Online(p string) (bool, time.Time) {
	dev, _, _ := strings.Cut(p, "/")
	id := f.deviceDirs()[dev]
	f.c.hurry() // whoever asks has something for it
	f.c.mu.Lock()
	defer f.c.mu.Unlock()
	d := f.c.devices[id]
	if pe := f.c.peers[id]; pe != nil && pe.near() {
		return true, time.Now()
	}
	if d == nil {
		return false, time.Time{}
	}
	return d.Online, time.Unix(d.LastSeen, 0)
}

const (
	changesAway  = 5 * time.Minute // when nobody is at this computer
	changesMost  = 2000            // in one answer; more than that is easier looked up again
	changesRest  = 3 * time.Minute // after everything had to be looked at
	changesSweep = 24 * time.Hour  // everything is looked at once a day, in case a change was missed
)

var changesEvery = 20 * time.Second // shorter in tests

// followed is how far a device's log of changes was read. It is kept, so that a restart
// or a device that was away doesn't mean asking for every known folder again.
type followed struct {
	ID    int64  `json:"id"` // the last change
	TS    int64  `json:"ts"` // and its time, by that device's clock
	Sweep int64  `json:"sweep"`
	Name  string `json:"name"` // the folder of the device then
}

func (f driveFS) followed(id string) (n followed) {
	if f.c.a != nil {
		_ = json.Unmarshal([]byte(f.c.a.st.get("drive_changes_"+id)), &n)
	}
	return n
}

func (f driveFS) follow(id string, n followed) {
	if f.c.a != nil {
		b, _ := json.Marshal(n)
		f.c.a.st.set("drive_changes_"+id, string(b))
	}
}

// news is what changed on a device since n. all means that it can't be told, or is too
// much: any folder may have changed.
func (f driveFS) news(ctx context.Context, dev string, n followed) (dirs map[string]bool, next followed, all bool, err error) {
	pe, _, err := f.at(dev)
	if err != nil {
		return nil, n, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var cs []Change
	found := false // where we were: all that is newer is in the answer too
	for _, limit := range []int{2, 20, changesMost} {
		// The newest first. Not "since" a time: its clock may have been set back.
		cs = nil
		if err = pe.json(ctx, "GET", fmt.Sprintf("/api/changes?limit=%d", limit), nil, &cs); err != nil {
			return nil, n, false, err
		}
		found = n.ID == 0 && len(cs) < limit || slices.ContainsFunc(cs, func(c Change) bool { return c.ID == n.ID && c.TS == n.TS })
		if found || len(cs) < limit || n.Sweep == 0 {
			break
		}
	}
	dirs, next = map[string]bool{}, n
	for _, c := range cs {
		if c.ID > n.ID {
			dirs[strings.TrimSuffix(dev+"/"+path.Dir(c.Path), "/.")] = true
		}
	}
	if len(cs) > 0 {
		next.ID, next.TS = cs[0].ID, cs[0].TS
	} else if n.ID != 0 {
		next = followed{Sweep: n.Sweep, Name: n.Name} // its log was started again
	}
	if !found || now()-n.Sweep > int64(changesSweep/time.Second) {
		next.Sweep = now()
		return nil, next, true, nil
	}
	return dirs, next, false, nil
}

// Changes reads each device's log of changes, and watches devices come and go.
func (f driveFS) Changes(ctx context.Context) <-chan string {
	out := make(chan string, 64)
	send := func(s string) {
		select {
		case out <- s:
		case <-ctx.Done():
		}
	}
	poke := make(chan struct{}, 1)
	f.c.mu.Lock()
	f.c.subs[poke] = true
	f.c.mu.Unlock()
	go func() {
		defer close(out)
		defer func() {
			f.c.mu.Lock()
			delete(f.c.subs, poke)
			f.c.mu.Unlock()
		}()
		was := map[string]string{}     // device folder -> its device
		on := map[string]bool{}        // by device
		read := map[string]time.Time{} // its log, by device
		last := map[string]followed{}
		done := map[string]func(){}
		for first := true; ; first = false {
			is := f.deviceDirs()
			if !first && !maps.Equal(is, was) {
				send("")
			}
			was = is
			for name, id := range is {
				o, _ := f.Online(name)
				if o != on[id] {
					on[id] = o
					delete(read, id) // what changed meanwhile, right away
					send(name + "/")
				}
				if !o {
					continue
				}
				n, ok := last[id]
				if !ok {
					n = f.followed(id)
				}
				if n.Name != name { // what is known below this name is another device's
					if n != (followed{}) {
						send(name)
					}
					n.Name = name
					last[id] = n
					f.follow(id, n)
				}
				if t, ok := read[id]; ok && (time.Since(t) < changesEvery*9/10 || time.Since(t) < changesAway && away()) {
					continue
				}
				dirs, next, all, err := f.news(ctx, name, n)
				read[id] = time.Now()
				if err != nil {
					continue
				}
				if all {
					send(name)
					if n.Sweep != 0 { // looking at everything takes a while, and more may be on its way
						read[id] = time.Now().Add(changesRest)
					}
				}
				for d := range dirs {
					send(d)
				}
				if keep := done[id]; keep != nil {
					keep() // the drive has had the time to write down what it was told then
					delete(done, id)
				}
				if next != n {
					last[id] = next
					done[id] = func() { f.follow(id, next) }
				}
			}
			if !sleepOr(ctx, changesEvery, poke) {
				return
			}
		}
	}()
	return out
}
