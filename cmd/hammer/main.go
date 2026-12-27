// Command hammer is an HTTP load tester.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/EvgenEng/hammer/internal/buildinfo"
	"github.com/EvgenEng/hammer/internal/load"
	"github.com/EvgenEng/hammer/internal/report"
)

// Exit codes.
const (
	exitOK    = 0
	exitFail  = 1 // the test ran but no request got a response
	exitUsage = 2 // the command line was wrong
)

func main() {
	// Ctrl+C stops the test but still prints what it has found so far.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	cfg, opts, err := parseArgs(args, stderr)
	var flagErr flagError
	switch {
	case errors.Is(err, flag.ErrHelp):
		return exitOK
	case errors.As(err, &flagErr):
		return exitUsage // the flag package has already said what is wrong
	case err != nil:
		fmt.Fprintf(stderr, "hammer: %v\n", err)
		return exitUsage
	case opts.version:
		fmt.Fprintln(stdout, buildinfo.Get())
		return exitOK
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "hammer: %v\n", err)
		return exitUsage
	}

	// With -json the standard output holds the report and nothing else.
	if opts.json {
		fmt.Fprintf(stderr, "%s\n", banner(cfg))
	} else {
		fmt.Fprintf(stdout, "%s\n\n", banner(cfg))
	}

	var bar *progressBar
	if isTerminal(stderr) {
		bar = newProgressBar(stderr, cfg.Requests, cfg.Duration)
		cfg.Progress = bar.update
	}
	rep, err := load.Run(ctx, cfg)
	if bar != nil {
		bar.clear()
	}
	if err != nil {
		fmt.Fprintf(stderr, "hammer: %v\n", err)
		return exitFail
	}

	write := report.Write
	if opts.json {
		write = report.WriteJSON
	}
	if err := write(stdout, rep); err != nil {
		fmt.Fprintf(stderr, "hammer: %v\n", err)
		return exitFail
	}
	if rep.Responses() == 0 {
		return exitFail
	}
	return exitOK
}

// banner says what the test is going to do.
func banner(cfg load.Config) string {
	workers := cfg.Concurrency
	if cfg.Requests > 0 {
		workers = min(workers, cfg.Requests)
	}
	target := cfg.URL
	if cfg.Method != "" && cfg.Method != http.MethodGet {
		target = cfg.Method + " " + cfg.URL
	}
	var text string
	switch {
	case cfg.Duration == 0:
		text = fmt.Sprintf("Hammering %s with %d requests from %d workers", target, cfg.Requests, workers)
	case cfg.Requests == 0:
		text = fmt.Sprintf("Hammering %s for %s from %d workers", target, cfg.Duration, workers)
	default:
		text = fmt.Sprintf("Hammering %s with up to %d requests for at most %s from %d workers",
			target, cfg.Requests, cfg.Duration, workers)
	}
	if cfg.Rate > 0 {
		text += fmt.Sprintf(", at most %g requests/s", cfg.Rate)
	}
	return text
}

// headerFlag collects the values of a flag that may be given many times.
type headerFlag struct{ header http.Header }

func (h *headerFlag) String() string { return "" }

// Set reads "Name: value".
func (h *headerFlag) Set(s string) error {
	name, value, ok := strings.Cut(s, ":")
	name = strings.TrimSpace(name)
	if !ok || name == "" {
		return fmt.Errorf("%q is not a header: write it as \"Name: value\"", s)
	}
	if h.header == nil {
		h.header = http.Header{}
	}
	h.header.Add(name, strings.TrimSpace(value))
	return nil
}

// readBody returns the text of the -body flag, or the contents of the file
// when it starts with @.
func readBody(arg string) ([]byte, error) {
	name, isFile := strings.CutPrefix(arg, "@")
	if !isFile {
		return []byte(arg), nil
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, fmt.Errorf("body file %s: %w", name, errors.Unwrap(err))
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, load.MaxBody+1))
	if err != nil {
		return nil, fmt.Errorf("body file %s: %w", name, err)
	}
	return b, nil
}

// flagError is an error in the flags that the flag package has already
// printed together with the usage text.
type flagError struct{ error }

// options are the flags that are not part of the test itself.
type options struct {
	json    bool
	version bool
}

// parseArgs reads the command line. Flags may come before or after the URL.
func parseArgs(args []string, stderr io.Writer) (cfg load.Config, opts options, err error) {
	fs := flag.NewFlagSet("hammer", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.IntVar(&cfg.Requests, "n", 200, "number of requests to send (default 200 unless -d is given)")
	fs.IntVar(&cfg.Concurrency, "c", 10, "number of workers, that is requests in flight at once")
	fs.DurationVar(&cfg.Duration, "d", 0, "how long to send requests, for example 30s or 2m; with -d alone the number\nof requests is not limited")
	fs.StringVar(&cfg.Method, "m", http.MethodGet, "HTTP method")
	var headers headerFlag
	fs.Var(&headers, "H", "header to send, as \"Name: value\"; may be repeated")
	body := fs.String("body", "", "body to send; @file reads it from a file")
	fs.Float64Var(&cfg.Rate, "rate", 0, "limit on requests per second over all the workers, 0 for none")
	fs.DurationVar(&cfg.Timeout, "timeout", 10*time.Second, "time limit for one request, 0 for none")
	fs.BoolVar(&opts.json, "json", false, "print the report as JSON; the line about the test then goes to stderr")
	fs.BoolVar(&opts.version, "version", false, "print the version and exit")
	fs.Usage = func() {
		fmt.Fprint(stderr, `Usage: hammer [flags] URL

Sends requests to URL from a pool of workers and reports the throughput,
the status codes and the latency. It stops after -n requests or after -d,
whichever comes first. Ctrl+C stops the test and prints what has
been measured so far. Redirects are reported, not followed. With -json the
report is JSON on the standard output, for a script to read.

Flags:
`)
		fs.PrintDefaults()
		fmt.Fprint(stderr, `
Exit status: 0 when at least one request got a response, 1 when none did,
2 when the command line is wrong.

Example:
  hammer -n 5000 -c 50 http://localhost:8080/health
  hammer -d 30s -c 20 http://localhost:8080/health
  hammer -n 1000 -rate 100 -m POST -H "Content-Type: application/json" -body '{"name":"x"}' http://localhost:8080/items
`)
	}

	// -n counts only when it was set: with -d alone the time is the only limit.
	var urls []string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return cfg, opts, err
			}
			return cfg, opts, flagError{err}
		}
		rest = fs.Args()
		if len(rest) == 0 {
			break
		}
		urls = append(urls, rest[0])
		rest = rest[1:]
	}
	if opts.version {
		return cfg, opts, nil
	}
	cfg.Method = strings.ToUpper(cfg.Method)
	cfg.Header = headers.header
	if *body != "" {
		if cfg.Body, err = readBody(*body); err != nil {
			return cfg, opts, err
		}
	}
	nSet := false
	fs.Visit(func(f *flag.Flag) { nSet = nSet || f.Name == "n" })
	if cfg.Duration > 0 && !nSet {
		cfg.Requests = 0
	}

	switch len(urls) {
	case 0:
		return cfg, opts, errors.New("give the URL to test: hammer [flags] URL (hammer -h shows the flags)")
	case 1:
		cfg.URL = urls[0]
		return cfg, opts, nil
	default:
		return cfg, opts, fmt.Errorf("give one URL, not %d", len(urls))
	}
}
