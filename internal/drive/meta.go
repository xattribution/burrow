package drive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Folder listings, in memory and in a small database, so names are there at once
// after a restart and while a device is off. The database is only a cache: a
// damaged one is thrown away. Edits on their way live in the outbox, not here.

const (
	listWait    = 3 * time.Second  // for a folder never seen before
	staleWait   = time.Second      // for one that is known to have changed
	refreshAge  = 10 * time.Second // a listing older than this is refreshed when used
	listLimit   = 30 * time.Second // a refresh in the background
	maxListings = 5000             // kept in memory
	fewListings = 100              // not worth forgetting
	listingRest = 10 * time.Minute // one that wasn't used for so long is only in the database
)

// listing is one folder. Its fields are guarded by Drive.mu.
type listing struct {
	at      time.Time // when the owner last answered
	entries map[string]Info
	stale   bool // the owner said something changed; in the database that is the time 0
	unsure  bool // the database says so
	dirty   bool // not in the database yet
	used    time.Time
}

type refreshing struct {
	again bool // something changed while it ran; under Drive.mu
	done  chan struct{}
	err   error
	start time.Time
}

func openMeta(file string) (*sql.DB, error) {
	open := func() (*sql.DB, error) {
		db, err := sql.Open("sqlite", "file:"+file+"?_pragma=busy_timeout(2000)&_pragma=locking_mode(EXCLUSIVE)&_pragma=synchronous(NORMAL)")
		if err != nil {
			return nil, err
		}
		db.SetMaxOpenConns(1)
		for _, q := range []string{
			`CREATE TABLE IF NOT EXISTS dirs (path TEXT PRIMARY KEY, at INTEGER NOT NULL, entries BLOB NOT NULL) WITHOUT ROWID`,
			// a write takes the lock, and exclusive mode keeps it until close
			`CREATE TABLE IF NOT EXISTS lock (one INTEGER PRIMARY KEY, at INTEGER)`,
			fmt.Sprintf(`INSERT OR REPLACE INTO lock(one,at) VALUES(1,%d)`, time.Now().Unix()),
		} {
			if _, err := db.Exec(q); err != nil {
				db.Close()
				return nil, err
			}
		}
		return db, nil
	}
	db, err := open()
	if err == nil {
		return db, nil
	}
	if strings.Contains(err.Error(), "locked") || strings.Contains(err.Error(), "BUSY") {
		return nil, errors.New("another copy of the app is already running this drive")
	}
	for _, s := range []string{"", "-journal", "-wal", "-shm"} {
		_ = os.Remove(file + s)
	}
	return open()
}

// known returns the listing of dir if there is one, from memory or the database.
// d.mu is held.
func (d *Drive) known(dir string) *listing {
	l := d.dirs[dir]
	if l == nil {
		var at int64
		var data []byte
		var list []Info
		if d.db.QueryRow(`SELECT at,entries FROM dirs WHERE path=?`, dir).Scan(&at, &data) != nil || json.Unmarshal(data, &list) != nil {
			return nil
		}
		l = &listing{at: time.UnixMilli(at), entries: make(map[string]Info, len(list)), stale: at == 0, unsure: at == 0}
		for _, i := range list {
			l.entries[i.Name] = i
		}
		if len(d.dirs) >= maxListings {
			d.forgetLocked(0)
		}
		d.dirs[dir] = l
	}
	l.used = time.Now()
	return l
}

// forgetUnused drops the listings nobody used for a while from memory, and reports
// whether there are some to look at again later.
func (d *Drive) forgetUnused(age time.Duration) (more bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.dirs) > fewListings {
		d.forgetLocked(age)
	}
	return len(d.dirs) > fewListings
}

func (d *Drive) forgetLocked(age time.Duration) {
	cut := time.Now().Add(-age)
	for p, l := range d.dirs {
		// one that is out of date has to stay known as that
		if !l.dirty && (!l.stale || l.unsure) && !l.used.After(cut) && d.refreshes[p] == nil {
			delete(d.dirs, p)
		}
	}
}

// outdated reports whether the owner of dir has to be asked for it.
func (d *Drive) outdated(dir string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	l := d.known(dir)
	return l == nil || l.stale
}

// persist writes changed listings to the database.
func (d *Drive) persist() {
	type row struct {
		path string
		at   int64
		list []Info
	}
	var rows []row
	d.mu.Lock()
	for p, l := range d.dirs {
		if !l.dirty {
			continue
		}
		l.dirty, l.unsure = false, l.stale
		r := row{p, l.at.UnixMilli(), make([]Info, 0, len(l.entries))}
		if l.stale {
			r.at = 0
		}
		for _, i := range l.entries {
			r.list = append(r.list, i)
		}
		rows = append(rows, r)
	}
	d.mu.Unlock()
	if len(rows) == 0 {
		return
	}
	tx, err := d.db.Begin()
	if err != nil {
		return
	}
	for _, r := range rows {
		if b, err := json.Marshal(r.list); err == nil {
			_, _ = tx.Exec(`INSERT OR REPLACE INTO dirs(path,at,entries) VALUES(?,?,?)`, r.path, r.at, b)
		}
	}
	if err := tx.Commit(); err != nil {
		d.log("drive: the folder cache couldn't be written: %v", err)
		d.mu.Lock()
		for _, r := range rows { // with the next change
			if l := d.dirs[r.path]; l != nil {
				l.dirty = true
				d.doubt(r.path, l)
			}
		}
		d.mu.Unlock()
	}
}

