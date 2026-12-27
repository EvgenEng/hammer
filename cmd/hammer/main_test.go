package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EvgenEng/hammer/internal/load"
)

// hammer runs the command with the given arguments.
func hammer(ctx context.Context, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(ctx, args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRunTest(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	code, out, errOut := hammer(context.Background(), "-n", "30", "-c", "4", srv.URL)
	if code != exitOK || errOut != "" {
		t.Fatalf("exit code %d, stderr %q", code, errOut)
	}
	if hits.Load() != 30 {
		t.Errorf("the server saw %d requests, want 30", hits.Load())
	}
	for _, want := range []string{
		"Hammering " + srv.URL + " with 30 requests from 4 workers\n\n",
		"  Requests     30\n",
		"  200   30   100.0%\n",
		"Latency",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\r") {
		t.Error("a progress line was written to a pipe")
	}
}

func TestFlagsAfterURL(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()

	code, out, _ := hammer(context.Background(), srv.URL, "-n", "7", "-c", "2")
	if code != exitOK || hits.Load() != 7 || !strings.Contains(out, "7 requests from 2 workers") {
		t.Errorf("exit code %d, hits %d, output:\n%s", code, hits.Load(), out)
	}
}

func TestFewerRequestsThanWorkers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	_, out, _ := hammer(context.Background(), "-n", "3", "-c", "50", srv.URL)
	if !strings.Contains(out, "3 requests from 3 workers") {
		t.Errorf("the header must show the real number of workers:\n%s", out)
	}
}

func TestNoResponses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()

	code, out, _ := hammer(context.Background(), "-n", "5", url)
	if code != exitFail || !strings.Contains(out, "Failed       5") || !strings.Contains(out, "refused") {
		t.Errorf("exit code %d, output:\n%s", code, out)
	}
}

func TestErrorStatusIsStillAnAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	code, out, _ := hammer(context.Background(), "-n", "5", srv.URL)
	if code != exitOK || !strings.Contains(out, "  503   5   100.0%") {
		t.Errorf("exit code %d, output:\n%s", code, out)
	}
}

func TestInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		if hits.Add(1) == 5 {
			cancel()
		}
		time.Sleep(time.Millisecond)
	}))
	defer srv.Close()

	code, out, _ := hammer(ctx, "-n", "1000000", "-c", "2", srv.URL)
	if code != exitOK || !strings.Contains(out, "Interrupted: ") || !strings.Contains(out, "of 1000000 requests had finished.") {
		t.Errorf("exit code %d, output:\n%s", code, out)
	}
}

func TestUsageErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no URL", nil, "give the URL"},
		{"two URLs", []string{"http://a.example", "http://b.example"}, "give one URL, not 2"},
		{"no scheme", []string{"localhost:8080"}, "http://"},
		{"zero requests", []string{"-n", "0", "http://localhost:1"}, "requests must be from 1"},
		{"zero workers", []string{"-c", "0", "http://localhost:1"}, "workers must be from 1"},
		{"negative timeout", []string{"-timeout", "-1s", "http://localhost:1"}, "timeout"},
		{"not a number", []string{"-n", "many", "http://localhost:1"}, "invalid value"},
		{"unknown flag", []string{"-nope", "http://localhost:1"}, "not defined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out, errOut := hammer(context.Background(), tt.args...)
			if code != exitUsage || out != "" || !strings.Contains(errOut, tt.want) {
				t.Errorf("exit code %d, stdout %q, stderr %q; want %d, nothing, and %q", code, out, errOut, exitUsage, tt.want)
			}
		})
	}
}

func TestHelp(t *testing.T) {
	code, out, errOut := hammer(context.Background(), "-h")
	if code != exitOK || out != "" {
		t.Errorf("exit code %d, stdout %q", code, out)
	}
	for _, want := range []string{"Usage: hammer [flags] URL", "-c int", "-n int", "-timeout duration", "Exit status", "Ctrl+C"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("help does not mention %q:\n%s", want, errOut)
		}
	}
}

func TestVersion(t *testing.T) {
	code, out, errOut := hammer(context.Background(), "-version")
	if code != exitOK || errOut != "" || !strings.HasPrefix(out, "hammer ") {
		t.Errorf("exit code %d, stdout %q, stderr %q", code, out, errOut)
	}
	// The version does not need a URL.
	if code, _, _ := hammer(context.Background(), "-version", "-n", "5"); code != exitOK {
		t.Errorf("exit code %d with other flags", code)
	}
}

