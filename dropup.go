package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// The uploads of the page before sends.go, kept for pages that were open during the
// update; the page of today only takes over what they began (adoptDropUp).
//
// Resumable uploads for people without an account: file drops and shared folders
// that take files. The page sends a file in chunks. Whatever arrives is kept, so a
// dropped connection costs nothing: the page asks how far the file got and goes on
// from there, even after a reload or a day later. The upload id is the only thing
// that names an unfinished file, and it only works through the link it was made on.

const dropSchema = `
CREATE TABLE IF NOT EXISTS drop_uploads (
  id TEXT PRIMARY KEY,
  share_id TEXT NOT NULL,
  name TEXT NOT NULL,
  size INTEGER NOT NULL,
  off INTEGER NOT NULL DEFAULT 0,
  saved TEXT NOT NULL DEFAULT '',
  updated INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS drop_uploads_share ON drop_uploads(share_id);
`

const (
	dropOpenMax  = 200 // unfinished uploads per link
	dropIdle     = 60 * time.Second
	spaceRecheck = 256 << 20
)

type dropUp struct {
	ID, Name, Saved string // Saved is the final name once the file is in place
	Size, Off       int64
	turn            int64 // of takeUpload
}

func (a *App) loadDropUp(s Share, id string) (*dropUp, bool) {
	up := &dropUp{ID: id}
	err := a.st.db.QueryRow(`SELECT name,size,off,saved FROM drop_uploads WHERE id=? AND share_id=?`, id, s.ID).Scan(&up.Name, &up.Size, &up.Off, &up.Saved)
	return up, err == nil
}

// takeDropUp waits for any request still writing to this upload. A phone that
// changed networks leaves one hanging, so that one is told to stop first.
func (a *App) takeDropUp(id string) (turn int64, unlock func()) {
	return a.takeUpload("drop:"+id, id)
}

func (up *dropUp) reply(w http.ResponseWriter) {
	writeJSON(w, map[string]any{"id": up.ID, "offset": up.Off, "size": up.Size, "done": up.Saved != "", "name": up.Saved})
}

// handleDropUpload serves /s/<id>/upload-start, upload-state and upload-part. The
// caller has checked that the link is active, unlocked and takes files.
func (a *App) handleDropUpload(w http.ResponseWriter, r *http.Request, s Share, dir, action string) {
	want := map[string]string{"upload-start": http.MethodPost, "upload-state": http.MethodGet, "upload-part": http.MethodPut}[action]
	if want == "" {
		http.NotFound(w, r)
		return
	}
	if r.Method != want {
		httpErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if action == "upload-start" {
		a.startDropUp(w, r, s, dir)
		return
	}
	id := r.URL.Query().Get("u")
	if _, ok := a.loadDropUp(s, id); !ok {
		httpErr(w, 404, "no such upload")
		return
	}
	turn, unlock := a.takeDropUp(id)
	defer unlock()
	up, ok := a.loadDropUp(s, id) // again: it may have moved while waiting
	if !ok {
		httpErr(w, 404, "no such upload")
		return
	}
	up.turn = turn
	if action == "upload-part" && up.Saved == "" {
		if off, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64); err != nil || off != up.Off {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = fmt.Fprintf(w, `{"error":"wrong offset","offset":%d}`, up.Off)
			return
		}
		if err := a.dropPart(w, r, s, dir, up); err != nil {
			code := uploadErrCode(err)
			if errors.Is(err, errPartGone) {
				a.forgetDropUp(id, dir)
				code = http.StatusNotFound
			}
			httpErr(w, code, err.Error())
			return
		}
	}
	up.reply(w)
}

