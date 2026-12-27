# hammer

[![ci](https://github.com/EvgenEng/hammer/actions/workflows/ci.yml/badge.svg)](https://github.com/EvgenEng/hammer/actions/workflows/ci.yml)

A small HTTP load tester written in Go. It sends GET requests to a URL from a pool of workers and reports throughput, status codes and latency. No dependencies beyond the standard library.

> Work in progress: the project is being built in small steps, see the plan below.

## Install

**A binary.** Download the archive for your system from [Releases](https://github.com/EvgenEng/hammer/releases/latest), unpack it and put `hammer` (`hammer.exe` on Windows) in a folder that is on your `PATH`.

**With Go** (Go 1.26 or newer):

```sh
go install github.com/EvgenEng/hammer/cmd/hammer@latest
```

## Usage

```sh
hammer -n 5000 -c 50 http://127.0.0.1:8098/health
```

```
Hammering http://127.0.0.1:8098/health with 5000 requests from 50 workers

Summary:
  Requests     5000
  Duration     264.6 ms
  Throughput   18895.4 requests/s
  Received     74.5 kB

Status codes:
  200   4954    99.1%
  503     46     0.9%

Latency (requests that got a response):
  min    72 µs
  mean   2.6 ms
  max    7.2 ms
```

(That run was against a toy server on the same machine that answers after a random pause of up to 4 ms and fails one request in a hundred.)

| Flag | Default | Meaning |
|---|---|---|
| `-n` | 200 | number of requests |
| `-c` | 10 | number of workers, that is requests in flight at once |
| `-timeout` | 10s | time limit for one request, `0` for none |
| `-version` | | print the version |

Flags may come before or after the URL.

- Requests that got no response (refused connection, timeout) are listed under *Errors*, grouped by message. An error status such as 503 is an answer and goes under *Status codes*.
- Latency is measured from sending the request to reading the last byte of the body, for the requests that got a response.
- Redirects are not followed: a 301 is reported as a 301.
- **Ctrl+C** stops the test and prints what has been measured so far. Requests that were cut off are not counted as errors.
- On a terminal a progress line is drawn while the test runs. Redirect the output to a file and it is left out.
- Exit status: `0` when at least one request got a response, `1` when none did, `2` for a wrong command line.

## How it works

`internal/load` starts one goroutine per worker. They take request numbers from a shared atomic counter, so exactly `-n` requests are sent however the workers are scheduled, and send their results over a channel to a single collector goroutine. The collector owns all the statistics, so they need no locks. The workers share one HTTP client with a connection kept for each of them, so the test measures the server and not TCP handshakes. Canceling the context stops the workers, drops the requests in flight and returns a report of what had finished.

Tests run against `httptest` servers with the race detector: the exact number of requests, the cap on concurrency, connection reuse, timeouts, grouping of errors and canceling in the middle of a test.

## Plan

- [x] a fixed number of requests from a pool of workers, status codes, summary
- [ ] latency percentiles and a histogram, a time limit instead of a request count
- [ ] a rate limit, custom method, headers and body
- [ ] JSON report, results for a real service

## License

[MIT](LICENSE)