func TestProgressBar(t *testing.T) {
	var buf bytes.Buffer
	p := newProgressBar(&buf, 1000, 0)

	p.clear() // nothing drawn yet, nothing to erase
	if buf.Len() != 0 {
		t.Fatalf("clear wrote %q before any progress", buf.String())
	}

	p.update(load.Progress{Done: 250, Elapsed: 2 * time.Second})
	first := buf.String()
	if want := "\r  2.0 s   250 of 1000 requests   125 requests/s"; first != want {
		t.Errorf("first update = %q, want %q", first, want)
	}

	buf.Reset()
	p.update(load.Progress{Done: 5, Elapsed: 10 * time.Second})
	if got := buf.String(); len(got) != len(first) || !strings.HasPrefix(got, "\r  10.0 s   5 of 1000 requests") {
		t.Errorf("a shorter line must be padded to cover the longer one: %q", got)
	}

	buf.Reset()
	p.clear()
	if got := buf.String(); got != "\r"+strings.Repeat(" ", len(first)-1)+"\r" {
		t.Errorf("clear = %q", got)
	}
}

func TestProgressBarWithTimeLimit(t *testing.T) {
	var buf bytes.Buffer

	newProgressBar(&buf, 0, 30*time.Second).update(load.Progress{Done: 100, Elapsed: 2 * time.Second})
	if want := "\r  2.0 s of 30s   100 requests   50 requests/s"; buf.String() != want {
		t.Errorf("time limit only: %q, want %q", buf.String(), want)
	}

	buf.Reset()
	newProgressBar(&buf, 1000, 30*time.Second).update(load.Progress{Done: 100, Elapsed: 2 * time.Second})
	if want := "\r  2.0 s of 30s   100 of 1000 requests   50 requests/s"; buf.String() != want {
		t.Errorf("both limits: %q, want %q", buf.String(), want)
	}
}