// forgetTree drops the listings of dir and everything below it. d.mu is held.
func (d *Drive) forgetTree(dir string) {
	for p := range d.dirs {
		if under(p, dir) {
			delete(d.dirs, p)
		}
	}
	_, _ = d.db.Exec(`DELETE FROM dirs WHERE path=? OR (path>=? AND path<?)`, dir, dir+"/", dir+"0")
}

// moveTree renames the listings of dir and everything below it. d.mu is held.
func (d *Drive) moveTree(from, to string) {
	d.forgetTree(to)
	for p, l := range d.dirs {
		if under(p, from) {
			delete(d.dirs, p)
			d.dirs[to+p[len(from):]] = l
		}
	}
	_, _ = d.db.Exec(`UPDATE dirs SET path=? || substr(path,?) WHERE path=? OR (path>=? AND path<?)`,
		to, len([]rune(from))+1, from, from+"/", from+"0")
}

// doubt has the database say that dir has to be asked for again, until it is written the
// next time: a crash before that must not bring an older listing back. d.mu is held.
func (d *Drive) doubt(dir string, l *listing) {
	if !l.unsure {
		_, err := d.db.Exec(`UPDATE dirs SET at=0 WHERE path=?`, dir)
		l.unsure = err == nil
	}
}

// edit changes a known listing after something was done here. d.mu is held.
func (d *Drive) edit(dir string, f func(map[string]Info)) {
	if l := d.known(dir); l != nil {
		d.doubt(dir, l)
		f(l.entries)
		l.dirty = true
		poke(d.dirty)
	}
	d.touch(dir)
}

// touch says that something was done in dir, so an answer that is on its way may be from
// before that; gen is how to tell. d.mu is held.
func (d *Drive) touch(dir string) {
	d.count++
	if len(d.gens) >= 1000 {
		clear(d.gens)
		d.floor = d.count
	}
	d.gens[dir] = d.count
}

func (d *Drive) gen(dir string) int { return max(d.gens[dir], d.floor) }

// refresh asks the owner for a folder. Several callers share one question.
func (d *Drive) refresh(dir string) *refreshing {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.refreshLocked(dir)
}

func (d *Drive) refreshLocked(dir string) *refreshing {
	if r := d.refreshes[dir]; r != nil {
		return r
	}
	r := &refreshing{done: make(chan struct{}), start: time.Now()}
	if d.closed {
		r.err = ErrClosed
		close(r.done)
		return r
	}
	d.refreshes[dir] = r
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		for {
			r.err = d.ask(dir)
			d.mu.Lock()
			again := r.again && r.err == nil && !d.closed
			if r.again = false; !again {
				delete(d.refreshes, dir)
				d.mu.Unlock()
				break
			}
			d.mu.Unlock()
		}
		close(r.done)
	}()
	return r
}

func (d *Drive) ask(dir string) error {
	for try := 0; ; try++ {
		d.mu.Lock()
		gen := d.gen(dir)
		if l := d.known(dir); l != nil {
			l.stale = false // what changes from here on asks again
		}
		d.mu.Unlock()
		list, err := limited(d, d.ctx, dir, listLimit, listLimit, func(ctx context.Context) ([]Info, error) { return d.fs.List(ctx, dir) })
		d.mu.Lock()
		moved := d.gen(dir) != gen
		if moved && err == nil && (try < 3 || d.known(dir) != nil) {
			// Something was done here meanwhile, so this answer may be from before. What is known
			// has it already and stays until the folder keeps still.
			d.mu.Unlock()
			if try >= 3 {
				select {
				case <-d.ctx.Done():
					return ErrClosed
				case <-time.After(min(100*time.Millisecond<<min(try-3, 6), 5*time.Second)):
				}
			}
			continue
		}
		if err != nil {
			if l := d.dirs[dir]; l != nil {
				l.stale = true
			}
			gone := errors.Is(err, ErrNotExist) && dir != ""
			if gone {
				d.forgetTree(dir)
				parent, name := split(dir)
				d.edit(parent, func(m map[string]Info) { delete(m, name) })
			}
			d.mu.Unlock()
			if gone {
				parent, _ := split(dir)
				d.changed(parent)
			}
			return err
		}
		diff := d.applyLocked(dir, list)
		d.dirs[dir].stale = moved
		d.mu.Unlock()
		if diff {
			d.changed(dir)
		}
		return nil
	}
}

