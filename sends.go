package main

// Sends: whole folders from a browser. The page behind a link that takes files, the
// app and the web UI all use it, through the same requests (web/send.js).
//
// The page first lists what it has: path, size and date of every file. Burrow answers
// what is there already, so the same folder dropped again, in any browser, at any
// address, days later, goes on where it stopped. Nothing depends on what the browser
// remembers: a file is known by where it goes, its path, its size and its date.
//
// A file is taken in blocks of 8 MB, several at a time and in any order. Each block is
// checked against the page's SHA-256 before it counts. A block may come in several
// requests, as small as something on the way demands, and the bytes of one that breaks
// off are kept. Small files come many to a request. A file gets its name only once all
// of it arrived, was checked and is on the disk.

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"burrow/internal/receive"
)

const sendSchema = `
CREATE TABLE IF NOT EXISTS sends (
  id TEXT PRIMARY KEY,
  scope TEXT NOT NULL,
  root TEXT NOT NULL,
  who TEXT NOT NULL DEFAULT '',
  files INTEGER NOT NULL DEFAULT 0,
  bytes INTEGER NOT NULL DEFAULT 0,
  done INTEGER NOT NULL DEFAULT 0,
  note TEXT NOT NULL DEFAULT '{}',
  created INTEGER NOT NULL,
  updated INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS sends_scope ON sends(scope, updated);
CREATE TABLE IF NOT EXISTS send_files (
  id TEXT PRIMARY KEY,
  send TEXT NOT NULL,
  scope TEXT NOT NULL,
  path TEXT NOT NULL,
  size INTEGER NOT NULL,
  mtime INTEGER NOT NULL,
  got INTEGER NOT NULL DEFAULT 0,
  done INTEGER NOT NULL DEFAULT 0,
  saved TEXT NOT NULL DEFAULT '',
  updated INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS send_files_what ON send_files(scope, path, size, mtime);
CREATE INDEX IF NOT EXISTS send_files_send ON send_files(send, done);
CREATE TABLE IF NOT EXISTS send_blocks (
  file TEXT NOT NULL,
  n INTEGER NOT NULL,
  off INTEGER NOT NULL,
  state BLOB,
  ok INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(file, n)
) WITHOUT ROWID;
`

const (
	sendBlock    = 8 << 20
	sendListMax  = 2000    // files per request
	sendFilesMax = 1 << 20 // files a link or folder may have on record
	sendCompare  = 256 << 20
	sendHold     = 24 * 3600 // how long an idle send still holds its room on the disk
	sendForget   = 90 * 24 * time.Hour
)

// sendDest is where a send goes: a link's upload folder, or a folder of the library.
type sendDest struct {
	scope string
	root  string                           // unfinished files wait here
	keep  func(p string) (string, error)   // p as it will be stored
	place func(dir string) (string, error) // makes a folder below root and returns where it is
	limit int64                            // per file; 0 is none
	total int64                            // all files together; 0 is none
	share *Share                           // to note what arrived, when someone else sent it
	after func(dirs map[string]bool)       // files were added to these folders
}

type sendFile struct {
	ID, Send, Path, Saved string
	Size, Mtime, Got      int64
	Done                  bool
}

func (a *App) shareDest(s Share, visitor bool) *sendDest {
	d := &sendDest{scope: "s/" + s.ID, root: a.uploadDir(s), keep: keepPath, after: func(map[string]bool) {}}
	if visitor {
		d.limit, d.share = a.maxUploadBytes(), &s
		if a.netspline() {
			d.keep = func(p string) (string, error) {
				segs := strings.Split(p, "/")
				for i := range segs {
					segs[i] = strangersName(segs[i])
				}
				return keepPath(strings.Join(segs, "/"))
			}
		}
	}
	if s.Mode == "drop" {
		d.total = s.maxDrop
		if s.InLibrary {
			d.after = func(dirs map[string]bool) {
				for sub := range dirs {
					a.idx.Touch(strings.TrimSuffix(s.Path+"/"+sub, "/"))
				}
			}
		}
		if s.Sort == "day" {
			keep := d.keep
			d.keep = func(p string) (string, error) {
				p, err := keep(p)
				return time.Now().Format("2006-01-02") + "/" + p, err
			}
		}
	}
	made := map[string]string{}
	d.place = func(dir string) (string, error) {
		if abs := made[dir]; abs != "" {
			return abs, nil
		}
		abs := filepath.Join(d.root, filepath.FromSlash(dir))
		if err := os.MkdirAll(abs, 0o775); err != nil {
			return "", errors.New("could not make the folder " + dir)
		}
		// a link someone put into the upload folder must not lead a sender out of it
		root, err1 := filepath.EvalSymlinks(d.root)
		real, err2 := filepath.EvalSymlinks(abs)
		if err1 != nil || err2 != nil || (real != root && !strings.HasPrefix(real, root+string(os.PathSeparator))) {
			return "", errNotAllowed
		}
		made[dir] = abs
		return abs, nil
	}
	return d
}

// keepPath is where a visitor's file goes: every part of its path made a safe name.
func keepPath(p string) (string, error) {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		if s == "" || s == "." || s == ".." {
			return "", errBadName
		}
		dot := ""
		if len(segs) > 1 && strings.HasPrefix(s, ".") && !strings.HasPrefix(strings.ToLower(s), ".burrow-") {
			dot = "." // part of a folder that would be incomplete without it
		}
		s = dot + safeFileName(s)
		if !osNameOK(s) {
			s = strings.TrimRight(s, ". ") + "_"
		}
		segs[i] = s
	}
	return strings.Join(segs, "/"), nil
}

var errOldUploads = errors.New("this folder takes files one at a time")

