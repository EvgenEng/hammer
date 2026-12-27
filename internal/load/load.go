// Package load sends many HTTP requests to one URL from a pool of workers
// and collects what came back.
//
// The workers share nothing but a counter that hands out request numbers and
// a channel that carries their results to a single collector goroutine, so
// the statistics need no locks.
package load

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Limits that catch a mistyped flag rather than a real need.
const (
	MaxRequests    = 10_000_000
	MaxConcurrency = 10_000
	MaxDuration    = 24 * time.Hour
)

// Config describes a load test.
type Config struct {
	// URL is the address to request with GET. It must be http or https.
	URL string
	// Requests is how many requests to send in total. Zero means no limit,
	// which needs a Duration to stop the test.
	Requests int
	// Duration is how long the test may last; zero means no time limit.
	// When it ends the requests in flight are dropped, as after a cancelation,
	// but the test counts as finished, not as interrupted. With both
	// Requests and Duration the test stops at whichever comes first.
	Duration time.Duration
	// Concurrency is how many requests may be in flight at once. It is
	// lowered to Requests when it is higher.
	Concurrency int
	// Timeout limits one request from start to the end of the body; zero means no limit.
	Timeout time.Duration
	// Client sends the requests. The default is a client that reuses
	// connections and does not follow redirects, so that a redirect is
	// reported as the answer it is.
	Client *http.Client
	// Progress, when set, is called from the collector about every
	// ProgressEvery (one second if that is zero) while the test runs.
	Progress      func(Progress)
	ProgressEvery time.Duration
}

// Progress is how far a running test has come.
type Progress struct {
	Done    int
	Elapsed time.Duration
}

// Validate checks the config and tells what is wrong with it.
func (c Config) Validate() error {
	u, err := url.Parse(c.URL)
	switch {
	case err != nil:
		return fmt.Errorf("bad URL: %w", errors.Unwrap(err))
	case u.Scheme != "http" && u.Scheme != "https":
		return fmt.Errorf("bad URL %q: it must start with http:// or https://", c.URL)
	case u.Host == "":
		return fmt.Errorf("bad URL %q: no host", c.URL)
	case c.Requests < 0 || c.Requests > MaxRequests || (c.Requests == 0 && c.Duration == 0):
		return fmt.Errorf("the number of requests must be from 1 to %d", MaxRequests)
	case c.Duration < 0 || c.Duration > MaxDuration:
		return fmt.Errorf("the duration must be up to %v", MaxDuration)
	case c.Concurrency < 1 || c.Concurrency > MaxConcurrency:
		return fmt.Errorf("the number of workers must be from 1 to %d", MaxConcurrency)
	case c.Timeout < 0:
		return errors.New("the timeout cannot be negative")
	}
	return nil
}

// Run sends the requests and returns the report. Canceling ctx stops the
// test early: requests in flight are dropped, not counted, and the report
// covers what had finished, with Interrupted set. The time limit of the
// config stops the test the same way but sets TimedOut instead.
func Run(ctx context.Context, cfg Config) (Report, error) {
	if err := cfg.Validate(); err != nil {
		return Report{}, err
	}
	workers := cfg.Concurrency
	if cfg.Requests > 0 {
		workers = min(workers, cfg.Requests)
	}
	parent := ctx
	if cfg.Duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cfg.Duration)
		defer cancel()
	}
	client := cfg.Client
	if client == nil {
		client = newClient(workers, cfg.Timeout)
	}

	results := make(chan result, workers)
	var (
		handed atomic.Int64
		wg     sync.WaitGroup
	)
	start := time.Now()
	for range workers {
		wg.Go(func() {
			for ctx.Err() == nil && (cfg.Requests == 0 || handed.Add(1) <= int64(cfg.Requests)) {
				r := send(ctx, client, cfg.URL)
				if r.canceled {
					return
				}
				results <- r
			}
		})
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	rep := collect(results, cfg, start)
	rep.Planned = cfg.Requests
	rep.TimedOut = cfg.Duration > 0 && ctx.Err() != nil && parent.Err() == nil
	rep.Interrupted = parent.Err() != nil && (cfg.Requests == 0 || rep.Requests() < cfg.Requests)
	return rep, nil
}

// result is the outcome of one request.
type result struct {
	status   int
	bytes    int64
	latency  time.Duration
	err      string
	canceled bool
}

func send(ctx context.Context, client *http.Client, target string) result {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return result{err: describe(err)}
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return result{canceled: true}
		}
		return result{err: describe(err)}
	}
	defer resp.Body.Close()

	// The body has to be read to the end, or the connection cannot be reused.
	n, err := io.Copy(io.Discard, resp.Body)
	if err != nil {
		if ctx.Err() != nil {
			return result{canceled: true}
		}
		return result{err: describe(err)}
	}
	return result{status: resp.StatusCode, bytes: n, latency: time.Since(start)}
}

// describe turns an error of the HTTP client into a short message that does
// not repeat the URL, so that equal failures are counted together.
func describe(err error) string {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err.Error()
	}
	return err.Error()
}

// collect reads results until the channel is closed.
func collect(results <-chan result, cfg Config, start time.Time) Report {
	rep := Report{Statuses: make(map[int]int), Errors: make(map[string]int)}

	// A nil channel never delivers, which switches the progress reports off.
	var tick <-chan time.Time
	if cfg.Progress != nil {
		every := cfg.ProgressEvery
		if every <= 0 {
			every = time.Second
		}
		t := time.NewTicker(every)
		defer t.Stop()
		tick = t.C
	}

	done := 0
	for {
		select {
		case r, ok := <-results:
			if !ok {
				rep.Elapsed = time.Since(start)
				slices.Sort(rep.Latencies)
				return rep
			}
			done++
			if r.err != "" {
				rep.Errors[r.err]++
				continue
			}
			rep.Statuses[r.status]++
			rep.Latencies = append(rep.Latencies, r.latency)
			rep.Bytes += r.bytes
		case <-tick:
			cfg.Progress(Progress{Done: done, Elapsed: time.Since(start)})
		}
	}
}

func newClient(workers int, timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Keep a connection for every worker, or the test would spend its time on handshakes.
	transport.MaxIdleConns = workers
	transport.MaxIdleConnsPerHost = workers
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
