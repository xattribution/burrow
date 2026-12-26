package main

// A copy on this server of what a link to another device leads to, so that it also opens
// while the device is off. The copying itself is that of peerside.go, with "link" in the
// place of the device it goes to. What the library has already is used from there. The copy
// belongs to the link and goes with it.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// forLink as the device a copy goes to: To is "<link>/<name>" in the folder of copies.
const forLink = "link"

const keptSchema = `
CREATE TABLE IF NOT EXISTS kept (
  share_id TEXT NOT NULL,
  dir TEXT NOT NULL,
  name TEXT NOT NULL,
  lib TEXT NOT NULL,
  size INTEGER NOT NULL,
  mtime INTEGER NOT NULL,
  lib_mtime INTEGER NOT NULL,
  PRIMARY KEY(share_id, dir, name)
) WITHOUT ROWID;
`

var lookEvery = time.Minute // how often a visit may have a copy compared with the device

const copyAsk = 4 * time.Second // for a device's word on what there is a copy of

func (a *App) keptRoot() string {
	d, _ := filepath.Abs(filepath.Join(a.cfg.StateDir, "kept"))
	return d
}

// farTop is where a link's file or folder lies among the copies.
func farTop(s Share) string { return s.ID + "/" + path.Base(s.Path) }

// libFile is a file of the library that stands in for one of the copy's.
type libFile struct {
	fs.FileInfo
	name  string
	mtime int64
	lib   string
}

func (f libFile) Name() string       { return f.name }
func (f libFile) ModTime() time.Time { return time.UnixMilli(f.mtime) }

// keptSide is a link's copy as one end of a copy between devices.
type keptSide struct {
	a    *App
	s    Share
	from *peerSide
	had  func(int64) // told of what needn't be sent
}

func (a *App) keptSide(top string) (*keptSide, error) {
	id, _, _ := strings.Cut(top, "/")
	s, err := a.getShare(id)
	if err != nil || s.Device == "" || !s.Keep || a.shareState(&s) != "active" {
		return nil, stopCopy{errLinkEnded}
	}
	return &keptSide{a: a, s: s}, nil
}

// at is the place of rel on the disk. Only what belongs to the link has one.
func (k *keptSide) at(rel string) (string, error) {
	if c := cleanRel(rel); c != rel || !strings.HasPrefix(rel, k.s.ID+"/") {
		return "", errNotAllowed
	}
	return filepath.Join(k.a.keptRoot(), filepath.FromSlash(rel)), nil
}

func (k *keptSide) owner() *User { return k.a.shareOwner(k.s) }

// library is the file here that stands in for rel, if it is still the one it was.
func (k *keptSide) library(f libFile) (libFile, bool) {
	abs, rel, err := k.a.resolve(f.lib)
	if err != nil || !k.owner().can(rel, permShare) {
		return f, false
	}
	var size, mtime = f.FileInfo.(keptRow).size, f.FileInfo.(keptRow).libMtime
	fi, err := os.Stat(abs)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != size || mtimeMs(fi) != mtime {
		return f, false
	}
	f.FileInfo = fi
	return f, true
}

// keptRow is a row of the table until the file it names was looked at.
type keptRow struct {
	fs.FileInfo
	size, libMtime int64
}

func (k *keptSide) rows(dir, name string) (out []libFile) {
	q, args := `SELECT name,lib,size,mtime,lib_mtime FROM kept WHERE share_id=? AND dir=?`, []any{k.s.ID, dir}
	if name != "" {
		q, args = q+` AND name=?`, append(args, name)
	}
	rows, err := k.a.st.db.Query(q, args...)
	if err != nil {
		return nil
	}
	var all []libFile
	for rows.Next() {
		var f libFile
		var r keptRow
		if rows.Scan(&f.name, &f.lib, &r.size, &f.mtime, &r.libMtime) == nil {
			f.FileInfo = r
			all = append(all, f)
		}
	}
	rows.Close()
	for _, f := range all {
		if f, ok := k.library(f); ok {
			out = append(out, f)
		}
	}
	return out
}

func (k *keptSide) stat(_ context.Context, rel string) (fs.FileInfo, error) {
	at, err := k.at(rel)
	if err != nil {
		return nil, err
	}
	if l := k.rows(path.Dir(rel), path.Base(rel)); len(l) > 0 {
		return l[0], nil
	}
	fi, err := os.Lstat(at)
	if err == nil && !fi.IsDir() && !fi.Mode().IsRegular() {
		err = errNotAllowed
	}
	return fi, err
}

