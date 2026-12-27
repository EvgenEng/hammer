// Package report prints the result of a load test for people to read.
package report

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/EvgenEng/hammer/internal/load"
)

// Write prints rep as a summary, the status codes, the errors and the latencies.
// Sections that have nothing to say are left out.
func Write(w io.Writer, rep load.Report) error {
	var b strings.Builder
	write := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }

	if rep.Interrupted {
		write("Interrupted: %d of %d requests had finished.\n\n", rep.Requests(), rep.Planned)
	}
	if rep.Requests() == 0 {
		write("No request finished.\n")
		_, err := io.WriteString(w, b.String())
		return err
	}

	write("Summary:\n")
	write("  Requests     %d\n", rep.Requests())
	write("  Duration     %s\n", Duration(rep.Elapsed))
	write("  Throughput   %.1f requests/s\n", rep.Throughput())
	write("  Received     %s\n", Bytes(rep.Bytes))
	if rep.Failed() > 0 {
		write("  Failed       %d\n", rep.Failed())
	}

	if len(rep.Statuses) > 0 {
		write("\nStatus codes:\n")
		codes := slices.Sorted(maps.Keys(rep.Statuses))
		width := len(strconv.Itoa(slices.Max(slices.Collect(maps.Values(rep.Statuses)))))
		for _, code := range codes {
			n := rep.Statuses[code]
			write("  %d   %*d   %5.1f%%\n", code, width, n, percent(n, rep.Requests()))
		}
	}

	if len(rep.Errors) > 0 {
		write("\nErrors:\n")
		msgs := slices.SortedFunc(maps.Keys(rep.Errors), func(a, b string) int {
			return cmp.Or(cmp.Compare(rep.Errors[b], rep.Errors[a]), cmp.Compare(a, b))
		})
		width := len(strconv.Itoa(rep.Errors[msgs[0]]))
		for _, msg := range msgs {
			write("  %*d   %s\n", width, rep.Errors[msg], msg)
		}
	}

	if rep.Responses() > 0 {
		write("\nLatency (requests that got a response):\n")
		write("  min    %s\n", Duration(rep.Min()))
		write("  mean   %s\n", Duration(rep.Mean()))
		write("  max    %s\n", Duration(rep.Max()))
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func percent(n, total int) float64 {
	return float64(n) * 100 / float64(total)
}

// Duration renders d with a unit that keeps three or four digits:
// "850 µs", "24.5 ms", "1.23 s".
func Duration(d time.Duration) string {
	switch {
	case d < time.Millisecond:
		return fmt.Sprintf("%d µs", d.Microseconds())
	case d < time.Second:
		return fmt.Sprintf("%.1f ms", float64(d)/float64(time.Millisecond))
	default:
		return fmt.Sprintf("%.2f s", d.Seconds())
	}
}

// Bytes renders a size in decimal units: "512 B", "1.2 kB", "3.4 MB".
func Bytes(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	f, suffix := float64(n), ""
	for _, s := range []string{"kB", "MB", "GB", "TB"} {
		f /= unit
		suffix = s
		if f < unit {
			break
		}
	}
	return fmt.Sprintf("%.1f %s", f, suffix)
}
