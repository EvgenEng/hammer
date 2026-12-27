package report

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/EvgenEng/hammer/internal/load"
)

func decode(t *testing.T, rep load.Report) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteJSON(&buf, rep); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, buf.String())
	}
	return got
}

func TestWriteJSON(t *testing.T) {
	got := decode(t, load.Report{
		Planned:   10,
		Statuses:  map[int]int{200: 7, 503: 1},
		Errors:    map[string]int{"timeout": 2},
		Latencies: ms(1, 2, 3, 4, 5, 6, 7, 12),
		Bytes:     1500,
		Elapsed:   2 * time.Second,
	})

	want := map[string]any{
		"requests":            10.0,
		"planned":             10.0,
		"failed":              2.0,
		"interrupted":         false,
		"timed_out":           false,
		"duration_seconds":    2.0,
		"requests_per_second": 5.0,
		"bytes_received":      1500.0,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}

	statuses := got["statuses"].(map[string]any)
	if statuses["200"] != 7.0 || statuses["503"] != 1.0 {
		t.Errorf("statuses = %v", statuses)
	}
	if got["errors"].(map[string]any)["timeout"] != 2.0 {
		t.Errorf("errors = %v", got["errors"])
	}

	lat := got["latency_ms"].(map[string]any)
	for k, v := range map[string]float64{"min": 1, "mean": 5, "p50": 4, "p99": 12, "max": 12} {
		if lat[k] != v {
			t.Errorf("latency_ms.%s = %v, want %v", k, lat[k], v)
		}
	}

	hist := got["histogram"].([]any)
	if len(hist) != histogramBuckets {
		t.Fatalf("%d buckets", len(hist))
	}
	total := 0.0
	for _, b := range hist {
		total += b.(map[string]any)["count"].(float64)
	}
	if total != 8 {
		t.Errorf("the histogram counts %v responses, want 8", total)
	}
	if last := hist[len(hist)-1].(map[string]any)["up_to_ms"]; last != 12.0 {
		t.Errorf("the last bucket ends at %v ms, want 12", last)
	}
}

func TestWriteJSONWithoutResponses(t *testing.T) {
	got := decode(t, load.Report{
		Planned:     5,
		Interrupted: true,
		Errors:      map[string]int{"timeout": 1},
		Elapsed:     time.Second,
	})
	if got["latency_ms"] != nil {
		t.Errorf("latency_ms = %v, want null", got["latency_ms"])
	}
	if h, ok := got["histogram"].([]any); !ok || len(h) != 0 {
		t.Errorf("histogram = %v, want []", got["histogram"])
	}
	if s, ok := got["statuses"].(map[string]any); !ok || len(s) != 0 {
		t.Errorf("statuses = %v, want {}", got["statuses"])
	}
	if got["interrupted"] != true {
		t.Error("interrupted is lost")
	}
}

func TestWriteJSONIsStable(t *testing.T) {
	rep := load.Report{Statuses: map[int]int{500: 1, 200: 2, 404: 3}, Latencies: ms(1, 2), Elapsed: time.Second}
	var a, b bytes.Buffer
	if err := WriteJSON(&a, rep); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(&b, rep); err != nil {
		t.Fatal(err)
	}
	if a.String() != b.String() {
		t.Error("two runs wrote different text")
	}
	if !strings.Contains(a.String(), "\"200\": 2,\n    \"404\": 3,\n    \"500\": 1") {
		t.Errorf("the status codes are not in order:\n%s", a.String())
	}
}
