package clock

import (
	"sync"
	"testing"
	"time"
)

func TestFakeConcurrentAdvance(t *testing.T) {
	start := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	f := NewFake(start)
	var source Clock = f
	if !source.Now().Equal(start) {
		t.Fatal("fake must start at the injected instant")
	}
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() {
			f.Advance(time.Minute)
			_ = f.Now()
		})
	}
	wg.Wait()
	if got := source.Now(); !got.Equal(start.Add(100 * time.Minute)) {
		t.Fatalf("concurrent increments were lost: %v", got)
	}
	reset := start.Add(-24 * time.Hour)
	f.Set(reset)
	if !source.Now().Equal(reset) {
		t.Fatal("Set must replace time without waiting")
	}
}

func TestReal(t *testing.T) {
	before := time.Now()
	var source Clock = Real{}
	now := source.Now()
	if now.Before(before) || now.After(time.Now()) {
		t.Fatal("real clock must return wall-clock time")
	}
}
