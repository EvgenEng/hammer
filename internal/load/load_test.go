package load

import (
	"context"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunCountsEveryRequest(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := hits.Add(1)
		if n%4 == 0 {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("hello")) // 5 bytes
	}))
	defer srv.Close()

	rep, err := Run(context.Background(), Config{URL: srv.URL, Requests: 100, Concurrency: 7})
	if err != nil {
		t.Fatal(err)
	}

	if got := hits.Load(); got != 100 {
		t.Errorf("the server saw %d requests, want exactly 100", got)
	}
	if rep.Requests() != 100 || rep.Responses() != 100 || rep.Failed() != 0 || rep.Interrupted {
		t.Errorf("report: requests %d, responses %d, failed %d, interrupted %t",
			rep.Requests(), rep.Responses(), rep.Failed(), rep.Interrupted)
	}
	if rep.Statuses[200] != 75 || rep.Statuses[500] != 25 {
		t.Errorf("statuses = %v, want 75 x 200 and 25 x 500", rep.Statuses)
	}
	// 75 bodies of "hello" and 25 of "boom\n".
	if want := int64(75*5 + 25*5); rep.Bytes != want {
		t.Errorf("bytes = %d, want %d", rep.Bytes, want)
	}
	if rep.Planned != 100 || rep.Elapsed <= 0 || rep.Throughput() <= 0 {
		t.Errorf("planned %d, elapsed %v, throughput %v", rep.Planned, rep.Elapsed, rep.Throughput())
	}
	if rep.Min() > rep.Mean() || rep.Mean() > rep.Max() || rep.Min() < 0 || rep.Max() <= 0 {
		t.Errorf("latencies: min %v, mean %v, max %v", rep.Min(), rep.Mean(), rep.Max())
	}
}

func TestRunNeverExceedsConcurrency(t *testing.T) {
	const workers = 5
	var inFlight, peak atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}))
	defer srv.Close()

	if _, err := Run(context.Background(), Config{URL: srv.URL, Requests: 60, Concurrency: workers}); err != nil {
		t.Fatal(err)
	}
	if got := peak.Load(); got > workers || got < 2 {
		t.Errorf("peak concurrency = %d, want from 2 to %d", got, workers)
	}
}

func TestRunLowersConcurrencyToRequests(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()

	rep, err := Run(context.Background(), Config{URL: srv.URL, Requests: 3, Concurrency: 50})
	if err != nil || rep.Requests() != 3 || hits.Load() != 3 {
		t.Errorf("requests %d, hits %d, err %v", rep.Requests(), hits.Load(), err)
	}
}

func TestRunReusesConnections(t *testing.T) {
	var (
		mu    sync.Mutex
		conns int
	)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			mu.Lock()
			conns++
			mu.Unlock()
		}
	}
	srv.Start()
	defer srv.Close()

	if _, err := Run(context.Background(), Config{URL: srv.URL, Requests: 200, Concurrency: 4}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	// A worker may dial while another one is still putting its connection
	// back, so a few more than 4 are fine; one per request is not.
	if conns > 20 {
		t.Errorf("%d connections for 200 requests from 4 workers: they were not reused", conns)
	}
}

func TestRunDoesNotFollowRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer srv.Close()

	rep, err := Run(context.Background(), Config{URL: srv.URL, Requests: 5, Concurrency: 2})
	if err != nil || rep.Statuses[http.StatusFound] != 5 {
		t.Errorf("statuses = %v, err %v; want five 302", rep.Statuses, err)
	}
}

func TestRunGroupsErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	addr := srv.URL
	srv.Close() // nothing listens there any more

	rep, err := Run(context.Background(), Config{URL: addr, Requests: 20, Concurrency: 4})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Failed() != 20 || rep.Responses() != 0 || len(rep.Errors) != 1 {
		t.Errorf("failed %d, responses %d, errors %v; want 20 equal failures", rep.Failed(), rep.Responses(), rep.Errors)
	}
	for msg := range rep.Errors {
		// Linux says "connection refused", Windows "actively refused it".
		if want := "refused"; !strings.Contains(msg, want) {
			t.Errorf("error %q does not mention %q", msg, want)
		}
		if strings.Contains(msg, addr) {
			t.Errorf("error %q repeats the URL", msg)
		}
	}
	if rep.Min() != 0 || rep.Mean() != 0 || rep.Max() != 0 {
		t.Error("there are latencies without responses")
	}
}

func TestRunTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)

	rep, err := Run(context.Background(), Config{URL: srv.URL, Requests: 6, Concurrency: 3, Timeout: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Errors["timeout"] != 6 {
		t.Errorf("errors = %v, want 6 timeouts", rep.Errors)
	}
}

func TestRunInterrupted(t *testing.T) {
	var hits atomic.Int64
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 10 {
			cancel() // the user presses Ctrl+C
		}
		time.Sleep(2 * time.Millisecond)
	}))
	defer srv.Close()

	rep, err := Run(ctx, Config{URL: srv.URL, Requests: 100_000, Concurrency: 4})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Interrupted || rep.Planned != 100_000 {
		t.Errorf("interrupted %t, planned %d", rep.Interrupted, rep.Planned)
	}
	if rep.Requests() < 5 || rep.Requests() > 1000 {
		t.Errorf("%d requests finished, want only a few", rep.Requests())
	}
	// Requests cut off by the cancelation are not counted as errors.
	if rep.Failed() != 0 {
		t.Errorf("errors after cancel: %v", rep.Errors)
	}
}

func TestRunAlreadyCanceled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a request was sent after cancel")
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rep, err := Run(ctx, Config{URL: srv.URL, Requests: 10, Concurrency: 2})
	if err != nil || rep.Requests() != 0 || !rep.Interrupted {
		t.Errorf("requests %d, interrupted %t, err %v", rep.Requests(), rep.Interrupted, err)
	}
}

func TestRunProgress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		time.Sleep(10 * time.Millisecond)
	}))
	defer srv.Close()

	var (
		mu    sync.Mutex
		calls []Progress
	)
	_, err := Run(context.Background(), Config{
		URL: srv.URL, Requests: 40, Concurrency: 2,
		ProgressEvery: 20 * time.Millisecond,
		Progress: func(p Progress) {
			mu.Lock()
			calls = append(calls, p)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) < 2 {
		t.Fatalf("progress was reported %d times", len(calls))
	}
	for i := 1; i < len(calls); i++ {
		if calls[i].Done < calls[i-1].Done || calls[i].Elapsed <= calls[i-1].Elapsed {
			t.Errorf("progress went backwards: %v then %v", calls[i-1], calls[i])
		}
	}
	if calls[len(calls)-1].Done > 40 {
		t.Errorf("more done than planned: %v", calls[len(calls)-1])
	}
}

func TestValidate(t *testing.T) {
	ok := Config{URL: "http://localhost:8080/x", Requests: 10, Concurrency: 2}
	if err := ok.Validate(); err != nil {
		t.Fatalf("a good config was refused: %v", err)
	}

	timed := ok
	timed.Requests, timed.Duration = 0, time.Minute
	if err := timed.Validate(); err != nil {
		t.Fatalf("a config with only a duration was refused: %v", err)
	}

	tests := []struct {
		name string
		edit func(*Config)
		want string
	}{
		{"no scheme", func(c *Config) { c.URL = "localhost:8080" }, "http://"},
		{"ftp", func(c *Config) { c.URL = "ftp://example.com" }, "http://"},
		{"no host", func(c *Config) { c.URL = "http://" }, "no host"},
		{"garbage", func(c *Config) { c.URL = "http://exa mple.com" }, "bad URL"},
		{"no requests", func(c *Config) { c.Requests = 0 }, "requests"},
		{"negative requests", func(c *Config) { c.Requests = -1 }, "requests"},
		{"negative duration", func(c *Config) { c.Duration = -time.Second }, "duration"},
		{"too long", func(c *Config) { c.Duration = MaxDuration + time.Second }, "duration"},
		{"too many requests", func(c *Config) { c.Requests = MaxRequests + 1 }, "requests"},
		{"no workers", func(c *Config) { c.Concurrency = 0 }, "workers"},
		{"too many workers", func(c *Config) { c.Concurrency = MaxConcurrency + 1 }, "workers"},
		{"negative timeout", func(c *Config) { c.Timeout = -1 }, "timeout"},
		{"negative rate", func(c *Config) { c.Rate = -1 }, "rate"},
		{"rate is not a number", func(c *Config) { c.Rate = math.NaN() }, "rate"},
		{"rate too high", func(c *Config) { c.Rate = MaxRate + 1 }, "rate"},
		{"bad method", func(c *Config) { c.Method = "GE T" }, "method"},
		{"big body", func(c *Config) { c.Body = make([]byte, MaxBody+1) }, "body"},
		{"bad header name", func(c *Config) { c.Header = http.Header{"Bad Name": {"x"}} }, "header name"},
		{"header with a line break", func(c *Config) { c.Header = http.Header{"X-A": {"a\r\nX-B: b"}} }, "header X-A"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := ok
			tt.edit(&c)
			err := c.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Validate() = %v, want an error about %q", err, tt.want)
			}
			if _, err := Run(context.Background(), c); err == nil {
				t.Error("Run accepted a bad config")
			}
		})
	}
}