func (k *keptSide) list(_ context.Context, rel string) ([]fs.FileInfo, error) {
	at, err := k.at(rel)
	if err != nil {
		return nil, err
	}
	des, err := os.ReadDir(at)
	if err != nil {
		return nil, err
	}
	out := []fs.FileInfo{}
	for _, f := range k.rows(rel, "") {
		out = append(out, f)
	}
	for _, d := range des {
		if fi, err := d.Info(); err == nil && (fi.IsDir() || fi.Mode().IsRegular()) && !strings.HasPrefix(d.Name(), partPrefix) {
			out = append(out, fi)
		}
	}
	return out, nil
}

func (k *keptSide) open(context.Context, string, fs.FileInfo, int64) (io.ReadCloser, error) {
	return nil, errNotAllowed
}

func (k *keptSide) room(ctx context.Context, dir, name string) error {
	if _, err := k.stat(ctx, dir+"/"+name); err == nil {
		return errExists
	}
	return nil
}

func (k *keptSide) mkdir(_ context.Context, rel string) error {
	at, err := k.at(rel)
	if err != nil {
		return err
	}
	return os.MkdirAll(at, 0o750)
}

func (k *keptSide) put(ctx context.Context, rel string, src *upSource, fi fs.FileInfo) error {
	at, err := k.at(rel)
	if err != nil {
		return err
	}
	if s, err := k.a.getShare(k.s.ID); err != nil || !s.Keep { // it ended meanwhile
		return stopCopy{errLinkEnded}
	}
	if err := os.MkdirAll(filepath.Dir(at), 0o750); err != nil {
		return err
	}
	if k.from != nil && k.a.useSame(k.owner(), k.s.ID, rel, "", fi, func() (string, error) {
		var out struct{ SHA256 string }
		there := k.s.Path + strings.TrimPrefix(rel, farTop(k.s))
		_, err := k.from.ask(ctx, "GET", "/api/sync/hash?path="+urlQ(there), nil, &out)
		return out.SHA256, err
	}) {
		if k.had != nil {
			k.had(fi.Size())
		}
		return nil
	}
	part := filepath.Join(filepath.Dir(at), partPrefix+sha(fmt.Sprintf("%s|%d|%d", rel, fi.Size(), mtimeMs(fi)))[:32])
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_APPEND|oNoFollow, 0o640)
	if err != nil {
		return err
	}
	defer f.Close()
	is, err := f.Stat() // what an earlier try left
	if err != nil {
		return err
	}
	off := is.Size()
	if off > fi.Size() {
		off = 0
		if err := f.Truncate(0); err != nil {
			return err
		}
	}
	if err := k.a.checkSpaceAt(filepath.Dir(at), fi.Size()-off); err != nil {
		return err
	}
	if k.had != nil && off > 0 {
		k.had(off)
	}
	r, err := src.open(off)
	if err != nil {
		return err
	}
	bp := copyBufs.Get().(*[]byte)
	n, err := io.CopyBuffer(struct{ io.Writer }{f}, r, *bp)
	copyBufs.Put(bp)
	if err == nil && off+n != fi.Size() {
		err = errCopyChanged
	}
	if err == nil {
		err = f.Close()
	}
	if err != nil {
		if errors.Is(err, errCopyChanged) {
			_ = os.Remove(part)
		}
		return err
	}
	_ = os.Chtimes(part, fi.ModTime(), fi.ModTime())
	return taken(renameNoReplace(part, at))
}

// useSame looks for the file fi among those the owner has here and may share, and makes it
// stand in for rel in the copy of the link id. name limits it to files called that. sum is
// only asked when there is one of the same size.
func (a *App) useSame(owner *User, id, rel, name string, fi fs.FileInfo, sum func() (string, error)) bool {
	if fi.Size() == 0 || owner == nil {
		return false
	}
	want := ""
	for _, lib := range a.sameSize(owner, fi.Size(), cmp.Or(name, path.Base(rel)), name != "") {
		abs, _, err := a.resolve(lib)
		if err != nil {
			continue
		}
		is, err := os.Stat(abs)
		if err != nil || is.Size() != fi.Size() {
			continue
		}
		if want == "" {
			if want, err = sum(); err != nil || want == "" {
				return false
			}
		}
		got, err := a.fileHash(abs, lib, is)
		if err != nil || got != strings.ToLower(want) {
			continue
		}
		_, err = a.st.exec(`INSERT OR REPLACE INTO kept(share_id,dir,name,lib,size,mtime,lib_mtime) VALUES(?,?,?,?,?,?,?)`, id, path.Dir(rel), path.Base(rel), lib, fi.Size(), mtimeMs(fi), mtimeMs(is))
		return err == nil
	}
	return false
}

