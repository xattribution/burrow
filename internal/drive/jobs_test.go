package drive

import (
	"fmt"
	"testing"
	"time"
)

func TestJobQueue(t *testing.T) {
	q := newJobQueue()
	if j, pause := q.next(); j != nil || pause >= 0 {
		t.Fatalf("an empty queue gave %v and %v: it must wait until it is woken", j, pause)
	}
	q.add(jobRefresh, "later", "", time.Hour)
	q.add(jobLook, "/d/a", "/d", 20*time.Millisecond)
	q.add(jobScan, "now", "", 0)
	if j, _ := q.next(); j == nil || j.path != "now" {
		t.Fatalf("got %+v first", j)
	}
	if j, pause := q.next(); j != nil || pause <= 0 || pause > 20*time.Millisecond {
		t.Fatalf("got %+v, wait %v", j, pause)
	}
	q.add(jobLook, "/D/A", "/D", 0) // the same file on Windows
	if j, _ := q.next(); j == nil || j.kind != jobLook {
		t.Fatalf("got %+v", j)
	}
	q.add(jobRefresh, "later", "", 0) // sooner after all
	if j, _ := q.next(); j == nil || j.path != "later" {
		t.Fatalf("got %+v", j)
	}

	// A program that touches very many files in one folder makes one job of them.
	for i := range 20000 {
		q.add(jobLook, fmt.Sprintf("/big/%d", i), "/big", 0)
	}
	q.add(jobLook, "/other/x", "/other", 0)
	kinds := map[string]int{}
	for j, _ := q.next(); j != nil; j, _ = q.next() {
		kinds[j.kind]++
	}
	if kinds[jobFolder] != 1 || kinds[jobLook] != 1 {
		t.Errorf("jobs: %v", kinds)
	}
	if len(q.byKey)+len(q.looks)+len(q.heap) != 0 {
		t.Errorf("left behind: %d %d %d", len(q.byKey), len(q.looks), len(q.heap))
	}
}