// applyLocked makes list the content of dir and reports whether it differs.
func (d *Drive) applyLocked(dir string, list []Info) bool {
	next := make(map[string]Info, len(list))
	for _, i := range list {
		if goodName(i.Name) && !junkName(i.Name) {
			if i.Dir {
				i.Size = 0
			}
			next[i.Name] = i
		}
	}
	old := d.known(dir)
	diff := old == nil || len(old.entries) != len(next)
	if old != nil {
		for n, o := range old.entries {
			i, ok := next[n]
			if ok && i == o {
				continue
			}
			diff = true
			if o.Dir && (!ok || !i.Dir) {
				d.forgetTree(join(dir, n))
			}
			if !o.Dir && (!ok || i.Version() != o.Version()) {
				go d.blocks.drop(fileKey(join(dir, n), o.Version()))
			}
		}
		old.entries, old.at = next, time.Now()
		old.dirty = old.dirty || diff || old.unsure
		if old.dirty {
			poke(d.dirty)
		}
		return diff
	}
	d.dirs[dir] = &listing{at: time.Now(), entries: next, dirty: true, used: time.Now()}
	poke(d.dirty)
	return true
}

// dir makes sure dir has a listing, and one that isn't known to be out of date if
// its owner answers soon. After a nil error, d.known(dir) is there.
func (d *Drive) dir(ctx context.Context, dir string) error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return ErrClosed
	}
	l := d.known(dir)
	on := d.online(dir)
	var r *refreshing
	wait := listWait
	switch {
	case l == nil && !on:
		d.mu.Unlock()
		return ErrOffline
	case l == nil:
		r = d.refreshLocked(dir)
	case !on:
		d.mu.Unlock()
		return nil
	case l.stale:
		r = d.refreshLocked(dir)
		wait = staleWait - time.Since(r.start) // one wait per question, not one per caller
	case time.Since(l.at) > refreshAge:
		d.refreshLocked(dir)
		d.mu.Unlock()
		return nil
	default:
		d.mu.Unlock()
		return nil
	}
	d.mu.Unlock()
	t := time.NewTimer(wait)
	defer t.Stop()
	err := error(ErrTimeout)
	select {
	case <-r.done:
		if err = r.err; err == nil {
			return nil
		}
	case <-t.C:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if l != nil && !isAny(err, ErrNotExist, ErrNotDir) {
		return nil // what was known is better than nothing
	}
	return err
}

func (d *Drive) online(p string) bool {
	if p == "" {
		return true
	}
	ok, _ := d.fs.Online(p)
	return ok
}

// watch follows the changes other devices make.
func (d *Drive) watch(ch <-chan string) {
	defer d.wg.Done()
	if ch == nil {
		return
	}
	for {
		select {
		case <-d.ctx.Done():
			return
		case p, ok := <-ch:
			if !ok {
				return
			}
			if dev, ok := strings.CutSuffix(p, "/"); ok {
				d.kick()
				if d.hooks.back != nil {
					d.hooks.back(dev)
				}
				d.sharesOf(dev)
				continue
			}
			d.remoteChange(strings.Trim(p, "/"))
		}
	}
}

// sharesOf asks a device for its shared folders. Which ones there are isn't in its log of
// changes.
func (d *Drive) sharesOf(dev string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.known(dev) != nil && d.online(dev) {
		d.refreshLocked(dev)
	}
}

func (d *Drive) remoteChange(p string) {
	if parts := strings.SplitN(p, "/", 3); len(parts) > 1 {
		d.mu.Lock()
		l := d.known(parts[0])
		isNew := l != nil && !l.entries[parts[1]].Dir
		d.mu.Unlock()
		if isNew {
			d.sharesOf(parts[0])
		}
	}
	d.mu.Lock()
	d.touch(p)         // an answer that is on its way may be from before the change
	if depth(p) == 1 { // everything of the device may have changed
		_, _ = d.db.Exec(`UPDATE dirs SET at=0 WHERE path=? OR (path>=? AND path<?)`, p, p+"/", p+"0")
		for q, l := range d.dirs {
			if under(q, p) {
				l.stale, l.unsure = true, true
			}
		}
		d.kick()
	}
	l := d.known(p)
	if l != nil {
		if !l.stale {
			l.stale, l.dirty = true, true // the news isn't told twice, also not after a restart
			poke(d.dirty)
		}
		if d.online(p) {
			// one that is running may be past its last look, so it looks once more
			if r := d.refreshes[p]; r != nil {
				r.again = true
			} else {
				d.refreshLocked(p)
			}
		}
	}
	d.mu.Unlock()
	if depth(p) <= 1 {
		d.changed(p) // also tells an adapter that the device is there again
	}
}