// sameSize lists files here of that size, first those with that name. A few are enough: the
// rest is a sum to work out for each.
func (a *App) sameSize(owner *User, size int64, name string, only bool) (out []string) {
	for _, p := range a.strs(`SELECT path FROM files WHERE size=? AND is_dir=0 AND (name=? OR NOT ?) ORDER BY name<>? LIMIT 50`, size, name, only, name) {
		if len(out) < 4 && owner.can(p, permShare) {
			out = append(out, p)
		}
	}
	return out
}

// ---- making and ending it ----

// keep starts the copy of a link, or lets it fetch what it lacks.
func (a *App) keep(s Share) error {
	if s.Pushed || !s.Keep || s.Device == "" {
		return nil
	}
	c := a.acctOf(s.OwnerID)
	if c == nil {
		return errPeerGone
	}
	if _, busy := a.visits.keeps.LoadOrStore(s.ID, true); busy {
		return nil
	}
	defer a.visits.keeps.Delete(s.ID)
	if c.keeping(s.ID) != nil {
		return nil
	}
	for _, j := range c.copies.snapshot(&User{ID: s.OwnerID}, "") { // one that failed is over once another begins
		if j.ToDevice == forLink && strings.HasPrefix(j.To, s.ID+"/") {
			c.copies.end(j.ID)
		}
	}
	ctx, cancel := context.WithTimeout(c.life, time.Minute)
	defer cancel()
	_, err := c.startCopy(ctx, copyPlace{s.Device, s.Path}, copyPlace{forLink, farTop(s)}, true)
	if errors.Is(err, errExists) { // a file that is there
		a.keptWhole(s.ID)
		return nil
	}
	return err
}

// keeping is the copy under way for a link, nil if there is none.
func (c *acct) keeping(id string) *job {
	for _, j := range c.copies.snapshot(&User{ID: c.person()}, "") {
		if j.ToDevice == forLink && strings.HasPrefix(j.To, id+"/") && j.Ended == 0 {
			return &j
		}
	}
	return nil
}

func (a *App) keptWhole(id string) {
	_, _ = a.st.exec(`UPDATE shares SET keep=2 WHERE id=? AND keep=1`, id)
}

// keptEnded takes note of how a copy for a link ended.
func (r *copyRun) keptEnded(err error) {
	id, _, _ := strings.Cut(r.j.To, "/")
	switch {
	case putOff(r.ctx):
	case errors.Is(context.Cause(r.ctx), errCopyEnded): // someone doesn't want it
		if s, err := r.c.a.getShare(id); err == nil && s.Keep {
			_, _ = r.c.a.st.exec(`UPDATE shares SET keep=0 WHERE id=?`, id)
			r.c.a.dropKept(s)
		}
	case err == nil && len(r.j.Problems) == 0:
		r.c.a.keptWhole(id)
	}
}

// copyState is what the owner reads of a copy that isn't whole.
func (a *App) copyState(s Share) (state, why string) {
	c := a.acctOf(s.OwnerID)
	if c == nil {
		return "", ""
	}
	for _, j := range c.copies.snapshot(&User{ID: s.OwnerID}, "") {
		if j.ToDevice != forLink || !strings.HasPrefix(j.To, s.ID+"/") {
			continue
		}
		if j.Ended == 0 {
			return "copying", ""
		}
		if j.Error == "" && len(j.Problems) > 0 {
			j.Error = j.Problems[0].Error
		}
		return "failed", j.Error
	}
	return "waiting", ""
}

// dropKept deletes a link's copy. Files of the library that stood in for some of it stay.
func (a *App) dropKept(s Share) {
	if c := a.acctOf(s.OwnerID); c != nil {
		if j := c.keeping(s.ID); j != nil {
			c.dropPaused(j.ID)
			c.copies.end(j.ID)
		}
	}
	dir := filepath.Join(a.keptRoot(), s.ID)
	if s.ID != "" && filepath.Dir(dir) == a.keptRoot() {
		_ = os.RemoveAll(dir)
	}
	_, _ = a.st.exec(`DELETE FROM kept WHERE share_id=?`, s.ID)
	in := quickPrefix + s.ID + "/"
	_, _ = a.st.exec(`DELETE FROM uploads WHERE dir=? OR substr(dir,1,?)=?`, quickPrefix+s.ID, len(in), in) // not LIKE: a name can have _ in it
}