func (a *App) startDropUp(w http.ResponseWriter, r *http.Request, s Share, dir string) {
	var in struct {
		Name string `json:"name"`
		Size int64  `json:"size"`
	}
	if err := readJSON(r, &in); err != nil || in.Size < 0 || in.Name == "" {
		httpErr(w, 400, "bad request")
		return
	}
	if limit := a.maxUploadBytes(); limit > 0 && in.Size > limit {
		httpErr(w, http.StatusRequestEntityTooLarge, "that file is over the "+humanSize(limit)+" limit")
		return
	}
	if err := a.checkSpaceAt(dir, in.Size+a.heldSpace(dir, "")); err != nil {
		httpErr(w, uploadErrCode(err), err.Error())
		return
	}
	var open int
	_ = a.st.db.QueryRow(`SELECT count(*) FROM drop_uploads WHERE share_id=? AND saved=''`, s.ID).Scan(&open)
	if open >= dropOpenMax {
		// make room by letting go of the one left alone longest, if it is really idle
		var old string
		if a.st.db.QueryRow(`SELECT id FROM drop_uploads WHERE share_id=? AND saved='' AND updated<? ORDER BY updated LIMIT 1`, s.ID, now()-3600).Scan(&old) != nil {
			httpErr(w, 429, "too many unfinished uploads on this link; try again later")
			return
		}
		_, unlock := a.takeDropUp(old)
		a.forgetDropUp(old, dir)
		unlock()
	}
	if err := os.MkdirAll(dir, 0o775); err != nil {
		httpErr(w, 500, "upload folder unavailable")
		return
	}
	if a.netspline() {
		in.Name = strangersName(in.Name)
	}
	up := &dropUp{ID: randSlug(24), Name: safeFileName(in.Name), Size: in.Size}
	f, err := os.OpenFile(filepath.Join(dir, partName(up.ID)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o664)
	if err != nil {
		httpErr(w, 500, "could not start the upload")
		return
	}
	f.Close()
	if _, err := a.st.exec(`INSERT INTO drop_uploads(id,share_id,name,size,updated) VALUES(?,?,?,?,?)`, up.ID, s.ID, up.Name, up.Size, now()); err != nil {
		_ = os.Remove(filepath.Join(dir, partName(up.ID)))
		httpErr(w, 500, "could not start the upload")
		return
	}
	if up.Size == 0 {
		if err := a.finishDropUp(r, s, dir, up); err != nil {
			httpErr(w, 500, err.Error())
			return
		}
	}
	up.reply(w)
}

var errPartGone = errors.New("the unfinished file is gone; start again")

// dropPart appends what the request brings. If it breaks off, the bytes that did
// arrive count, and the file is put in place as soon as the last one is there.
func (a *App) dropPart(w http.ResponseWriter, r *http.Request, s Share, dir string, up *dropUp) error {
	if err := a.checkSpaceAt(dir, 0); err != nil {
		return err
	}
	f, err := openPart(dir, up.ID)
	if err != nil {
		return errPartGone
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || fi.Size() < up.Off {
		return errPartGone
	}
	if err := f.Truncate(up.Off); err != nil {
		return errors.New("could not write")
	}
	if _, err := f.Seek(up.Off, io.SeekStart); err != nil {
		return errors.New("could not write")
	}
	a.storing.Add(1)
	defer a.storing.Add(-1)
	body := &idleReader{r: r.Body, rc: http.NewResponseController(w), turn: up.turn}
	a.dropConns.Store(up.ID, body)
	bp := copyBufs.Get().(*[]byte)
	n, cerr := io.CopyBuffer(f, io.LimitReader(body, min(up.Size-up.Off, uploadChunkMax)), *bp)
	copyBufs.Put(bp)
	a.dropConns.Delete(up.ID)
	if cerr == nil {
		_ = body.rc.SetReadDeadline(time.Time{})
	}
	if n > 0 {
		if err := f.Sync(); err != nil {
			return errors.New("could not write")
		}
		if _, err := a.st.exec(`UPDATE drop_uploads SET off=?, updated=? WHERE id=?`, up.Off+n, now(), up.ID); err != nil {
			return errors.New("could not write")
		}
		up.Off += n
	}
	_ = f.Close() // synced already; Windows doesn't rename open files
	if up.Off == up.Size {
		return a.finishDropUp(r, s, dir, up)
	}
	if diskFull(cerr) {
		return errNoSpace
	}
	if cerr != nil {
		return errors.New("upload interrupted")
	}
	return nil
}

// finishDropUp gives the complete file its name: "name (2)" and so on if taken.
func (a *App) finishDropUp(r *http.Request, s Share, dir string, up *dropUp) error {
	part := filepath.Join(dir, partName(up.ID))
	dst, err := createUnique(dir, up.Name)
	if err != nil {
		return errors.New("could not save " + up.Name)
	}
	dst.Close()
	if err := os.Rename(part, dst.Name()); err != nil {
		_ = os.Remove(dst.Name())
		return errors.New("could not save " + up.Name)
	}
	up.Saved = filepath.Base(dst.Name())
	// the row stays a while, so a page that missed this answer learns the file is there
	_, _ = a.st.exec(`UPDATE drop_uploads SET off=size, saved=?, updated=? WHERE id=?`, up.Saved, now(), up.ID)
	if strings.HasPrefix(r.URL.Path, "/api/") {
		return nil // the owner's own: the log is about visitors
	}
	a.logShare(r, s.ID, "upload", fmt.Sprintf("%s (%s)", up.Saved, humanSize(up.Size)))
	return nil
}

func (a *App) forgetDropUp(id, dir string) {
	if dir != "" {
		_ = os.Remove(filepath.Join(dir, partName(id)))
	}
	_, _ = a.st.exec(`DELETE FROM drop_uploads WHERE id=?`, id)
	a.upLocks.Delete("drop:" + id)
}

// purgeDropUps forgets uploads left alone for a week, and those of deleted links.
func (a *App) purgeDropUps() {
	rows, err := a.st.db.Query(`SELECT id,share_id FROM drop_uploads WHERE updated < ? OR share_id NOT IN (SELECT id FROM shares)`, time.Now().Add(-uploadKeep).Unix())
	if err != nil {
		return
	}
	var ids, shares []string
	for rows.Next() {
		var id, sid string
		_ = rows.Scan(&id, &sid)
		ids, shares = append(ids, id), append(shares, sid)
	}
	rows.Close()
	for i, id := range ids {
		dir := ""
		if s, err := a.getShare(shares[i]); err == nil {
			dir = a.uploadDir(s)
		}
		_, unlock := a.takeDropUp(id)
		a.forgetDropUp(id, dir)
		unlock()
	}
}

// idleReader gives up on a sender that has gone quiet, or when told to.
type idleReader struct {
	r       io.Reader
	rc      *http.ResponseController
	turn    int64 // of takeUpload
	stopped atomic.Bool
}

func (i *idleReader) Read(p []byte) (int, error) {
	_ = i.rc.SetReadDeadline(time.Now().Add(dropIdle))
	if i.stopped.Load() { // checked after the deadline is set, so stop() is never undone
		return 0, errors.New("superseded")
	}
	return i.r.Read(p)
}

func (i *idleReader) stop() {
	i.stopped.Store(true)
	_ = i.rc.SetReadDeadline(time.Now())
}

// spaceReader stops a stream of unknown length before it fills the disk.
type spaceReader struct {
	r     io.Reader
	check func() error
	n     int64
}

func (s *spaceReader) Read(p []byte) (int, error) {
	if s.n >= spaceRecheck {
		if err := s.check(); err != nil {
			return 0, err
		}
		s.n = 0
	}
	n, err := s.r.Read(p)
	s.n += int64(n)
	return n, err
}
