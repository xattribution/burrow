//go:build amd64 || arm64

package drive

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"burrow/internal/drive/cloudfiles"
)

// Our icon in Explorer's Status column, next to Windows' own, with the name of the device
// a file is on. Setting it takes some milliseconds a file, so it happens behind
// everything else: a folder is listed first and gets its icons after, the folder that
// was opened last before the others.

//go:embed mark.ico
var markIcon []byte

type marks struct {
	d    *Drive
	root string
	icon string
	file string // what is left to do, for the next start
	wake chan struct{}

	mu    sync.Mutex
	stack []*markTask // the last one is next
	left  marksLeft
	off   bool // this Windows takes no marks
}

// marksLeft is kept on disk. Without the file nothing has a mark yet.
type marksLeft struct {
	Icon    string   `json:"icon"`
	All     bool     `json:"all,omitempty"` // instead of a long list
	Folders []string `json:"folders,omitempty"`
}

type markTask struct {
	dir   string
	names []string
	read  bool // names has been filled
	deep  bool
	due   time.Time
	tries int
}

// newMarks returns nil when there can't be any; every method takes that.
func newMarks(d *Drive, root string) *marks {
	m := &marks{d: d, root: root, icon: filepath.Join(d.opt.Dir, "mark.ico"), file: filepath.Join(d.opt.Dir, "marks.json"), wake: make(chan struct{}, 1)}
	if err := writeFile(m.icon, markIcon, false); err != nil {
		d.log("drive: no icons in the Status column: %v", err)
		return nil
	}
	// Before Windows can ask for anything: that would replace the file.
	var before marksLeft
	b, _ := os.ReadFile(m.file)
	known := json.Unmarshal(b, &before) == nil && before.Icon == m.icon
	m.left.Icon = m.icon
	if !known || before.All { // not known: a drive from before there were marks, or a new one
		m.add(&markTask{dir: root, deep: true})
	}
	for _, dir := range before.Folders {
		m.add(&markTask{dir: dir})
	}
	return m
}

// folder marks what is in a folder Windows is about to list.
func (m *marks) folder(dir string) {
	m.add(&markTask{dir: dir, due: time.Now().Add(200 * time.Millisecond)})
}

// one marks a single file or folder.
func (m *marks) one(p string) {
	m.add(&markTask{dir: filepath.Dir(p), names: []string{filepath.Base(p)}, read: true})
}

func (m *marks) add(t *markTask) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.off {
		return
	}
	m.stack = append(m.stack, t)
	if !m.left.All && (t.deep || !slices.Contains(m.left.Folders, t.dir)) {
		m.left.Folders = append(m.left.Folders, t.dir)
		if t.deep || len(m.left.Folders) > 100 {
			m.left.All, m.left.Folders = true, nil
		}
		m.save()
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// done takes a finished task away.
func (m *marks) done(t *markTask) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stack = slices.DeleteFunc(m.stack, func(o *markTask) bool { return o == t })
	switch {
	case len(m.stack) == 0:
		m.left.All, m.left.Folders = false, nil
	case m.left.All || slices.ContainsFunc(m.stack, func(o *markTask) bool { return o.dir == t.dir }):
		return
	default:
		m.left.Folders = slices.DeleteFunc(m.left.Folders, func(dir string) bool { return dir == t.dir })
	}
	m.save()
}

// moved is told when a folder has another name: what was to be done under the old one
// is done under the new one.
func (m *marks) moved(from, to string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	open := slices.ContainsFunc(m.stack, func(t *markTask) bool { return low(t.dir) == low(from) || strings.HasPrefix(low(t.dir), low(from)+`\`) })
	m.mu.Unlock()
	if open {
		m.add(&markTask{dir: to, deep: true})
	}
}

func (m *marks) save() {
	b, _ := json.Marshal(m.left)
	_ = writeFile(m.file, b, false)
}

// forget is for a drive that is gone.
func (m *marks) forget() {
	if m != nil {
		_ = os.Remove(m.file)
	}
}

func (m *marks) next() (t *markTask, wait time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	wait = time.Hour
	for i := len(m.stack) - 1; i >= 0; i-- {
		d := time.Until(m.stack[i].due)
		if d <= 0 {
			return m.stack[i], 0
		}
		wait = min(wait, d)
	}
	return nil, wait
}

func (m *marks) run(ctx context.Context) {
	markers := map[string]*cloudfiles.Marker{} // by device
	good, bad := 0, 0
	for ctx.Err() == nil {
		t, wait := m.next()
		if t == nil {
			select {
			case <-ctx.Done():
			case <-m.wake:
			case <-time.After(wait):
			}
			continue
		}
		if !t.read && !m.fill(t) {
			continue
		}
		if len(t.names) == 0 {
			m.done(t)
			continue
		}
		p := filepath.Join(t.dir, t.names[0])
		t.names = t.names[1:]
		fi, err := os.Lstat(p)
		if err != nil {
			continue
		}
		// A file that isn't sent yet gets its mark when it is.
		st, err := cloudfiles.GetState(p)
		if err != nil || !st.Placeholder || !fi.IsDir() && !st.InSync {
			continue
		}
		if t.deep && fi.IsDir() && !st.Partial {
			m.mu.Lock()
			m.stack = append(m.stack, &markTask{dir: p, deep: true}) // the folder above is done after it
			m.mu.Unlock()
		}
		device, _, _ := strings.Cut(strings.TrimPrefix(p[len(m.root):], `\`), `\`)
		k := markers[device]
		if k == nil {
			if k, err = cloudfiles.NewMarker(device, m.icon+",0"); err == nil {
				markers[device] = k
			}
		}
		if err == nil {
			err = k.Set(p, fi.IsDir())
		}
		switch {
		case err == nil:
			good++
		case errors.Is(err, os.ErrNotExist):
		default:
			if bad++; bad == 1 {
				m.d.log("drive: no icon in the Status column: %v", err)
			}
			if good == 0 && bad == 20 {
				m.mu.Lock()
				m.off, m.stack = true, nil // until the next start
				m.mu.Unlock()
				return
			}
		}
	}
}

// fill reads the names in a task's folder, or puts the task off until Windows has them.
func (m *marks) fill(t *markTask) bool {
	st, err := cloudfiles.GetState(t.dir)
	if err == nil && st.Partial && !t.deep && t.tries < 300 {
		t.tries++
		m.mu.Lock()
		t.due = time.Now().Add(time.Second)
		m.mu.Unlock()
		return false
	}
	t.read = true
	if err != nil || st.Partial {
		return true
	}
	es, _ := os.ReadDir(t.dir)
	sort.SliceStable(es, func(i, j int) bool { return es[i].IsDir() && !es[j].IsDir() }) // the way Explorer shows them
	for _, e := range es {
		t.names = append(t.names, e.Name())
	}
	return true
}