func TestRunDuration(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	rep, err := Run(context.Background(), Config{URL: srv.URL, Duration: 200 * time.Millisecond, Concurrency: 4})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.TimedOut || rep.Interrupted {
		t.Errorf("TimedOut = %v, Interrupted = %v, want true and false", rep.TimedOut, rep.Interrupted)
	}
	if rep.Planned != 0 || rep.Requests() == 0 {
		t.Errorf("Planned = %d, requests = %d", rep.Planned, rep.Requests())
	}
	if rep.Elapsed < 150*time.Millisecond { // the clock of a CI runner is coarse, so no exact limit
		t.Errorf("the test ended after %v, before the limit", rep.Elapsed)
	}
	if rep.Failed() != 0 {
		t.Errorf("%d requests failed: %v", rep.Failed(), rep.Errors)
	}
}

func TestRunRequestsBeforeDuration(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	rep, err := Run(context.Background(), Config{URL: srv.URL, Requests: 20, Duration: time.Minute, Concurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
	if rep.TimedOut || rep.Interrupted || rep.Requests() != 20 {
		t.Errorf("TimedOut = %v, Interrupted = %v, requests = %d", rep.TimedOut, rep.Interrupted, rep.Requests())
	}
}

func TestRunDurationBeforeRequests(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	rep, err := Run(context.Background(), Config{URL: srv.URL, Requests: 50, Duration: 100 * time.Millisecond, Concurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.TimedOut || rep.Interrupted {
		t.Errorf("TimedOut = %v, Interrupted = %v, want true and false", rep.TimedOut, rep.Interrupted)
	}
	if rep.Planned != 50 || rep.Requests() >= 50 {
		t.Errorf("Planned = %d, requests = %d", rep.Planned, rep.Requests())
	}
}

func TestRunDurationInterrupted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cfg := Config{URL: srv.URL, Duration: time.Minute, Concurrency: 2}
	cfg.Progress = func(p Progress) {
		if p.Done > 0 {
			cancel()
		}
	}
	cfg.ProgressEvery = time.Millisecond
	rep, err := Run(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Interrupted || rep.TimedOut {
		t.Errorf("Interrupted = %v, TimedOut = %v, want true and false", rep.Interrupted, rep.TimedOut)
	}
}

func TestRunSendsMethodHeadersAndBody(t *testing.T) {
	type seen struct {
		method, auth, host, ctype string
		body                      string
		length                    int64
	}
	var mu sync.Mutex
	var got []seen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, seen{r.Method, r.Header.Get("Authorization"), r.Host, r.Header.Get("Content-Type"), string(b), r.ContentLength})
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	h := http.Header{}
	h.Add("Authorization", "Bearer abc")
	h.Add("Content-Type", "application/json")
	h.Add("Host", "api.example.test")
	cfg := Config{URL: srv.URL, Method: "POST", Header: h, Body: []byte(`{"a":1}`), Requests: 12, Concurrency: 4}
	rep, err := Run(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Statuses[201] != 12 {
		t.Fatalf("statuses: %v, errors: %v", rep.Statuses, rep.Errors)
	}
	want := seen{"POST", "Bearer abc", "api.example.test", "application/json", `{"a":1}`, 7}
	if len(got) != 12 {
		t.Fatalf("the server saw %d requests", len(got))
	}
	for i, g := range got {
		if g != want { // every request, not only the first, carries the whole body
			t.Errorf("request %d: %+v, want %+v", i, g, want)
		}
	}
	if len(h) != 3 {
		t.Error("Run changed the header of the config")
	}
}

func TestRunDefaultsToGet(t *testing.T) {
	var method atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { method.Store(r.Method) }))
	defer srv.Close()

	if _, err := Run(context.Background(), Config{URL: srv.URL, Requests: 1, Concurrency: 1}); err != nil {
		t.Fatal(err)
	}
	if method.Load() != "GET" {
		t.Errorf("method %v", method.Load())
	}
}

func TestRunRate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	// 20 requests at 100 a second: the 20th may start 190 ms after the first,
	// however many workers are ready.
	rep, err := Run(context.Background(), Config{URL: srv.URL, Requests: 20, Concurrency: 8, Rate: 100})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Requests() != 20 {
		t.Fatalf("%d requests", rep.Requests())
	}
	if rep.Elapsed < 150*time.Millisecond {
		t.Errorf("20 requests took %v, the rate was not kept", rep.Elapsed)
	}
}

func TestRunRateWithDuration(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	rep, err := Run(context.Background(), Config{URL: srv.URL, Duration: 300 * time.Millisecond, Concurrency: 4, Rate: 50})
	if err != nil {
		t.Fatal(err)
	}
	// About 15 requests; the exact number depends on the clock, so only the
	// ceiling is sharp: an unlimited test would send thousands.
	if n := rep.Requests(); n < 5 || n > 25 {
		t.Errorf("%d requests in 300 ms at 50 a second", n)
	}
}

func TestRunRateStopsWaitingWhenCanceled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	// One request a second would take 100 seconds.
	rep, err := Run(ctx, Config{URL: srv.URL, Requests: 100, Concurrency: 5, Rate: 1})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("the workers did not stop waiting for their turn")
	}
	if !rep.Interrupted {
		t.Error("not marked as interrupted")
	}
}
