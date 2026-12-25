// Package awake keeps a computer from going to sleep by itself while it has something
// to do. The screen may go dark, and closing a laptop still puts it to sleep.
package awake

import "sync"

var (
	mu    sync.Mutex
	held  int
	letGo func()
)

// Keep holds the computer awake until the returned function is called. why is shown by
// systems that list what keeps them awake.
func Keep(why string) (release func()) {
	mu.Lock()
	defer mu.Unlock()
	if held++; held == 1 {
		letGo = hold(why)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			mu.Lock()
			defer mu.Unlock()
			if held--; held == 0 {
				letGo()
			}
		})
	}
}