// userDest is a folder in the library, with the rights of u.
func (a *App) userDest(u *User, dir string) (*sendDest, error) {
	if _, quick, _ := a.quickTarget(u, dir); quick {
		return nil, errOldUploads
	}
	if _, _, remote := a.remoteOf(dir); remote {
		return nil, errOldUploads
	}
	abs, rel, err := a.writableDir(u, dir)
	if err != nil {
		return nil, err
	}
	d := &sendDest{scope: fmt.Sprintf("u/%d/%s", u.ID, rel), root: abs}
	d.keep = func(p string) (string, error) {
		for _, s := range strings.Split(p, "/") {
			if err := a.validName(s); err != nil {
				return "", err
			}
		}
		if !u.can(rel+"/"+p, permWrite) {
			return "", errNoWrite
		}
		return p, nil
	}
	made := map[string]string{}
	d.place = func(sub string) (string, error) {
		if abs := made[sub]; abs != "" {
			return abs, nil
		}
		if sub != "" {
			if _, err := a.mkdir(u, rel+"/"+sub, true); err != nil {
				return "", err
			}
		}
		abs, _, err := a.writableDir(u, strings.TrimSuffix(rel+"/"+sub, "/"))
		made[sub] = abs
		return abs, err
	}
	d.after = func(dirs map[string]bool) {
		for sub := range dirs {
			a.idx.Touch(strings.TrimSuffix(rel+"/"+sub, "/"))
		}
	}
	return d, nil
}

