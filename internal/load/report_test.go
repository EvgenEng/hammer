package load

import (
	"testing"
	"time"
)

// latencies returns the durations 1 ms, 2 ms, ... n ms, already sorted.
func latencies(n int) []time.Duration {
	out := make([]time.Duration, n)
	for i := range out {
		out[i] = time.Duration(i+1) * time.Millisecond
	}
	return out
}

func TestPercentile(t *testing.T) {
	r := Report{Latencies: latencies(100)}
	tests := []struct {
		p    float64
		want time.Duration
	}{
		{0, time.Millisecond}, // the rank is raised to the first value
		{1, time.Millisecond},
		{50, 50 * time.Millisecond},
		{90, 90 * time.Millisecond},
		{95, 95 * time.Millisecond},
		{99, 99 * time.Millisecond},
		{99.5, 100 * time.Millisecond},
		{100, 100 * time.Millisecond},
	}
	for _, tt := range tests {
		if got := r.Percentile(tt.p); got != tt.want {
			t.Errorf("Percentile(%v) = %v, want %v", tt.p, got, tt.want)
		}
	}

	// With few values a high percentile is the largest one.
	small := Report{Latencies: latencies(3)}
	if got := small.Percentile(99); got != 3*time.Millisecond {
		t.Errorf("Percentile(99) of three values = %v", got)
	}
	if got := small.Percentile(50); got != 2*time.Millisecond {
		t.Errorf("Percentile(50) of three values = %v", got)
	}
	if got := (Report{}).Percentile(50); got != 0 {
		t.Errorf("Percentile of nothing = %v", got)
	}
}

func TestHistogram(t *testing.T) {
	// Latencies from 1 ms to 1000 ms with a decade in each third of the range.
	var lat []time.Duration
	for _, ms := range []int{1, 1, 2, 3, 5, 8, 13, 30, 100, 400, 1000} {
		lat = append(lat, time.Duration(ms)*time.Millisecond)
	}
	r := Report{Latencies: lat}

	h := r.Histogram(3)
	if len(h) != 3 {
		t.Fatalf("got %d buckets, want 3", len(h))
	}
	// The ratio is 10 per bucket: up to 10 ms, up to 100 ms, up to 1000 ms.
	want := []Bucket{
		{Upper: 10 * time.Millisecond, Count: 6},
		{Upper: 100 * time.Millisecond, Count: 3},
		{Upper: 1000 * time.Millisecond, Count: 2},
	}
	for i, b := range h {
		d := b.Upper - want[i].Upper
		if d < -time.Microsecond || d > time.Microsecond || b.Count != want[i].Count {
			t.Errorf("bucket %d = %+v, want %+v", i, b, want[i])
		}
	}
	if h[2].Upper != r.Max() {
		t.Errorf("the last bucket ends at %v, not at the maximum %v", h[2].Upper, r.Max())
	}

	// Whatever the number of buckets, every response is counted once.
	for _, n := range []int{1, 2, 7, 10, 50} {
		total := 0
		for _, b := range r.Histogram(n) {
			total += b.Count
		}
		if total != len(lat) {
			t.Errorf("%d buckets count %d responses, want %d", n, total, len(lat))
		}
	}
}

func TestHistogramEdges(t *testing.T) {
	if h := (Report{}).Histogram(10); h != nil {
		t.Errorf("no responses: %v", h)
	}
	if h := (Report{Latencies: latencies(3)}).Histogram(0); h != nil {
		t.Errorf("no buckets asked for: %v", h)
	}

	same := Report{Latencies: []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}}
	if h := same.Histogram(10); len(h) != 1 || h[0].Count != 3 || h[0].Upper != time.Millisecond {
		t.Errorf("equal latencies: %v", h)
	}

	// A zero latency (a coarse clock) must not break the logarithmic scale.
	zero := Report{Latencies: []time.Duration{0, 0, time.Millisecond}}
	total := 0
	for _, b := range zero.Histogram(5) {
		total += b.Count
	}
	if total != 3 {
		t.Errorf("zero latencies lost: counted %d of 3", total)
	}
}
