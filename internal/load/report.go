package load

import (
	"math"
	"time"
)

// Report is what a test found out.
type Report struct {
	// Planned is the number of requests the test was asked to send, or zero when only the time was limited.
	Planned int
	// Statuses counts the responses by HTTP status code.
	Statuses map[int]int
	// Errors counts the requests that got no response, by the message of the error.
	Errors map[string]int
	// Latencies are the times of the requests that got a response, sorted.
	// A latency runs from sending the request to reading the last byte of the body.
	Latencies []time.Duration
	// Bytes is the size of all the response bodies.
	Bytes int64
	// Elapsed is the time of the whole test.
	Elapsed time.Duration
	// Interrupted is set when the context ended before the test was done.
	Interrupted bool
	// TimedOut is set when the time limit ended the test.
	TimedOut bool
}

// Responses is the number of requests that got a response, whatever its status.
func (r Report) Responses() int { return len(r.Latencies) }

// Failed is the number of requests that got no response.
func (r Report) Failed() int {
	n := 0
	for _, c := range r.Errors {
		n += c
	}
	return n
}

// Requests is the number of requests that finished, with or without a response.
func (r Report) Requests() int { return r.Responses() + r.Failed() }

// Throughput is the number of finished requests per second.
func (r Report) Throughput() float64 {
	if r.Elapsed <= 0 {
		return 0
	}
	return float64(r.Requests()) / r.Elapsed.Seconds()
}

// Min is the shortest latency, or zero when there was no response.
func (r Report) Min() time.Duration {
	if len(r.Latencies) == 0 {
		return 0
	}
	return r.Latencies[0]
}

// Max is the longest latency, or zero when there was no response.
func (r Report) Max() time.Duration {
	if len(r.Latencies) == 0 {
		return 0
	}
	return r.Latencies[len(r.Latencies)-1]
}

// Mean is the average latency, or zero when there was no response.
func (r Report) Mean() time.Duration {
	if len(r.Latencies) == 0 {
		return 0
	}
	var sum time.Duration
	for _, l := range r.Latencies {
		sum += l
	}
	return sum / time.Duration(len(r.Latencies))
}

// Percentile returns the latency that p percent of the responses were as
// fast as or faster than (the nearest-rank method), or zero when there was no
// response. p is from 0 to 100.
func (r Report) Percentile(p float64) time.Duration {
	n := len(r.Latencies)
	if n == 0 {
		return 0
	}
	rank := int(math.Ceil(p / 100 * float64(n)))
	return r.Latencies[min(max(rank, 1), n)-1]
}

// histogramRange is how many times the longest latency may exceed the start of
// the histogram scale.
const histogramRange = 1000

// Bucket is one bar of a histogram: the responses that took longer than the
// previous bucket's Upper and at most Upper.
type Bucket struct {
	Upper time.Duration
	Count int
}

// Histogram splits the latencies into n buckets whose widths grow by a
// constant factor up to the longest latency. Latencies of a real service
// spread over orders of magnitude, and equal widths would put nearly all of
// them into the first bucket. The scale starts at the shortest latency, but
// at no less than a thousandth of the longest: a clock that reads zero for a
// fast response would otherwise stretch the scale over empty buckets, and the
// few responses below that point simply count in the first bucket. It returns
// nil when there was no response, and a single bucket when all the latencies
// are alike.
func (r Report) Histogram(n int) []Bucket {
	if len(r.Latencies) == 0 || n < 1 {
		return nil
	}
	hi := r.Max()
	lo := max(r.Min(), hi/histogramRange, time.Microsecond)
	if hi <= lo {
		return []Bucket{{Upper: hi, Count: len(r.Latencies)}}
	}

	buckets := make([]Bucket, n)
	ratio := math.Pow(float64(hi)/float64(lo), 1/float64(n))
	bound := float64(lo)
	for i := range buckets {
		bound *= ratio
		buckets[i].Upper = time.Duration(math.Round(bound))
	}
	buckets[n-1].Upper = hi // no rounding error at the end

	i := 0
	for _, l := range r.Latencies { // sorted, so the bucket index never goes back
		for l > buckets[i].Upper && i < n-1 {
			i++
		}
		buckets[i].Count++
	}
	return buckets
}
