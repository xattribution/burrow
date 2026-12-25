package drive

import (
	"container/heap"
	"strings"
	"sync"
	"time"
)

// jobs is what the Windows drive still has to look at, the most urgent first. A program
// that touches thousands of files makes one job of them: the folder they are in.

type job struct {
	kind, path string
	dir        string // of a look: the folder
	due        time.Time
	at         int // in the heap
}

type jobQueue struct {
	mu    sync.Mutex
	heap  jobHeap
	byKey map[string]*job
	looks map[string]int // by folder
	wake  chan struct{}
}

const (
	jobLook    = "look"    // a local path that changed
	jobFolder  = "folder"  // a local folder in which much changed
	jobRefresh = "refresh" // a remote folder that changed
	jobScan    = "scan"    // a remote folder and everything in it that is known here

	manyLooks = 500 // in one folder
)

func newJobQueue() *jobQueue {
	return &jobQueue{byKey: map[string]*job{}, looks: map[string]int{}, wake: make(chan struct{}, 1)}
}

// add puts a job in. A look that is there already waits again from now, since a program
// is still busy with the file; anything else keeps the earlier time.
func (q *jobQueue) add(kind, path, dir string, in time.Duration) {
	key, due := kind+":"+low(path), time.Now().Add(in)
	q.mu.Lock()
	defer q.mu.Unlock()
	if kind == jobLook && q.byKey[jobFolder+":"+low(dir)] != nil {
		return
	}
	if j := q.byKey[key]; j != nil {
		if kind == jobLook || due.Before(j.due) {
			j.due = due
			heap.Fix(&q.heap, j.at)
		}
	} else {
		q.push(&job{kind: kind, path: path, dir: dir, due: due}, key)
		if kind == jobLook {
			if q.looks[low(dir)]++; q.looks[low(dir)] > manyLooks {
				for k, j := range q.byKey {
					if j.kind == jobLook && low(j.dir) == low(dir) {
						q.drop(k, j)
					}
				}
				q.push(&job{kind: jobFolder, path: dir, due: due}, jobFolder+":"+low(dir))
			}
		}
	}
	poke(q.wake)
}

func (q *jobQueue) push(j *job, key string) {
	q.byKey[key] = j
	heap.Push(&q.heap, j)
}

func (q *jobQueue) drop(key string, j *job) {
	delete(q.byKey, key)
	heap.Remove(&q.heap, j.at)
	if j.kind == jobLook {
		if q.looks[low(j.dir)]--; q.looks[low(j.dir)] <= 0 {
			delete(q.looks, low(j.dir))
		}
	}
}

// next takes the most urgent job, or says how long until there is one.
func (q *jobQueue) next() (j *job, wait time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.heap) == 0 {
		return nil, -1
	}
	j = q.heap[0]
	if wait = time.Until(j.due); wait > 0 {
		return nil, wait
	}
	q.drop(j.kind+":"+low(j.path), j)
	return j, 0
}

// soon reports whether something that changed here is about to be looked at.
func (q *jobQueue) soon() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.heap {
		if (j.kind == jobLook || j.kind == jobFolder) && time.Until(j.due) < 2*time.Second {
			return true
		}
	}
	return false
}

type jobHeap []*job

func (h jobHeap) Len() int           { return len(h) }
func (h jobHeap) Less(i, j int) bool { return h[i].due.Before(h[j].due) }
func (h jobHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i]; h[i].at, h[j].at = i, j }
func (h *jobHeap) Push(x any)        { j := x.(*job); j.at = len(*h); *h = append(*h, j) }
func (h *jobHeap) Pop() any {
	old := *h
	j := old[len(old)-1]
	old[len(old)-1] = nil
	*h = old[:len(old)-1]
	return j
}

func low(p string) string { return strings.ToLower(p) }

func poke(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// wait waits for a while (less than 0: for good), a poke or the end, which it reports.
func wait(done <-chan struct{}, wake <-chan struct{}, d time.Duration) (ended bool) {
	var c <-chan time.Time
	if d >= 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		c = t.C
	}
	select {
	case <-done:
		return true
	case <-wake:
	case <-c:
	}
	return false
}