// sweepKept deletes the copies of links that ended or were turned off. When such a link is
// turned on again, it is copied again; what a phone had sent is gone then.
func (a *App) sweepKept() {
	des, _ := os.ReadDir(a.keptRoot())
	ids := a.strs(`SELECT DISTINCT share_id FROM kept`)
	for _, d := range des {
		ids = append(ids, d.Name())
	}
	slices.Sort(ids)
	for _, id := range slices.Compact(ids) {
		s, err := a.getShare(id)
		if err != nil {
			s = Share{ID: id}
		} else if st := a.shareState(&s); st == "active" || st == "used-up" || st == "unavailable" && a.stillFar(s) {
			continue
		}
		a.dropKept(s)
		_, _ = a.st.exec(`UPDATE shares SET keep=1 WHERE id=? AND keep=2 AND pushed=0`, id)
		_, _ = a.st.exec(`UPDATE shares SET gone=1 WHERE id=? AND pushed=1`, id)
	}
}

// stillFar: only the account isn't ready right now, as at the start.
func (a *App) stillFar(s Share) bool {
	c := a.acctOf(s.OwnerID)
	if c == nil {
		return true
	}
	rs, _, ok := c.ready()
	return !ok || rs.Has(s.Device)
}

// lookAgain compares a link's copy with the device, or asks whether what was gone is back,
// a while after the last time.
func (a *App) lookAgain(s Share) {
	if s.Pushed || !s.Keep && !s.gone || !a.lookDue(s.ID) {
		return
	}
	a.compare(s)
}

// stillShared asks the device, a while after the last time, whether the link may still show
// what is at sub, before the copy here does. While it is off its last answer counts.
func (a *App) stillShared(ctx context.Context, s Share, sub string) bool {
	if s.Pushed || !a.lookDue(s.ID) {
		return true
	}
	c := a.acctOf(s.OwnerID)
	p, err := c.peer(s.Device)
	if err != nil || !p.isOn() {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, copyAsk)
	defer cancel()
	_, err = c.askLink(ctx, s.Device, s.Path, sub)
	no := errors.Is(err, errNotShared)
	if no && sub != "" { // whoever asks next doesn't get it either: all of it is gone, or this is
		if _, err = c.askLink(ctx, s.Device, s.Path, ""); !errors.Is(err, errNotShared) {
			_ = (&keptSide{a: a, s: s}).remove(farTop(s) + "/" + sub)
		}
	}
	if errors.Is(err, errNotShared) {
		a.setGone(&s, true)
	}
	a.compare(s)
	return !no
}

// lookDue says whether it is time to look at a link's device again, and that it is done now.
func (a *App) lookDue(id string) bool {
	a.visits.mu.Lock()
	defer a.visits.mu.Unlock()
	if a.visits.seen == nil {
		a.visits.seen = map[string]time.Time{}
	}
	if time.Since(a.visits.seen[id]) < lookEvery {
		return false
	}
	for id, at := range a.visits.seen {
		if time.Since(at) > lookEvery {
			delete(a.visits.seen, id)
		}
	}
	a.visits.seen[id] = time.Now()
	return true
}

// compare brings a link's copy up to what the device has now, in the background.
func (a *App) compare(s Share) {
	c := a.acctOf(s.OwnerID)
	if c == nil {
		return
	}
	c.work.Add(1)
	go func() {
		defer c.work.Done()
		ctx, cancel := context.WithTimeout(c.life, 5*time.Minute)
		defer cancel()
		_, err := c.askLink(ctx, s.Device, s.Path, "")
		if err != nil && !errors.Is(err, errNotShared) {
			return
		}
		if a.setGone(&s, err != nil); err != nil || !s.Keep || c.keeping(s.ID) != nil {
			return
		}
		from, err := c.peerSide(s.Device)
		if err != nil {
			return
		}
		from.link = s.Path
		k := &keptSide{a: a, s: s}
		if lacks, err := k.prune(ctx, from, s.Path, farTop(s)); err == nil && (lacks || !s.whole) {
			_ = a.keep(s)
		}
	}()
}

