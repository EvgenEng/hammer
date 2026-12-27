package load

import (
	"context"
	"sync"
	"time"
)

// pacer hands out the moments at which requests may start, one every
// interval, so that the workers together never exceed the rate.
//
// A moment that has already passed is not made up for. If the server answers
// more slowly than the rate allows, the workers fall behind and the test
// simply runs at the speed they can keep; it never sends a burst to catch up.
type pacer struct {
	interval time.Duration

	mu   sync.Mutex
	next time.Time
}

// newPacer returns a pacer for rate requests per second.
func newPacer(rate float64) *pacer {
	return &pacer{interval: time.Duration(float64(time.Second) / rate)}
}

// wait blocks until the caller may send a request. It returns false when ctx
// ended first.
func (p *pacer) wait(ctx context.Context) bool {
	p.mu.Lock()
	now := time.Now()
	if p.next.Before(now) {
		p.next = now
	}
	at := p.next
	p.next = at.Add(p.interval)
	p.mu.Unlock()

	d := at.Sub(now)
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
