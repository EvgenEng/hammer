// Command hammer is an HTTP load tester.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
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
	cfg, showVersion, err := parseArgs(args, stderr)
	var flagErr flagError
	switch {
	case errors.Is(err, flag.ErrHelp):
		return exitOK
	case errors.As(err, &flagErr):
		return exitUsage // the flag package has already said what is wrong
	case err != nil:
		fmt.Fprintf(stderr, "hammer: %v\n", err)
		return exitUsage
	case showVersion:
		fmt.Fprintln(stdout, buildinfo.Get())
		return exitOK
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "hammer: %v\n", err)
		return exitUsage
	}

	workers := min(cfg.Concurrency, cfg.Requests)
	fmt.Fprintf(stdout, "Hammering %s with %d requests from %d workers\n\n", cfg.URL, cfg.Requests, workers)

	var bar *progressBar
	if isTerminal(stderr) {
		bar = newProgressBar(stderr, cfg.Requests)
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

	if err := report.Write(stdout, rep); err != nil {
		fmt.Fprintf(stderr, "hammer: %v\n", err)
		return exitFail
	}
	if rep.Responses() == 0 {
		return exitFail
	}
	return exitOK
}

// flagError is an error in the flags that the flag package has already
// printed together with the usage text.
type flagError struct{ error }

// parseArgs reads the command line. Flags may come before or after the URL.
func parseArgs(args []string, stderr io.Writer) (cfg load.Config, showVersion bool, err error) {
	fs := flag.NewFlagSet("hammer", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.IntVar(&cfg.Requests, "n", 200, "number of requests to send")
	fs.IntVar(&cfg.Concurrency, "c", 10, "number of workers, that is requests in flight at once")
	fs.DurationVar(&cfg.Timeout, "timeout", 10*time.Second, "time limit for one request, 0 for none")
	fs.BoolVar(&showVersion, "version", false, "print the version and exit")
	fs.Usage = func() {
		fmt.Fprint(stderr, `Usage: hammer [flags] URL

Sends GET requests to URL from a pool of workers and reports the throughput,
the status codes and the latency. Ctrl+C stops the test and prints what has
been measured so far. Redirects are reported, not followed.

Flags:
`)
		fs.PrintDefaults()
		fmt.Fprint(stderr, `
Exit status: 0 when at least one request got a response, 1 when none did,
2 when the command line is wrong.

Example:
  hammer -n 5000 -c 50 http://localhost:8080/health
`)
	}

	var urls []string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return cfg, false, err
			}
			return cfg, false, flagError{err}
		}
		rest = fs.Args()
		if len(rest) == 0 {
			break
		}
		urls = append(urls, rest[0])
		rest = rest[1:]
	}
	if showVersion {
		return cfg, true, nil
	}

	switch len(urls) {
	case 0:
		return cfg, false, errors.New("give the URL to test: hammer [flags] URL (hammer -h shows the flags)")
	case 1:
		cfg.URL = urls[0]
		return cfg, false, nil
	default:
		return cfg, false, fmt.Errorf("give one URL, not %d", len(urls))
	}
}