// prune takes out of the copy at what the device has no more, or in another version, and
// says whether something is missing then.
func (k *keptSide) prune(ctx context.Context, src *peerSide, from, at string) (lacks bool, err error) {
	is, err := src.stat(ctx, from)
	if err != nil {
		return false, err
	}
	have, err := k.stat(ctx, at)
	if err != nil {
		return true, nil
	}
	if is.IsDir() != have.IsDir() || !is.IsDir() && !sameVersion(is, have) {
		return true, k.remove(at)
	}
	if !is.IsDir() {
		return false, nil
	}
	theirs, err := src.list(ctx, from)
	if err != nil {
		return false, err
	}
	ours, err := k.list(ctx, at)
	if err != nil {
		return false, err
	}
	there := map[string]fs.FileInfo{}
	for _, fi := range theirs {
		there[fi.Name()] = fi
	}
	left := len(theirs)
	for _, fi := range ours {
		t := there[fi.Name()]
		switch {
		case t == nil || t.IsDir() != fi.IsDir() || !t.IsDir() && !sameVersion(t, fi):
			if err := k.remove(at + "/" + fi.Name()); err != nil {
				return true, err
			}
			continue
		case t.IsDir():
			more, err := k.prune(ctx, src, from+"/"+fi.Name(), at+"/"+fi.Name())
			if err != nil {
				return true, err
			}
			lacks = lacks || more
		}
		left--
	}
	return lacks || left > 0, nil
}

func (k *keptSide) remove(rel string) error {
	at, err := k.at(rel)
	if err != nil {
		return err
	}
	_, _ = k.a.st.exec(`DELETE FROM kept WHERE share_id=? AND (dir=? AND name=? OR dir=? OR substr(dir,1,?)=?)`, k.s.ID, path.Dir(rel), path.Base(rel), rel, len([]rune(rel))+1, rel+"/")
	return os.RemoveAll(at)
}

// ---- showing it ----

// serveKept answers a visitor from the copy, and says whether it could.
func (a *App) serveKept(w http.ResponseWriter, r *http.Request, s Share, action, sub string) bool {
	if sub != "" && !s.IsDir {
		return false
	}
	k, at := &keptSide{a: a, s: s}, strings.TrimSuffix(farTop(s)+"/"+sub, "/")
	for _, seg := range strings.Split(sub, "/") {
		if seg != "" && a.idx.excluded(seg) {
			return false
		}
	}
	fi, err := k.stat(r.Context(), at)
	if err != nil {
		return false
	}
	switch action {
	case "":
		pg := linkPage{Entry: entryFromInfo(cmp.Or(sub, fi.Name()), fi)}
		dir := ""
		if fi.IsDir() {
			dir = sub
		} else {
			at, dir = path.Dir(at), cleanRel(path.Dir(sub))
		}
		if fi.IsDir() || sub != "" {
			all, err := k.list(r.Context(), at)
			if err != nil {
				return false
			}
			for _, f := range all {
				if !a.idx.excluded(f.Name()) {
					pg.Entries = append(pg.Entries, entryFromInfo(strings.TrimPrefix(dir+"/"+f.Name(), "/"), f))
				}
			}
			sortEntries(pg.Entries)
		}
		if sub == "" && r.Method != http.MethodHead {
			a.logShare(r, s.ID, "view", "")
		}
		a.renderShare(w, http.StatusOK, a.pageOf(s, sub, pg))
	case "zip":
		if !fi.IsDir() {
			return false
		}
		if !a.countDownload(s) {
			a.renderShare(w, http.StatusGone, sharePage{S: s, State: "used-up", Title: s.Label})
			return true
		}
		a.logShare(r, s.ID, "zip", sub)
		var srcs []zipSource
		k.each(at, path.Base(at), func(abs, name string) { srcs = append(srcs, zipSource{Abs: abs, Name: name}) })
		a.streamZipMany(w, path.Base(at), srcs, nil)
	case "thumb":
		if fi.IsDir() {
			return false
		}
		a.serveThumb(w, r, k.abs(at, fi), fi)
	default:
		if fi.IsDir() {
			httpErr(w, 400, "use zip for folders")
			return true
		}
		if a.gateDownload(w, r, s, sub, action == "dl") {
			a.serveFile(w, r, k.abs(at, fi), fi, action == "dl")
		}
	}
	return true
}

// abs is where the bytes of rel are.
func (k *keptSide) abs(rel string, fi fs.FileInfo) string {
	if f, ok := fi.(libFile); ok {
		abs, _, _ := k.a.resolve(f.lib)
		return abs
	}
	at, _ := k.at(rel)
	return at
}

