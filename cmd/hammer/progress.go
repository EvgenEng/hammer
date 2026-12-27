package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/EvgenEng/hammer/internal/load"
)

// progressBar keeps one line of the terminal up to date while a test runs.
type progressBar struct {
	w     io.Writer
	total int           // requests to send, zero when only the time is limited
	limit time.Duration // time limit, zero when there is none
	width int
}

func newProgressBar(w io.Writer, total int, limit time.Duration) *progressBar {
	return &progressBar{w: w, total: total, limit: limit}
}

func (p *progressBar) update(pr load.Progress) {
	rate := 0.0
	if pr.Elapsed > 0 {
		rate = float64(pr.Done) / pr.Elapsed.Seconds()
	}
	line := fmt.Sprintf("  %.1f s   %d requests   %.0f requests/s", pr.Elapsed.Seconds(), pr.Done, rate)
	switch {
	case p.total > 0 && p.limit > 0:
		line = fmt.Sprintf("  %.1f s of %s   %d of %d requests   %.0f requests/s",
			pr.Elapsed.Seconds(), p.limit, pr.Done, p.total, rate)
	case p.total > 0:
		line = fmt.Sprintf("  %.1f s   %d of %d requests   %.0f requests/s", pr.Elapsed.Seconds(), pr.Done, p.total, rate)
	case p.limit > 0:
		line = fmt.Sprintf("  %.1f s of %s   %d requests   %.0f requests/s", pr.Elapsed.Seconds(), p.limit, pr.Done, rate)
	}
	// Pad the line so that a shorter one fully covers a longer one before it.
	p.width = max(p.width, len(line))
	fmt.Fprintf(p.w, "\r%-*s", p.width, line)
}

// clear erases the line, if anything was drawn.
func (p *progressBar) clear() {
	if p.width > 0 {
		fmt.Fprintf(p.w, "\r%s\r", strings.Repeat(" ", p.width))
	}
}

// isTerminal reports whether w is a console, where redrawing a line makes
// sense. Output redirected to a file or a pipe gets no progress line.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