func TestBanner(t *testing.T) {
	base := load.Config{URL: "http://x", Concurrency: 10}
	tests := []struct {
		name     string
		requests int
		duration time.Duration
		want     string
	}{
		{"requests", 200, 0, "Hammering http://x with 200 requests from 10 workers"},
		{"few requests", 3, 0, "Hammering http://x with 3 requests from 3 workers"},
		{"duration", 0, 30 * time.Second, "Hammering http://x for 30s from 10 workers"},
		{"both", 500, time.Minute, "Hammering http://x with up to 500 requests for at most 1m0s from 10 workers"},
		{"method", 200, 0, "Hammering POST http://x with 200 requests from 10 workers"},
		{"rate", 200, 0, "Hammering http://x with 200 requests from 10 workers, at most 2.5 requests/s"},
	}
	for _, tt := range tests {
		cfg := base
		cfg.Requests, cfg.Duration = tt.requests, tt.duration
		switch tt.name {
		case "method":
			cfg.Method = "POST"
		case "rate":
			cfg.Rate = 2.5
		}
		if got := banner(cfg); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestParseDuration(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		wantRequests int
		wantDuration time.Duration
	}{
		{"neither", []string{"http://x"}, 200, 0},
		{"only -n", []string{"-n", "50", "http://x"}, 50, 0},
		{"only -d", []string{"-d", "30s", "http://x"}, 0, 30 * time.Second},
		{"both", []string{"-d", "1m", "-n", "500", "http://x"}, 500, time.Minute},
		{"both, flags after the URL", []string{"http://x", "-n", "500", "-d", "1m"}, 500, time.Minute},
		{"-n set to the default", []string{"-n", "200", "-d", "5s", "http://x"}, 200, 5 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, _, err := parseArgs(tt.args, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Requests != tt.wantRequests || cfg.Duration != tt.wantDuration {
				t.Errorf("requests %d, duration %v; want %d, %v", cfg.Requests, cfg.Duration, tt.wantRequests, tt.wantDuration)
			}
		})
	}
}

func TestParseRequestFlags(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "body.json")
	if err := os.WriteFile(file, []byte(`{"from":"file"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, _, err := parseArgs([]string{
		"-m", "put", "-H", "Authorization: Bearer abc", "-H", "X-Tag:a", "-H", "x-tag: b",
		"-rate", "12.5", "-body", "@" + file, "http://x",
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Method != http.MethodPut {
		t.Errorf("method %q: it must be upper-cased", cfg.Method)
	}
	if cfg.Rate != 12.5 || string(cfg.Body) != `{"from":"file"}` {
		t.Errorf("rate %v, body %q", cfg.Rate, cfg.Body)
	}
	if got := cfg.Header.Get("Authorization"); got != "Bearer abc" {
		t.Errorf("Authorization = %q", got)
	}
	if got := cfg.Header.Values("X-Tag"); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("X-Tag = %q: the flag may be repeated and its names are case-insensitive", got)
	}

	cfg, _, err = parseArgs([]string{"-body", "@@x", "http://x"}, io.Discard)
	if err == nil {
		t.Errorf("a missing body file was accepted: %q", cfg.Body)
	}

	cfg, _, err = parseArgs([]string{"-body", "plain text", "http://x"}, io.Discard)
	if err != nil || string(cfg.Body) != "plain text" {
		t.Errorf("body %q, error %v", cfg.Body, err)
	}
}

func TestBadRequestFlags(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.json")
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"header without a colon", []string{"-H", "oops", "http://x"}, "Name: value"},
		{"empty header name", []string{"-H", ": v", "http://x"}, "Name: value"},
		{"missing body file", []string{"-body", "@" + missing, "http://x"}, "body file"},
		{"bad method", []string{"-m", "GE T", "http://x"}, "bad method"},
		{"negative rate", []string{"-rate", "-1", "http://x"}, "rate"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _, errOut := hammer(context.Background(), tt.args...)
			if code != exitUsage || !strings.Contains(errOut, tt.want) {
				t.Errorf("exit code %d, stderr %q, want %d and %q", code, errOut, exitUsage, tt.want)
			}
		})
	}
}

func TestRunPost(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, r.Method+" "+string(b))
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	code, out, errOut := hammer(context.Background(), "-n", "6", "-c", "2", "-m", "post",
		"-H", "Authorization: Bearer t", "-body", `{"a":1}`, srv.URL)
	if code != exitOK || errOut != "" {
		t.Fatalf("exit code %d, stderr %q", code, errOut)
	}
	if len(bodies) != 6 {
		t.Fatalf("the server saw %d requests", len(bodies))
	}
	for i := range bodies {
		if bodies[i] != `POST {"a":1}` || auth[i] != "Bearer t" {
			t.Errorf("request %d: %q, %q", i, bodies[i], auth[i])
		}
	}
	for _, want := range []string{"Hammering POST " + srv.URL, "  201   6   100.0%\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
}

func TestRunJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	defer srv.Close()

	code, out, errOut := hammer(context.Background(), "-json", "-n", "12", "-c", "3", srv.URL)
	if code != exitOK {
		t.Fatalf("exit code %d, stderr %q", code, errOut)
	}
	// The whole standard output must be one JSON document, so that a script can read it.
	var rep struct {
		Requests int            `json:"requests"`
		Statuses map[string]int `json:"statuses"`
	}
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, out)
	}
	if rep.Requests != 12 || rep.Statuses["418"] != 12 {
		t.Errorf("report: %+v", rep)
	}
	if want := "Hammering " + srv.URL + " with 12 requests from 3 workers\n"; errOut != want {
		t.Errorf("stderr = %q, want %q", errOut, want)
	}
}

func TestRunJSONWithoutResponses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close() // nothing listens there now

	code, out, _ := hammer(context.Background(), "-json", "-n", "2", "-c", "1", url)
	if code != exitFail {
		t.Errorf("exit code %d, want %d", code, exitFail)
	}
	if !json.Valid([]byte(out)) {
		t.Errorf("stdout is not JSON even though nothing answered:\n%s", out)
	}
}

func TestRunDuration(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	code, out, errOut := hammer(context.Background(), "-d", "150ms", "-c", "3", srv.URL)
	if code != exitOK || errOut != "" {
		t.Fatalf("exit code %d, stderr %q", code, errOut)
	}
	for _, want := range []string{
		"Hammering " + srv.URL + " for 150ms from 3 workers\n\n",
		"  p99    ",
		"Latency distribution:\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Time limit reached") || strings.Contains(out, "Interrupted") {
		t.Errorf("a plain time limit is not a warning:\n%s", out)
	}
}

func TestRunDurationCutsRequests(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	code, out, _ := hammer(context.Background(), "-n", "1000", "-d", "100ms", "-c", "2", srv.URL)
	if code != exitFail {
		t.Errorf("exit code %d, want %d when nothing got a response", code, exitFail)
	}
	if !strings.Contains(out, "Time limit reached: 0 of 1000 requests had finished.") {
		t.Errorf("no note about the time limit:\n%s", out)
	}
}

func TestIsTerminal(t *testing.T) {
	if isTerminal(&bytes.Buffer{}) {
		t.Error("a buffer is not a terminal")
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "out.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Error("a file is not a terminal")
	}
}
