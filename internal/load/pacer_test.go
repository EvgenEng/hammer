package load

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestPacerSpacesTheCallers(t *testing.T) {
	p := newPacer(200) // every 5 ms
	var (
		mu    sync.Mutex
		times []time.Time
		wg    sync.WaitGroup
	)
	for range 6 {
		wg.Go(func() {
			if !p.wait(context.Background()) {
				t.Error("wait gave up")
			}
			mu.Lock()
			times = append(times, time.Now())
			mu.Unlock()
		})
	}
	wg.Wait()

	first, last := times[0], times[0]
	for _, x := range times {
		if x.Before(first) {
			first = x
		}
		if x.After(last) {
			last = x
		}
	}
	if d := last.Sub(first); d < 15*time.Millisecond { // five gaps of 5 ms, with a lot of slack for a coarse clock
		t.Errorf("six callers were let through within %v", d)
	}
}

func TestPacerDoesNotMakeUpForLostTime(t *testing.T) {
	p := newPacer(100) // every 10 ms
	p.wait(context.Background())
	time.Sleep(50 * time.Millisecond) // the workers were busy

	start := time.Now()
	p.wait(context.Background()) // the moment that passed is gone: no wait
	p.wait(context.Background()) // the next one is a full interval away
	if d := time.Since(start); d < 5*time.Millisecond {
		t.Errorf("two requests after a pause went out within %v: that is a burst", d)
	}
}

func TestPacerCanceled(t *testing.T) {
	p := newPacer(0.5) // every 2 s
	p.wait(context.Background())

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if p.wait(ctx) {
		t.Error("wait returned true for a canceled context")
	}
}
