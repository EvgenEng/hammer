package report

import (
	"encoding/json"
	"io"
	"math"
	"time"

	"github.com/EvgenEng/hammer/internal/load"
)

// jsonReport is the report as a program reads it. Times are in milliseconds
// and the field names do not change between versions.
type jsonReport struct {
	Requests        int            `json:"requests"`
	Planned         int            `json:"planned"`
	Failed          int            `json:"failed"`
	Interrupted     bool           `json:"interrupted"`
	TimedOut        bool           `json:"timed_out"`
	DurationSeconds float64        `json:"duration_seconds"`
	Throughput      float64        `json:"requests_per_second"`
	BytesReceived   int64          `json:"bytes_received"`
	Statuses        map[int]int    `json:"statuses"`
	Errors          map[string]int `json:"errors"`
	LatencyMs       *jsonLatency   `json:"latency_ms"`
	Histogram       []jsonBucket   `json:"histogram"`
}

type jsonLatency struct {
	Min  float64 `json:"min"`
	Mean float64 `json:"mean"`
	P50  float64 `json:"p50"`
	P90  float64 `json:"p90"`
	P95  float64 `json:"p95"`
	P99  float64 `json:"p99"`
	Max  float64 `json:"max"`
}

type jsonBucket struct {
	UpToMs float64 `json:"up_to_ms"`
	Count  int     `json:"count"`
}

// WriteJSON prints rep as one indented JSON object. Without a response the
// latency is null and the histogram is empty.
func WriteJSON(w io.Writer, rep load.Report) error {
	out := jsonReport{
		Requests:        rep.Requests(),
		Planned:         rep.Planned,
		Failed:          rep.Failed(),
		Interrupted:     rep.Interrupted,
		TimedOut:        rep.TimedOut,
		DurationSeconds: round(rep.Elapsed.Seconds(), 3),
		Throughput:      round(rep.Throughput(), 1),
		BytesReceived:   rep.Bytes,
		Statuses:        rep.Statuses,
		Errors:          rep.Errors,
		Histogram:       []jsonBucket{},
	}
	// A nil map would be written as null; a program wants an empty object.
	if out.Statuses == nil {
		out.Statuses = map[int]int{}
	}
	if out.Errors == nil {
		out.Errors = map[string]int{}
	}
	if rep.Responses() > 0 {
		out.LatencyMs = &jsonLatency{
			Min:  millis(rep.Min()),
			Mean: millis(rep.Mean()),
			P50:  millis(rep.Percentile(50)),
			P90:  millis(rep.Percentile(90)),
			P95:  millis(rep.Percentile(95)),
			P99:  millis(rep.Percentile(99)),
			Max:  millis(rep.Max()),
		}
		for _, b := range rep.Histogram(histogramBuckets) {
			out.Histogram = append(out.Histogram, jsonBucket{UpToMs: millis(b.Upper), Count: b.Count})
		}
	}

	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

// millis is d in milliseconds, rounded to a microsecond.
func millis(d time.Duration) float64 {
	return round(float64(d)/float64(time.Millisecond), 3)
}

func round(x float64, digits int) float64 {
	p := math.Pow10(digits)
	return math.Round(x*p) / p
}
