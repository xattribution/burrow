package main

// Quick links: what the phone's share menu sends. A quick link is a shared folder
// whose files are uploaded for it and kept in the state folder, not the library.
// It always expires (in 30 minutes unless asked otherwise, never more than a week), and its
// files are deleted once it has.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	quickPrefix      = "@share/" // upload target for a quick link: "@share/<id>"
	quickDefaultSecs = 30 * 60
	quickMaxHours    = 7 * 24
)

var errLinkEnded = errors.New("this link has expired or was turned off")

func (a *App) quickRoot() string {
	d, _ := filepath.Abs(filepath.Join(a.cfg.StateDir, "quick"))
	return d
}

// quickExpiry picks a quick link's end: the asked-for time, capped at a week.
func quickExpiry(at int64, hours float64) int64 {
	limit := now() + quickMaxHours*3600
	switch {
	case at > 0:
		return min(at, limit)
	case hours > 0:
		return min(now()+int64(hours*3600), limit)
	}
	return now() + quickDefaultSecs
}

// quickTarget resolves an upload into a quick link. ok is false when dir isn't one.
// Only the link's owner may add files, and only while the link works; an AI with a key of
// theirs only where it sees the link.
func (a *App) quickTarget(u *User, dir string) (abs string, ok bool, err error) {
	to, found := strings.CutPrefix(dir, quickPrefix)
	if !found {
		return "", false, nil
	}
	id, _, deeper := strings.Cut(to, "/")
	s, err := a.getShare(id)
	if err != nil || !s.Quick && !s.Pushed || s.Quick && deeper || s.OwnerID != u.ID || !a.shareInScope(u, s) {
		return "", true, errNotAllowed
	}
	if a.shareState(&s) != "active" {
		return "", true, errLinkEnded
	}
	if s.Pushed {
		abs, err = a.pushTo(s, to)
		return abs, true, err
	}
	abs = a.uploadDir(s)
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return "", true, errors.New("could not make room for the file")
	}
	return abs, true, nil
}

// sweepQuick deletes quick links that have expired, with their files, every hour.
func (a *App) sweepQuick(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		a.removeEndedQuick()
		a.sweepKept()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (a *App) removeEndedQuick() {
	rows, err := a.st.db.Query(`SELECT id FROM shares WHERE quick=1 AND expires>0 AND expires<=?`, now())
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if s, err := a.getShare(id); err == nil && a.purgeUploads(s) == nil {
			a.forgetShare(id)
		}
	}
	// folders left behind by links that are gone
	des, _ := os.ReadDir(a.quickRoot())
	for _, d := range des {
		if s, err := a.getShare(d.Name()); err != nil || !s.Quick {
			_ = os.RemoveAll(filepath.Join(a.quickRoot(), d.Name()))
		}
	}
}

// forgetShare removes a link's rows. Its activity stays in the log.
func (a *App) forgetShare(id string) {
	_, _ = a.st.exec(`DELETE FROM share_items WHERE share_id=?`, id)
	_, _ = a.st.exec(`DELETE FROM uploads WHERE dir=?`, quickPrefix+id)
	_, _ = a.st.exec(`DELETE FROM shares WHERE id=?`, id)
	a.forgetPeople(id)
}
