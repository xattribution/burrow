package drive

import (
	"container/list"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Blocks of files that were read, kept on disk up to a limit and the last few in
// memory. A block belongs to one version of one file, so it never goes stale; the
// ones that weren't used for longest go first.

const (
	blockSize = 512 << 10
	memBlocks = 64
	memRest   = 20 * time.Second
)

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

type blockKey struct {
	file string // fileKey
	idx  int64
}

type blockEntry struct {
	key  blockKey
	size int64
	seen time.Time // when the file's time was last moved
}

type blockCache struct {
	dir   string
	limit int64

	mu    sync.Mutex
	used  int64
	order *list.List // of *blockEntry, most recently used first
	index map[string]map[int64]*list.Element

	mem      map[blockKey]*list.Element
	memOrder *list.List // of memBlock
	idle     *time.Timer
}

type memBlock struct {
	key  blockKey
	data []byte
}

func fileKey(path string, v Version) string {
	h := sha256.New()
	h.Write([]byte(path))
	var b [17]byte
	binary.BigEndian.PutUint64(b[1:], uint64(v.Size))
	binary.BigEndian.PutUint64(b[9:], uint64(v.Mtime))
	h.Write(b[:])
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func openBlocks(dir string, limit int64) (*blockCache, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	c := &blockCache{dir: dir, limit: limit, order: list.New(), index: map[string]map[int64]*list.Element{}, mem: map[blockKey]*list.Element{}, memOrder: list.New()}
	var all []*blockEntry
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return nil
		}
		idx, perr := strconv.ParseInt(e.Name(), 10, 64)
		fi, ierr := e.Info()
		file := filepath.Base(filepath.Dir(p))
		if perr != nil || ierr != nil || len(file) != 32 {
			_ = os.Remove(p) // a half-written block
			return nil
		}
		all = append(all, &blockEntry{blockKey{file, idx}, fi.Size(), fi.ModTime()})
		return nil
	})
	sort.Slice(all, func(i, j int) bool { return all[i].seen.After(all[j].seen) })
	for _, e := range all {
		c.addLocked(e, false)
	}
	c.mu.Lock()
	c.evictLocked()
	c.mu.Unlock()
	return c, nil
}

func (c *blockCache) path(k blockKey) string {
	return filepath.Join(c.dir, k.file[:2], k.file, strconv.FormatInt(k.idx, 10))
}

func (c *blockCache) addLocked(e *blockEntry, front bool) {
	m := c.index[e.key.file]
	if m == nil {
		m = map[int64]*list.Element{}
		c.index[e.key.file] = m
	}
	if old := m[e.key.idx]; old != nil {
		c.used -= old.Value.(*blockEntry).size
		c.order.Remove(old)
	}
	if front {
		m[e.key.idx] = c.order.PushFront(e)
	} else {
		m[e.key.idx] = c.order.PushBack(e)
	}
	c.used += e.size
}

func (c *blockCache) dropLocked(el *list.Element) {
	e := el.Value.(*blockEntry)
	c.order.Remove(el)
	c.used -= e.size
	m := c.index[e.key.file]
	delete(m, e.key.idx)
	p := c.path(e.key)
	_ = os.Remove(p)
	if len(m) == 0 {
		delete(c.index, e.key.file)
		_ = os.Remove(filepath.Dir(p))
	}
}

func (c *blockCache) evictLocked() {
	for c.used > c.limit && c.order.Len() > 0 {
		c.dropLocked(c.order.Back())
	}
}

// rest gives the memory back.
func (c *blockCache) rest() {
	c.mu.Lock()
	much := len(c.mem) > memBlocks/4
	clear(c.mem)
	c.memOrder.Init()
	c.mu.Unlock()
	if much { // after a big copy; by itself Go would keep it for minutes
		debug.FreeOSMemory()
	}
}

func (c *blockCache) rememberLocked(k blockKey, data []byte) {
	if c.idle == nil {
		c.idle = time.AfterFunc(memRest, c.rest)
	} else {
		c.idle.Reset(memRest)
	}
	if el := c.mem[k]; el != nil {
		c.memOrder.MoveToFront(el)
		return
	}
	c.mem[k] = c.memOrder.PushFront(memBlock{k, data})
	for c.memOrder.Len() > memBlocks {
		el := c.memOrder.Back()
		delete(c.mem, el.Value.(memBlock).key)
		c.memOrder.Remove(el)
	}
}

func (c *blockCache) has(k blockKey) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mem[k] != nil || c.index[k.file][k.idx] != nil
}

// get returns a block, or nil. The caller must not change it.
func (c *blockCache) get(k blockKey) []byte {
	c.mu.Lock()
	if el := c.mem[k]; el != nil {
		c.memOrder.MoveToFront(el)
		c.mu.Unlock()
		return el.Value.(memBlock).data
	}
	el := c.index[k.file][k.idx]
	touch := false
	if el != nil {
		c.order.MoveToFront(el)
		if e := el.Value.(*blockEntry); time.Since(e.seen) > 10*time.Minute {
			e.seen, touch = time.Now(), true
		}
	}
	c.mu.Unlock()
	if el == nil {
		return nil
	}
	p := c.path(k)
	b, err := os.ReadFile(p)
	// The checksum catches a block that a power cut left half written.
	if n := len(b) - 4; err == nil && n > 0 && crc32.Checksum(b[:n], castagnoli) == binary.BigEndian.Uint32(b[n:]) {
		if touch {
			now := time.Now()
			_ = os.Chtimes(p, now, now)
		}
		c.mu.Lock()
		c.rememberLocked(k, b[:n:n])
		c.mu.Unlock()
		return b[:n:n]
	}
	c.mu.Lock()
	if cur := c.index[k.file][k.idx]; cur == el {
		c.dropLocked(el)
	}
	c.mu.Unlock()
	return nil
}

// put keeps a block. A cache that can't be written (a full disk) isn't an error for
// whoever is reading.
func (c *blockCache) put(k blockKey, data []byte) {
	if len(data) == 0 {
		return
	}
	c.mu.Lock()
	c.rememberLocked(k, data)
	c.mu.Unlock()
	size := int64(len(data) + 4)
	if size > c.limit {
		return
	}
	p := c.path(k)
	if os.MkdirAll(filepath.Dir(p), 0o700) != nil {
		return
	}
	f, err := os.CreateTemp(filepath.Dir(p), "part-")
	if err != nil {
		return
	}
	_, err = f.Write(data)
	if err == nil {
		_, err = f.Write(binary.BigEndian.AppendUint32(nil, crc32.Checksum(data, castagnoli)))
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		err = os.Rename(f.Name(), p)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		if isNoSpace(err) { // make room for next time
			c.limit = max(c.used/2, blockSize)
			c.evictLocked()
		}
		return
	}
	c.addLocked(&blockEntry{k, size, time.Now()}, true)
	c.evictLocked()
}

// drop forgets every block of a version of a file.
func (c *blockCache) drop(file string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, el := range c.index[file] {
		c.dropLocked(el)
	}
	for k, el := range c.mem {
		if k.file == file {
			c.memOrder.Remove(el)
			delete(c.mem, k)
		}
	}
}

func (c *blockCache) size() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.used
}

func isNoSpace(err error) bool {
	return err != nil && (isAny(err, ErrNoSpace) || osNoSpace(err) || strings.Contains(err.Error(), "no space left"))
}