// apiSend takes the requests of a signed-in person; a link's page makes the same
// ones under /s/<id>/send-….
func (a *App) apiSend(w http.ResponseWriter, r *http.Request) {
	d, err := a.userDest(userOf(r), r.URL.Query().Get("dir"))
	if errors.Is(err, errOldUploads) {
		httpErr(w, http.StatusNotImplemented, err.Error())
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	a.handleFolderSend(w, r, d, r.PathValue("action"))
}

// apiOwnerSend lets an admin add files to a shared folder.
func (a *App) apiOwnerSend(w http.ResponseWriter, r *http.Request) {
	if !userOf(r).Admin {
		httpErr(w, 403, errAdminsOnly.Error())
		return
	}
	if s, ok := a.collectionOr404(w, r); ok {
		a.handleFolderSend(w, r, a.shareDest(s, false), r.PathValue("action"))
	}
}

func (a *App) handleFolderSend(w http.ResponseWriter, r *http.Request, d *sendDest, action string) {
	h, ok := map[string]struct {
		method string
		do     func(http.ResponseWriter, *http.Request, *sendDest) error
	}{
		"list":   {http.MethodPost, a.sendList},
		"state":  {http.MethodGet, a.sendState},
		"piece":  {http.MethodPut, a.sendPiece},
		"bundle": {http.MethodPost, a.sendBundle},
		"check":  {http.MethodPost, a.sendCheck},
		"cancel": {http.MethodPost, a.sendCancel},
		"probe":  {http.MethodPost, a.sendProbe},
	}[action]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method != h.method {
		httpErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if d.share != nil {
		a.splitLines(w, r)
	}
	if err := h.do(w, r, d); err != nil {
		code := http.StatusBadRequest
		switch {
		case errors.Is(err, errNoSpace):
			code = http.StatusInsufficientStorage
		case errors.Is(err, errSendGone):
			code = http.StatusNotFound
		case errors.Is(err, errSendWrite):
			code = http.StatusInternalServerError
		}
		httpErr(w, code, err.Error())
	}
}

var (
	errSendGone  = errors.New("not on the list; list it again")
	errSendWrite = errors.New("could not write")
	errSendBody  = errors.New("bad request")
)

const sendFileCols = `id,send,path,saved,size,mtime,got,done`

func (a *App) sendFileBy(where string, args ...any) (*sendFile, bool) {
	f := &sendFile{}
	err := a.st.db.QueryRow(`SELECT `+sendFileCols+` FROM send_files WHERE `+where, args...).Scan(&f.ID, &f.Send, &f.Path, &f.Saved, &f.Size, &f.Mtime, &f.Got, &f.Done)
	return f, err == nil
}

func (d *sendDest) part(id string) string { return filepath.Join(d.root, partName(id)) }

// tx runs fn as the one writer.
func (a *App) tx(fn func(*sql.Tx) error) error {
	a.st.wmu.Lock()
	defer a.st.wmu.Unlock()
	t, err := a.st.db.Begin()
	if err != nil {
		return err
	}
	if err = fn(t); err == nil {
		err = t.Commit()
	}
	if err != nil {
		_ = t.Rollback()
	}
	return err
}

// resetSendFile forgets what arrived of a file.
func (a *App) resetSendFile(d *sendDest, id string) {
	_ = os.Remove(d.part(id))
	_ = a.tx(func(t *sql.Tx) error {
		_, _ = t.Exec(`DELETE FROM send_blocks WHERE file=?`, id)
		_, err := t.Exec(`UPDATE send_files SET got=0, done=0, saved='', dir='' WHERE id=?`, id)
		return err
	})
}

type sendItem struct {
	Path  string `json:"p"`
	Size  int64  `json:"s"`
	Mtime int64  `json:"m"`             // milliseconds
	Was   string `json:"was,omitempty"` // its id before it changed on the sender's side
	Old   string `json:"old,omitempty"` // an upload the page before this one began (dropup.go)
}

type sendAnswer struct {
	ID      string `json:"id,omitempty"`
	Got     int64  `json:"got,omitempty"`
	Done    bool   `json:"done,omitempty"`
	Saved   string `json:"saved,omitempty"`
	Changed bool   `json:"changed,omitempty"` // a different version had begun to arrive
	Hidden  bool   `json:"hidden,omitempty"`  // left out: Settings hides names like that
	Error   string `json:"error,omitempty"`
}

// sendList takes a part of the list and says what is there already. With the last part
// the room for everything still missing is checked, and held from then on.
func (a *App) sendList(w http.ResponseWriter, r *http.Request, d *sendDest) error {
	var in struct {
		Send  string     `json:"send"`
		Who   string     `json:"who"`
		Files int64      `json:"files"` // of the whole send, with the ones the page couldn't read
		Bytes int64      `json:"bytes"`
		Items []sendItem `json:"items"`
		Dirs  []string   `json:"dirs"` // empty folders
		Last  bool       `json:"last"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&in) != nil || len(in.Items) > sendListMax || len(in.Dirs) > sendListMax || in.Files < 0 || in.Bytes < 0 {
		return errSendBody
	}
	var n int64
	if in.Send != "" && a.st.db.QueryRow(`SELECT count(*) FROM sends WHERE id=? AND scope=?`, in.Send, d.scope).Scan(&n) == nil && n == 0 {
		in.Send = "" // forgotten in the meantime
	}
	_ = a.st.db.QueryRow(`SELECT count(*) FROM send_files WHERE scope=?`, d.scope).Scan(&n)
	if n+int64(len(in.Items)) > sendFilesMax {
		return errors.New("that is more files than Burrow keeps track of; send them as a .zip")
	}
	if err := os.MkdirAll(d.root, 0o775); err != nil {
		return errors.New("upload folder unavailable")
	}
	if in.Send == "" {
		in.Send = randSlug(16)
		if _, err := a.st.exec(`INSERT INTO sends(id,scope,root,who,created,updated) VALUES(?,?,?,?,?,?)`, in.Send, d.scope, d.root, trunc(in.Who, 64), now(), now()); err != nil {
			return errSendWrite
		}
	}
	out := make([]sendAnswer, len(in.Items))
	var add []int
	for i, it := range in.Items {
		o := &out[i]
		if it.Size < 0 || len(it.Path) > 4096 || strings.Count(it.Path, "/") > 100 || !utf8.ValidString(it.Path) {
			o.Error = errBadName.Error()
			continue
		}
		if _, err := d.keep(it.Path); err != nil {
			o.Error, o.Hidden = err.Error(), errors.Is(err, errHiddenName)
			continue
		}
		if d.limit > 0 && it.Size > d.limit {
			o.Error = "over the " + humanSize(d.limit) + " limit"
			continue
		}
		if g, ok := a.sendFileBy(`id=? AND scope=? AND path=?`, it.Was, d.scope, it.Path); ok && (g.Size != it.Size || g.Mtime != it.Mtime) {
			a.dropSendFile(d, g.ID)
		}
		f, ok := a.sendFileBy(`scope=? AND path=? AND size=? AND mtime=?`, d.scope, it.Path, it.Size, it.Mtime)
		if !ok {
			add = append(add, i)
			o.ID = randSlug(16)
			// an older version that had begun to arrive from the same browser
			if g, ok := a.sendFileBy(`scope=? AND path=? AND done=0 AND got>0 AND send IN (SELECT id FROM sends WHERE who=? AND who<>'')`, d.scope, it.Path, in.Who); ok {
				a.dropSendFile(d, g.ID)
				o.Changed = true
			}
			continue
		}
		if f.Done && !a.stillArrived(d, f) || !f.Done && f.Got > 0 && !isFile(d.part(f.ID)) {
			a.resetSendFile(d, f.ID)
			f.Got, f.Done, f.Saved = 0, false, ""
		}
		o.ID, o.Got, o.Done = f.ID, f.Got, f.Done
		if f.Saved != f.Path {
			o.Saved = f.Saved
		}
	}
	err := a.tx(func(t *sql.Tx) error {
		if _, err := t.Exec(`UPDATE sends SET files=?, bytes=?, done=0, updated=? WHERE id=?`, in.Files, in.Bytes, now(), in.Send); err != nil {
			return err
		}
		for i, it := range in.Items {
			if out[i].ID == "" {
				continue
			}
			// two pages may list the same folder at the same moment
			err := t.QueryRow(`INSERT INTO send_files(id,send,scope,path,size,mtime,updated) VALUES(?,?,?,?,?,?,?)
				ON CONFLICT(scope,path,size,mtime) DO UPDATE SET send=excluded.send RETURNING id`, out[i].ID, in.Send, d.scope, it.Path, it.Size, it.Mtime, now()).Scan(&out[i].ID)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return errSendWrite
	}
	for _, i := range add {
		if it := in.Items[i]; it.Old != "" && d.share != nil {
			out[i].Got = a.adoptDropUp(d, it, out[i].ID)
		}
	}
	bad := map[string]string{}
	for _, p := range in.Dirs {
		k, err := d.keep(p)
		if err == nil {
			_, err = d.place(k)
		}
		if err != nil {
			bad[p] = err.Error()
		}
	}
	if in.Last {
		_, _ = a.st.exec(`DELETE FROM sends WHERE scope=? AND id<>? AND NOT EXISTS (SELECT 1 FROM send_files WHERE send=sends.id)`, d.scope, in.Send)
		var need int64
		_ = a.st.db.QueryRow(`SELECT coalesce(sum(size-got),0) FROM send_files WHERE send=? AND done=0`, in.Send).Scan(&need)
		if d.total > 0 {
			var all int64
			_ = a.st.db.QueryRow(`SELECT coalesce(sum(size),0) FROM send_files WHERE scope=? AND (done=1 OR send=?)`, d.scope, in.Send).Scan(&all)
			if all > d.total {
				return fmt.Errorf("this link takes %s in all, and that would make it %s", humanSize(d.total), humanSize(all))
			}
		}
		if need > 0 {
			if err := a.checkSpaceAt(d.root, need+a.heldSpace(d.root, in.Send)); err != nil {
				return err
			}
		}
		if a.sendTotals(in.Send).Complete { // nothing left to do, so nothing to note
			_, _ = a.st.exec(`UPDATE sends SET done=1 WHERE id=?`, in.Send)
		}
	}
	writeJSON(w, map[string]any{"send": in.Send, "block": sendBlock, "items": out, "dirs": bad})
	return nil
}

// stillArrived: while someone is sending through a link, a file that arrived counts even
// if the receiver has moved it since. Otherwise it has to be there still.
func (a *App) stillArrived(d *sendDest, f *sendFile) bool {
	if d.share != nil {
		var note string
		var at sendNote
		if a.st.db.QueryRow(`SELECT note FROM sends WHERE id=? AND done=0 AND updated>?`, f.Send, time.Now().Add(-uploadKeep).Unix()).Scan(&note) == nil && json.Unmarshal([]byte(note), &at) == nil && !at.Ended {
			return true
		}
	}
	root, dir := d.root, ""
	if _ = a.st.db.QueryRow(`SELECT dir FROM send_files WHERE id=?`, f.ID).Scan(&dir); dir != "" { // the link led elsewhere then
		root = a.arrivedIn(dir)
	}
	fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(f.Saved)))
	return err == nil && fi.Mode().IsRegular() && fi.Size() == f.Size
}

func isFile(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode().IsRegular()
}

// heldSpace is the room that everything else on its way to the same volume still needs:
// sends, transfers by code, copies, and uploads of the app and the drive.
func (a *App) heldSpace(dir, except string) int64 {
	rows, err := a.st.db.Query(`SELECT s.root, sum(f.size-f.got) FROM sends s JOIN send_files f ON f.send=s.id AND f.done=0 WHERE s.done=0 AND s.updated>? AND s.id<>? GROUP BY s.root`, now()-sendHold, except)
	if err != nil {
		return 0
	}
	need := map[string]int64{}
	read := func(rows *sql.Rows, folder func(string) string) {
		found := map[string]int64{}
		for rows.Next() {
			var at string
			var n int64
			if rows.Scan(&at, &n) == nil && n > 0 {
				found[at] = n
			}
		}
		rows.Close() // first: folder may ask the database too, and there are only so many connections
		for at, n := range found {
			if at = folder(at); at != "" {
				need[at] += n
			}
		}
	}
	read(rows, func(p string) string { return p })
	if rows, err := a.st.db.Query(`SELECT dir, sum(size-off) FROM uploads WHERE done='' AND updated>? GROUP BY dir`, now()-sendHold); err == nil {
		read(rows, func(p string) string { abs, _, _ := a.resolve(p); return abs })
	}
	a.rx.live.mu.Lock()
	for _, t := range a.rx.live.m {
		if t.room != "" && t.State != receive.Done && t.State != receive.Stopped && t.hold != stopped && time.Since(t.seen) < sendHold*time.Second {
			need[t.room] += max(t.Bytes-t.BytesDone, 0)
		}
	}
	a.rx.live.mu.Unlock()
	a.copying.Range(func(r, _ any) bool { need[r.(*copyRun).room] += r.(*copyRun).left(); return true })
	_, total, _ := freeSpace(dir)
	var held int64
	for root, n := range need {
		if _, t, err := freeSpace(root); err == nil && t == total { // as good as the same volume
			held += n
		}
	}
	return held
}

// adoptDropUp goes on with a file the page before this one had begun. Its bytes
// haven't been compared with anything yet, so the sender's checksum of each block is
// asked for before it counts.
func (a *App) adoptDropUp(d *sendDest, it sendItem, id string) int64 {
	_, unlock := a.takeDropUp(it.Old)
	defer unlock()
	up, ok := a.loadDropUp(*d.share, it.Old)
	if !ok || up.Saved != "" || up.Size != it.Size || up.Off == 0 || os.Rename(d.part(up.ID), d.part(id)) != nil {
		return 0
	}
	err := a.tx(func(t *sql.Tx) error {
		for n := int64(0); n*sendBlock < up.Off; n++ {
			if _, err := t.Exec(`INSERT OR REPLACE INTO send_blocks(file,n,off) VALUES(?,?,?)`, id, n, min(up.Off-n*sendBlock, sendBlock)); err != nil {
				return err
			}
		}
		if _, err := t.Exec(`DELETE FROM drop_uploads WHERE id=?`, up.ID); err != nil {
			return err
		}
		_, err := t.Exec(`UPDATE send_files SET got=? WHERE id=?`, up.Off, id)
		return err
	})
	if err != nil {
		return 0
	}
	return up.Off
}

func blockLen(size, n int64) int64 { return min(size-n*sendBlock, sendBlock) }

// sendState says what is there of a file, or with b of one block of it.
func (a *App) sendState(w http.ResponseWriter, r *http.Request, d *sendDest) error {
	id := r.URL.Query().Get("f")
	f, ok := a.sendFileBy(`id=? AND scope=?`, id, d.scope)
	if !ok {
		return errSendGone
	}
	if b := r.URL.Query().Get("b"); b != "" {
		n, _ := strconv.ParseInt(b, 10, 64)
		key := sendKey(id, n)
		_, unlock := a.takeUpload(key, key)
		defer unlock()
		off, ok := a.sendBlockAt(id, n)
		if f, _ = a.sendFileBy(`id=?`, id); f.Done {
			off, ok = blockLen(f.Size, n), true
		}
		return replySend(w, f, off, ok)
	}
	if !f.Done && f.Got == f.Size { // all there, but Burrow stopped before the file got its name
		if err := a.finishSend(r, d, id); err != nil {
			return err
		}
		f, _ = a.sendFileBy(`id=?`, id)
	}
	blocks := [][3]int64{}
	if !f.Done {
		rows, err := a.st.db.Query(`SELECT n,off,ok FROM send_blocks WHERE file=? ORDER BY n`, id)
		if err != nil {
			return errSendWrite
		}
		defer rows.Close()
		for rows.Next() {
			var b [3]int64
			_ = rows.Scan(&b[0], &b[1], &b[2])
			blocks = append(blocks, b)
		}
	}
	writeJSON(w, map[string]any{"done": f.Done, "saved": savedAs(f), "got": f.Got, "blocks": blocks})
	return nil
}

func sendKey(id string, n int64) string { return "send:" + id + "/" + strconv.FormatInt(n, 10) }

func savedAs(f *sendFile) string {
	if f.Saved == f.Path || strings.HasSuffix(f.Saved, "/"+f.Path) { // the folder of the day is no other name
		return ""
	}
	return f.Saved
}

func replySend(w http.ResponseWriter, f *sendFile, at int64, ok bool) error {
	writeJSON(w, map[string]any{"at": at, "ok": ok, "done": f.Done, "saved": savedAs(f)})
	return nil
}

func (a *App) sendBlockAt(id string, n int64) (off int64, ok bool) {
	_ = a.st.db.QueryRow(`SELECT off,ok FROM send_blocks WHERE file=? AND n=?`, id, n).Scan(&off, &ok)
	return off, ok
}

// sendPiece takes bytes of block b from offset at within it. sum is the SHA-256 of the
// whole block; the block counts once all of it is there and matches.
func (a *App) sendPiece(w http.ResponseWriter, r *http.Request, d *sendDest) error {
	q := r.URL.Query()
	id := q.Get("f")
	n, err1 := strconv.ParseInt(q.Get("b"), 10, 64)
	at, err2 := strconv.ParseInt(q.Get("at"), 10, 64)
	if err1 != nil || err2 != nil || len(q.Get("sum")) != 64 {
		return errSendBody
	}
	f, ok := a.sendFileBy(`id=? AND scope=?`, id, d.scope)
	if !ok {
		return errSendGone
	}
	if n < 0 || n*sendBlock >= f.Size {
		return errSendBody
	}
	size := blockLen(f.Size, n)
	key := sendKey(id, n)
	turn, unlock := a.takeUpload(key, key)
	defer unlock()
	a.storing.Add(1)
	defer a.storing.Add(-1)
	if f, ok = a.sendFileBy(`id=?`, id); !ok {
		return errSendGone
	}
	if f.Done {
		return replySend(w, f, size, true)
	}
	var state []byte
	var off int64
	_ = a.st.db.QueryRow(`SELECT off,state,ok FROM send_blocks WHERE file=? AND n=?`, id, n).Scan(&off, &state, &ok)
	if ok = ok && off == size; ok {
		return replySend(w, f, size, true)
	}
	if at != off {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		return jsonEncode(w, map[string]any{"error": "wrong offset", "at": off})
	}
	if err := a.checkSpaceAt(d.root, 0); err != nil {
		return err
	}
	file, err := os.OpenFile(d.part(id), os.O_RDWR|os.O_CREATE|oNoFollow, 0o664)
	if err != nil {
		return errSendWrite
	}
	defer file.Close()
	if fi, err := file.Stat(); err != nil || !fi.Mode().IsRegular() {
		return errSendWrite
	} else if f.Got > 0 && fi.Size() == 0 { // someone removed it
		a.resetSendFile(d, id)
		return errSendGone
	}
	h := sha256.New()
	if off > 0 && (state == nil || h.(encoding.BinaryUnmarshaler).UnmarshalBinary(state) != nil) {
		h.Reset()
		if _, err := io.Copy(h, io.NewSectionReader(file, n*sendBlock, off)); err != nil {
			return errSendWrite
		}
	}
	body := &idleReader{r: r.Body, rc: http.NewResponseController(w), turn: turn}
	a.dropConns.Store(key, body)
	bp := copyBufs.Get().(*[]byte)
	got, cerr := io.CopyBuffer(io.MultiWriter(io.NewOffsetWriter(file, n*sendBlock+off), h), io.LimitReader(body, size-off), *bp)
	copyBufs.Put(bp)
	a.dropConns.Delete(key)
	if cerr == nil {
		_ = body.rc.SetReadDeadline(time.Time{})
	}
	if got > 0 && file.Sync() != nil {
		return errSendWrite
	}
	if file.Close() != nil { // before the block counts: whoever adds the last one renames the file, and Windows doesn't rename open ones
		return errSendWrite
	}
	good := false
	was := off
	if off += got; off == size {
		if good = hex.EncodeToString(h.Sum(nil)) == q.Get("sum"); !good {
			off = 0
		}
	}
	state = nil
	if off > 0 && !good {
		state, _ = h.(encoding.BinaryMarshaler).MarshalBinary()
	}
	if got > 0 || good || off != was {
		err := a.tx(func(t *sql.Tx) error {
			if _, err := t.Exec(`INSERT INTO send_blocks(file,n,off,state,ok) VALUES(?,?,?,?,?) ON CONFLICT(file,n) DO UPDATE SET off=excluded.off, state=excluded.state, ok=excluded.ok`, id, n, off, state, good); err != nil {
				return err
			}
			if _, err := t.Exec(`UPDATE sends SET updated=? WHERE id=?`, now(), f.Send); err != nil {
				return err
			}
			_, err := t.Exec(`UPDATE send_files SET got=got+?, updated=? WHERE id=?`, off-was, now(), id)
			return err
		})
		if err != nil {
			return errSendWrite
		}
	}
	if off == 0 && was+got == size {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		return jsonEncode(w, map[string]any{"error": "a part arrived damaged", "at": 0})
	}
	if good {
		a.upLocks.Delete(key)
		var left int
		_ = a.st.db.QueryRow(`SELECT count(*) FROM send_blocks WHERE file=? AND ok=0`, id).Scan(&left)
		if g, _ := a.sendFileBy(`id=?`, id); left == 0 && g.Got == g.Size {
			if err := a.finishSend(r, d, id); err != nil {
				return err
			}
		}
		f, _ = a.sendFileBy(`id=?`, id)
		return replySend(w, f, off, true)
	}
	if diskFull(cerr) {
		return errNoSpace
	}
	if cerr != nil {
		return errors.New("upload interrupted")
	}
	return replySend(w, f, off, false)
}

// finishSend gives a complete file its name.
func (a *App) finishSend(r *http.Request, d *sendDest, id string) error {
	unlock := a.uploadLock("send:" + id)
	defer unlock()
	f, ok := a.sendFileBy(`id=?`, id)
	if !ok {
		return errSendGone
	}
	if f.Done {
		return nil
	}
	var good int64
	_ = a.st.db.QueryRow(`SELECT count(*) FROM send_blocks WHERE file=? AND ok=1`, id).Scan(&good)
	if good != (f.Size+sendBlock-1)/sendBlock {
		return nil // blocks taken over from the older page are still unchecked
	}
	if fi, err := os.Lstat(d.part(id)); err != nil || fi.Size() != f.Size {
		a.resetSendFile(d, id)
		return errSendGone
	}
	saved, err := a.putSent(d, d.part(id), f)
	if err != nil {
		return err
	}
	err = a.tx(func(t *sql.Tx) error {
		_, _ = t.Exec(`DELETE FROM send_blocks WHERE file=?`, id)
		_, err := t.Exec(`UPDATE send_files SET done=1, got=size, saved=?, updated=? WHERE id=?`, saved, now(), id)
		return err
	})
	if err != nil {
		return errSendWrite
	}
	a.upLocks.Delete("send:" + id)
	d.after(map[string]bool{dirOf(saved): true})
	a.sendLanded(r, d, f.Send)
	return nil
}

func dirOf(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

// putSent moves a finished file into place. Nothing is ever replaced: another file with
// that name makes it "name (2)", unless it is this very file.
func (a *App) putSent(d *sendDest, part string, f *sendFile) (string, error) {
	p, err := d.keep(f.Path)
	if err != nil {
		return "", err
	}
	dir, err := d.place(dirOf(p))
	if err != nil {
		return "", err
	}
	if f.Mtime > 0 {
		t := time.UnixMilli(f.Mtime)
		_ = os.Chtimes(part, t, t)
	}
	to := filepath.Join(dir, path.Base(p))
	if err = renameNoReplace(part, to); errors.Is(err, errExists) {
		if f.Size <= sendCompare && sameContent(part, to) {
			return p, os.Remove(part)
		}
		var dst *os.File
		if dst, err = createUnique(dir, path.Base(p)); err == nil {
			dst.Close()
			if err = os.Rename(part, dst.Name()); err != nil {
				_ = os.Remove(dst.Name())
			}
			p = strings.TrimPrefix(dirOf(p)+"/"+filepath.Base(dst.Name()), "/")
		}
	}
	if err != nil {
		return "", errors.New("could not save " + p)
	}
	return p, nil
}

func sameContent(x, y string) bool {
	fx, err := os.Open(x)
	if err != nil {
		return false
	}
	defer fx.Close()
	if fi, err := os.Lstat(y); err != nil || !fi.Mode().IsRegular() {
		return false
	} else if fj, err := fx.Stat(); err != nil || fj.Size() != fi.Size() {
		return false
	}
	fy, err := os.Open(y)
	if err != nil {
		return false
	}
	defer fy.Close()
	bx, by := make([]byte, 256<<10), make([]byte, 256<<10)
	for {
		n, errx := io.ReadFull(fx, bx)
		m, _ := io.ReadFull(fy, by)
		if n != m || !bytes.Equal(bx[:n], by[:m]) {
			return false
		}
		if errx != nil {
			return errx == io.EOF || errx == io.ErrUnexpectedEOF
		}
	}
}

// sendBundle takes many small files in one request: a line of JSON with the id and
// SHA-256 of each, then their contents. They are flushed to disk together and
// recorded in one go. What arrived whole counts, even when the rest breaks off.
func (a *App) sendBundle(w http.ResponseWriter, r *http.Request, d *sendDest) error {
	if err := a.checkSpaceAt(d.root, max(r.ContentLength, 0)); err != nil {
		return err
	}
	a.storing.Add(1)
	defer a.storing.Add(-1)
	body := &idleReader{r: r.Body, rc: http.NewResponseController(w)}
	a.dropConns.Store(body, body) // for stopUploads
	defer a.dropConns.Delete(body)
	br := bufio.NewReaderSize(body, 256<<10)
	var head [][2]string
	line, err := br.ReadSlice('\n')
	if err != nil || json.Unmarshal(line, &head) != nil {
		return errSendBody
	}
	type one struct {
		*sendFile
		tmp *os.File
		err error
	}
	var all []*one
	out := map[string]sendAnswer{}
	for i, x := range head {
		if slices.ContainsFunc(head[:i], func(y [2]string) bool { return y[0] == x[0] }) {
			return errSendBody
		}
		f, ok := a.sendFileBy(`id=? AND scope=?`, x[0], d.scope)
		if !ok || f.Size > sendBlock {
			err = errSendGone // without its size, the rest can't be told apart
			break
		}
		h := sha256.New()
		if f.Done {
			if _, err = io.CopyN(io.Discard, br, f.Size); err != nil {
				break
			}
			out[f.ID] = sendAnswer{Done: true, Saved: savedAs(f)}
			continue
		}
		o := &one{sendFile: f}
		if o.tmp, err = os.CreateTemp(d.root, partPrefix+"*"); err != nil {
			err = errSendWrite
			break
		}
		all = append(all, o)
		if _, err = io.CopyN(io.MultiWriter(o.tmp, h), br, f.Size); err != nil {
			o.err = err
			break
		}
		if hex.EncodeToString(h.Sum(nil)) != x[1] {
			o.err = errors.New("arrived damaged")
		}
	}
	if err == nil {
		_ = body.rc.SetReadDeadline(time.Time{})
	}
	// flushed side by side, which a file system writes out together
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	for _, o := range all {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			if o.err == nil {
				o.err = o.tmp.Sync()
			}
			if e := o.tmp.Close(); o.err == nil {
				o.err = e
			}
			_ = os.Chmod(o.tmp.Name(), 0o664) // CreateTemp makes 0600
		}()
	}
	wg.Wait()
	dirs := map[string]bool{}
	var landed []*one
	slices.SortFunc(all, func(x, y *one) int { return strings.Compare(x.ID, y.ID) }) // so that two requests never wait for each other
	for _, o := range all {
		unlock := a.uploadLock("send:" + o.ID)
		if f, ok := a.sendFileBy(`id=?`, o.ID); o.err == nil && ok && f.Done {
			o.sendFile = f
			_ = os.Remove(o.tmp.Name())
		} else if o.err == nil {
			o.Saved, o.err = a.putSent(d, o.tmp.Name(), o.sendFile)
		}
		if o.err != nil {
			_ = os.Remove(o.tmp.Name())
		} else {
			dirs[dirOf(o.Saved)] = true
			landed = append(landed, o)
		}
		defer func() { unlock(); a.upLocks.Delete("send:" + o.ID) }() // until it is on record
		if o.err == nil {
			out[o.ID] = sendAnswer{Done: true, Saved: savedAs(o.sendFile)}
		} else if diskFull(o.err) {
			err = errNoSpace
		} else if err == nil {
			out[o.ID] = sendAnswer{Error: o.err.Error()}
		}
	}
	if len(landed) > 0 {
		terr := a.tx(func(t *sql.Tx) error {
			for _, o := range landed {
				if _, err := t.Exec(`UPDATE send_files SET done=1, got=size, saved=?, updated=? WHERE id=?`, o.Saved, now(), o.ID); err != nil {
					return err
				}
				if o.Got > 0 {
					_, _ = t.Exec(`DELETE FROM send_blocks WHERE file=?`, o.ID)
					_ = os.Remove(d.part(o.ID))
				}
			}
			_, err := t.Exec(`UPDATE sends SET updated=? WHERE id=?`, now(), landed[0].Send)
			return err
		})
		if terr != nil {
			return errSendWrite
		}
		d.after(dirs)
		a.sendLanded(r, d, landed[0].Send)
	}
	if err != nil {
		if errors.Is(err, errNoSpace) || errors.Is(err, errSendGone) || errors.Is(err, errSendWrite) {
			return err
		}
		return errors.New("upload interrupted")
	}
	writeJSON(w, map[string]any{"files": out})
	return nil
}

type sendTotals struct {
	Files    int64 `json:"files"`
	Bytes    int64 `json:"bytes"`
	GotFiles int64 `json:"got_files"`
	GotBytes int64 `json:"got_bytes"`
	Listed   int64 `json:"-"`
	Complete bool  `json:"complete"`
}

func (a *App) sendTotals(id string) (t sendTotals) {
	_ = a.st.db.QueryRow(`SELECT files,bytes FROM sends WHERE id=?`, id).Scan(&t.Files, &t.Bytes)
	_ = a.st.db.QueryRow(`SELECT count(*), coalesce(sum(done),0), coalesce(sum(got),0) FROM send_files WHERE send=?`, id).Scan(&t.Listed, &t.GotFiles, &t.GotBytes)
	t.Complete = t.Files > 0 && t.GotFiles == t.Files && t.Listed == t.Files && t.GotBytes == t.Bytes
	return t
}

func (t sendTotals) String() string {
	one := "s"
	if t.Files == 1 {
		one = ""
	}
	if t.Complete {
		return fmt.Sprintf("%d file%s (%s)", t.Files, one, humanSize(t.Bytes))
	}
	return fmt.Sprintf("%d of %d file%s, %s of %s", t.GotFiles, t.Files, one, humanSize(t.GotBytes), humanSize(t.Bytes))
}

// sendLanded notes a send as complete, once, when its last file is in place.
func (a *App) sendLanded(r *http.Request, d *sendDest, id string) {
	var left int
	if a.st.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM send_files WHERE send=? AND done=0)`, id).Scan(&left) != nil || left > 0 {
		return
	}
	t := a.sendTotals(id)
	if !t.Complete {
		return
	}
	res, err := a.st.exec(`UPDATE sends SET done=1, updated=? WHERE id=? AND done=0`, now(), id)
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n == 0 || d.share == nil {
		return
	}
	if t.Files > 20 {
		a.logShare(r, d.share.ID, "upload", t.String())
		return
	}
	rows, err := a.st.db.Query(`SELECT saved,size FROM send_files WHERE send=? ORDER BY path`, id)
	if err != nil {
		return
	}
	var lines []string
	for rows.Next() {
		var p string
		var n int64
		_ = rows.Scan(&p, &n)
		lines = append(lines, fmt.Sprintf("%s (%s)", p, humanSize(n)))
	}
	rows.Close()
	for _, l := range lines {
		a.logShare(r, d.share.ID, "upload", l)
	}
}

// sendNote is what only the sender knows, for the receiver to see.
type sendNote struct {
	Rate    int64  `json:"rate,omitempty"`    // bytes a second
	Retries int64  `json:"retries,omitempty"` // requests that had to be repeated
	Waited  int64  `json:"waited,omitempty"`  // seconds without a connection
	Problem string `json:"problem,omitempty"`
	Skipped int64  `json:"skipped,omitempty"` // files the sender's browser couldn't read
	Ended   bool   `json:"ended,omitempty"`
}

// sendCheck answers with what is really there. The page asks every now and then, and
// calls a send done only when this agrees.
func (a *App) sendCheck(w http.ResponseWriter, r *http.Request, d *sendDest) error {
	var in struct {
		Send string `json:"send"`
		sendNote
	}
	if readJSON(r, &in) != nil {
		return errSendBody
	}
	var note string
	if a.st.db.QueryRow(`SELECT note FROM sends WHERE id=? AND scope=?`, in.Send, d.scope).Scan(&note) != nil {
		return errSendGone
	}
	a.sendLanded(r, d, in.Send)
	t := a.sendTotals(in.Send)
	in.Problem = trunc(in.Problem, 200)
	b, _ := json.Marshal(in.sendNote)
	if in.Ended {
		d.after(map[string]bool{"": true})
	}
	if in.Ended && !t.Complete && d.share != nil && note != string(b) {
		a.logShare(r, d.share.ID, "incomplete", t.String())
	}
	_, _ = a.st.exec(`UPDATE sends SET note=?, updated=? WHERE id=?`, string(b), now(), in.Send)
	if d.share != nil && note != string(b) {
		a.saidTo(d.share.OwnerID)
	}
	writeJSON(w, t)
	return nil
}

// sendCancel lets go of what is unfinished. What arrived stays.
func (a *App) sendCancel(w http.ResponseWriter, r *http.Request, d *sendDest) error {
	var in struct {
		Send string `json:"send"`
	}
	if readJSON(r, &in) != nil {
		return errSendBody
	}
	rows, err := a.st.db.Query(`SELECT id FROM send_files WHERE send=? AND scope=? AND done=0 AND got>0`, in.Send, d.scope)
	if err != nil {
		return errSendWrite
	}
	var ids []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		a.dropSendFile(d, id)
	}
	_, _ = a.st.exec(`UPDATE sends SET done=1 WHERE id=? AND scope=?`, in.Send, d.scope) // it holds no room any more
	writeJSON(w, map[string]bool{"ok": true})
	return nil
}

// sendProbe takes bytes and throws them away, to measure the line before a big send.
func (a *App) sendProbe(w http.ResponseWriter, r *http.Request, _ *sendDest) error {
	rc := http.NewResponseController(w)
	n, err := io.Copy(io.Discard, io.LimitReader(&idleReader{r: r.Body, rc: rc}, sendBlock))
	if err != nil {
		return errors.New("upload interrupted")
	}
	_ = rc.SetReadDeadline(time.Time{})
	writeJSON(w, map[string]int64{"n": n})
	return nil
}

// apiShareSends lists what is being sent through a link, or has been.
func (a *App) apiShareSends(w http.ResponseWriter, r *http.Request) {
	s, err := a.ownedShare(userOf(r), r.PathValue("id"))
	if err != nil {
		httpErr(w, 404, "share not found")
		return
	}
	out, err := a.shareSends(s.ID)
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	writeJSON(w, out)
}

type sendRow struct {
	sendTotals
	sendNote
	id, who string
	State   string `json:"state"` // sending | stopped | done
	Created int64  `json:"created"`
	Updated int64  `json:"updated"`
}

func (a *App) shareSends(share string) ([]*sendRow, error) {
	rows, err := a.st.db.Query(`SELECT id,who,note,created,updated FROM sends WHERE scope=? AND files>0 ORDER BY updated DESC LIMIT 20`, "s/"+share)
	if err != nil {
		return nil, err
	}
	out := []*sendRow{}
	for rows.Next() {
		x, note := &sendRow{}, ""
		_ = rows.Scan(&x.id, &x.who, &note, &x.Created, &x.Updated)
		_ = json.Unmarshal([]byte(note), &x.sendNote)
		out = append(out, x)
	}
	rows.Close()
	for _, x := range out {
		x.sendTotals = a.sendTotals(x.id)
		switch {
		case x.Complete:
			x.State = "done"
		case !x.Ended && now()-x.Updated < 60:
			x.State = "sending"
		default:
			x.State = "stopped"
		}
	}
	return out, nil
}

func (a *App) dropSendFile(d *sendDest, id string) {
	a.resetSendFile(d, id)
	_, _ = a.st.exec(`DELETE FROM send_files WHERE id=?`, id)
}

// purgeSends lets go of unfinished files nobody went on with for a week, and later of
// the whole list.
func (a *App) purgeSends() {
	rows, err := a.st.db.Query(`SELECT f.id, s.root FROM send_files f JOIN sends s ON s.id=f.send
		WHERE f.done=0 AND f.got>0 AND (s.updated<? OR (s.scope LIKE 's/%' AND substr(s.scope,3) NOT IN (SELECT id FROM shares)))`, time.Now().Add(-uploadKeep).Unix())
	if err != nil {
		return
	}
	var old [][2]string
	for rows.Next() {
		var x [2]string
		_ = rows.Scan(&x[0], &x[1])
		old = append(old, x)
	}
	rows.Close()
	for _, x := range old {
		a.resetSendFile(&sendDest{root: x[1]}, x[0])
	}
	_, _ = a.st.exec(`DELETE FROM sends WHERE updated<? OR (scope LIKE 's/%' AND substr(scope,3) NOT IN (SELECT id FROM shares))`, time.Now().Add(-sendForget).Unix())
	_, _ = a.st.exec(`DELETE FROM send_files WHERE send NOT IN (SELECT id FROM sends)`)
}
