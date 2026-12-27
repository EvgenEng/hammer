package report

import (
	"bytes"
	"testing"
	"time"

	"github.com/EvgenEng/hammer/internal/load"
)

func ms(n ...float64) []time.Duration {
	out := make([]time.Duration, len(n))
	for i, v := range n {
		out[i] = time.Duration(v * float64(time.Millisecond))
	}
	return out
}

func TestWrite(t *testing.T) {
	tests := []struct {
		name string
		rep  load.Report
		want string
	}{
		{
			name: "responses and errors",
			rep: load.Report{
				Planned:   10,
				Statuses:  map[int]int{200: 6, 404: 1, 500: 1},
				Errors:    map[string]int{"connection refused": 1, "timeout": 2, "EOF": 1},
				Latencies: ms(1, 2, 3, 4, 5, 6, 7, 12),
				Bytes:     1_234_567,
				Elapsed:   2 * time.Second,
			},
			want: "Summary:\n" +
				"  Requests     12\n" +
				"  Duration     2.00 s\n" +
				"  Throughput   6.0 requests/s\n" +
				"  Received     1.2 MB\n" +
				"  Failed       4\n" +
				"\n" +
				"Status codes:\n" +
				"  200   6    50.0%\n" +
				"  404   1     8.3%\n" +
				"  500   1     8.3%\n" +
				"\n" +
				"Errors:\n" +
				"  2   timeout\n" +
				"  1   EOF\n" +
				"  1   connection refused\n" +
				"\n" +
				"Latency (requests that got a response):\n" +
				"  min    1.0 ms\n" +
				"  mean   5.0 ms\n" +
				"  max    12.0 ms\n",
		},
		{
			name: "only good responses",
			rep: load.Report{
				Planned:   3,
				Statuses:  map[int]int{200: 3},
				Latencies: ms(0.5, 0.7, 0.9),
				Bytes:     300,
				Elapsed:   500 * time.Millisecond,
			},
			want: "Summary:\n" +
				"  Requests     3\n" +
				"  Duration     500.0 ms\n" +
				"  Throughput   6.0 requests/s\n" +
				"  Received     300 B\n" +
				"\n" +
				"Status codes:\n" +
				"  200   3   100.0%\n" +
				"\n" +
				"Latency (requests that got a response):\n" +
				"  min    500 µs\n" +
				"  mean   700 µs\n" +
				"  max    900 µs\n",
		},
		{
			name: "only errors",
			rep: load.Report{
				Planned: 5,
				Errors:  map[string]int{"dial tcp 127.0.0.1:1: connect: connection refused": 5},
				Elapsed: time.Second,
			},
			want: "Summary:\n" +
				"  Requests     5\n" +
				"  Duration     1.00 s\n" +
				"  Throughput   5.0 requests/s\n" +
				"  Received     0 B\n" +
				"  Failed       5\n" +
				"\n" +
				"Errors:\n" +
				"  5   dial tcp 127.0.0.1:1: connect: connection refused\n",
		},
		{
			name: "interrupted",
			rep: load.Report{
				Planned:     1000,
				Interrupted: true,
				Statuses:    map[int]int{200: 2},
				Latencies:   ms(10, 20),
				Elapsed:     4 * time.Second,
			},
			want: "Interrupted: 2 of 1000 requests had finished.\n" +
				"\n" +
				"Summary:\n" +
				"  Requests     2\n" +
				"  Duration     4.00 s\n" +
				"  Throughput   0.5 requests/s\n" +
				"  Received     0 B\n" +
				"\n" +
				"Status codes:\n" +
				"  200   2   100.0%\n" +
				"\n" +
				"Latency (requests that got a response):\n" +
				"  min    10.0 ms\n" +
				"  mean   15.0 ms\n" +
				"  max    20.0 ms\n",
		},
		{
			name: "nothing finished",
			rep:  load.Report{Planned: 10, Interrupted: true},
			want: "Interrupted: 0 of 10 requests had finished.\n\nNo request finished.\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := Write(&buf, tt.rep); err != nil {
				t.Fatal(err)
			}
			if got := buf.String(); got != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

func TestDuration(t *testing.T) {
	tests := map[time.Duration]string{
		0:                        "0 µs",
		850 * time.Microsecond:   "850 µs",
		time.Millisecond:         "1.0 ms",
		24500 * time.Microsecond: "24.5 ms",
		999 * time.Millisecond:   "999.0 ms",
		time.Second:              "1.00 s",
		1234 * time.Millisecond:  "1.23 s",
		95 * time.Second:         "95.00 s",
	}
	for d, want := range tests {
		if got := Duration(d); got != want {
			t.Errorf("Duration(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestBytes(t *testing.T) {
	tests := map[int64]string{
		0:                 "0 B",
		999:               "999 B",
		1000:              "1.0 kB",
		1_234_567:         "1.2 MB",
		999_949:           "999.9 kB",
		5_000_000_000:     "5.0 GB",
		7_000_000_000_000: "7.0 TB",
	}
	for n, want := range tests {
		if got := Bytes(n); got != want {
			t.Errorf("Bytes(%d) = %q, want %q", n, got, want)
		}
	}
}