func (k *keptSide) each(rel, name string, do func(abs, name string)) {
	all, _ := k.list(context.Background(), rel)
	for _, fi := range all {
		switch {
		case k.a.idx.excluded(fi.Name()):
		case fi.IsDir():
			k.each(rel+"/"+fi.Name(), name+"/"+fi.Name(), do)
		default:
			do(k.abs(rel+"/"+fi.Name(), fi), name+"/"+fi.Name())
		}
	}
}

// ---- what a phone sends ----

// newPushed is a link to something on a device that offers no files to others, like a phone.
// Only that device can make it, and it sends what the link leads to.
func (a *App) newPushed(r *http.Request, in *ShareInput) error {
	var acct string
	_ = a.st.db.QueryRow(`SELECT acct FROM devices WHERE id=?`, authOf(r).deviceID).Scan(&acct)
	if acct == "" || acct != in.Device {
		return errNotAllowed
	}
	if a.validName(path.Base(in.Path)) != nil {
		return errBadName
	}
	in.Keep = true
	return nil
}

// pushTo is quickTarget for a link that a phone fills: dir is "<link>" or a folder in it.
func (a *App) pushTo(s Share, dir string) (string, error) {
	sub := strings.TrimPrefix(dir, s.ID)
	top := path.Base(s.Path)
	if sub != "" && (cleanRel(sub) != sub[1:] || !s.IsDir || sub != "/"+top && !strings.HasPrefix(sub, "/"+top+"/")) || sub == "" && s.IsDir {
		return "", errNotAllowed
	}
	for _, seg := range strings.Split(strings.TrimPrefix(sub, "/"), "/") {
		if seg != "" && a.validName(seg) != nil {
			return "", errBadName
		}
	}
	abs := filepath.Join(a.keptRoot(), filepath.FromSlash(dir))
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return "", errors.New("could not make room for the file")
	}
	return abs, nil
}

// apiShareHave says of a file that a phone is about to send for a link whether that is
// needed. Without a sum the answer can be that one is wanted: working it out takes a while.
func (a *App) apiShareHave(w http.ResponseWriter, r *http.Request) {
	u := userOf(r)
	var in struct {
		Dir, Name   string
		Size, Mtime int64
		SHA256      string
	}
	if readJSON(r, &in) != nil || in.Size < 0 {
		httpErr(w, 400, "bad request")
		return
	}
	s, err := a.ownedShare(u, r.PathValue("id"))
	if err != nil || !s.Pushed || s.OwnerID != u.ID || a.shareState(&s) != "active" {
		httpErr(w, 404, "share not found")
		return
	}
	dir := strings.TrimPrefix(in.Dir, quickPrefix)
	if ok := dir == s.ID || strings.HasPrefix(dir, s.ID+"/"); ok {
		_, err = a.pushTo(s, dir)
	} else {
		err = errNotAllowed
	}
	if err != nil || a.validName(in.Name) != nil {
		httpErr(w, 400, "bad request")
		return
	}
	out := map[string]bool{"have": false, "sum": false}
	fi := peerFile{remoteInfo{Entry{Name: in.Name, Size: in.Size, Ms: in.Mtime}}}
	if is, err := (&keptSide{a: a, s: s}).stat(r.Context(), dir+"/"+in.Name); err == nil && !is.IsDir() && sameVersion(is, fi) {
		out["have"] = true // from before the connection broke
	} else if in.SHA256 == "" {
		out["sum"] = in.Size > 0 && len(a.sameSize(u, in.Size, in.Name, false)) > 0
	} else {
		out["have"] = a.useSame(u, s.ID, dir+"/"+in.Name, "", fi, func() (string, error) { return in.SHA256, nil })
	}
	writeJSON(w, out)
}

// keepAsSaid begins or ends a copy after the owner changed something, also when the change
// is that a link without its copy is on again.
func (a *App) keepAsSaid(id string, want *bool) {
	s, err := a.getShare(id)
	if err != nil || s.Pushed {
		return
	}
	switch {
	case want != nil && *want && !s.Keep:
		_, _ = a.st.exec(`UPDATE shares SET keep=1 WHERE id=?`, id)
		s.Keep = true
	case want != nil && !*want && s.Keep:
		_, _ = a.st.exec(`UPDATE shares SET keep=0 WHERE id=?`, id)
		a.dropKept(s)
		return
	}
	if s.Keep && !s.whole && a.shareState(&s) == "active" {
		go func() { _ = a.keep(s) }()
	}
}
