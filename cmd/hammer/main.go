// Command hammer is an HTTP load tester.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/EvgenEng/hammer/internal/buildinfo"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("hammer", flag.ContinueOnError)
	fs.SetOutput(stderr)
	version := fs.Bool("version", false, "print the version and exit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if *version {
		fmt.Fprintln(stdout, buildinfo.Get())
		return 0
	}
	fmt.Fprintln(stderr, "hammer: nothing to do yet, the load test itself comes in the next release")
	return 2
}
