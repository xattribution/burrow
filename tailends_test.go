package main

import (
	"testing"
	"time"
)

func TestTailEndLevel(t *testing.T) {
	at := time.Now().Unix()
	for days, want := range map[float64]int{180: -1, 30.1: -1, 30: 30, 7.1: 30, 7: 7, 1.1: 7, 1: 1, 0.1: 1, 0: 0, -3: 0} {
		level, near := endLevel(at+int64(days*86400), at)
		if near != (want >= 0) || near && level != want {
			t.Errorf("%v days: %d, %v", days, level, near)
		}
	}
	for want, ways := range map[string][]string{"No other address leads to it.": nil, "After that it opens at a.": {"a"}, "After that it opens at a, b and c.": {"a", "b", "c"}} {
		if got := stillOpens(ways, false); got != want {
			t.Error(got)
		}
	}
}
