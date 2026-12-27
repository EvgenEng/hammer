# hammer

[![ci](https://github.com/EvgenEng/hammer/actions/workflows/ci.yml/badge.svg)](https://github.com/EvgenEng/hammer/actions/workflows/ci.yml)

A small HTTP load tester written in Go. It sends requests to a URL from a pool of workers, optionally at a fixed rate, and reports throughput, status codes and latency. No dependencies beyond the standard library.

## Install

**A binary.** Download the archive for your system from [Releases](https://github.com/EvgenEng/hammer/releases/latest), unpack it and put `hammer` (`hammer.exe` on Windows) in a folder that is on your `PATH`.

**With Go** (Go 1.26 or newer):

```sh
go install github.com/EvgenEng/hammer/cmd/hammer@latest
```

## Usage

```sh
hammer -d 3s -c 20 http://127.0.0.1:8098/health
```

```
Hammering http://127.0.0.1:8098/health for 3s from 20 workers

Summary:
  Requests     22893
  Duration     3.00 s
  Throughput   7630.5 requests/s
  Received     45.8 kB

Status codes:
  200   22893   100.0%

Latency (requests that got a response):
  min    36 µs
  mean   2.6 ms
  p50    1.7 ms
  p90    5.3 ms
  p95    6.7 ms
  p99    9.9 ms
  max    19.9 ms

Latency distribution:
  <= 69 µs     █                                  29     0.1%
  <= 129 µs    █                                 192     0.8%
  <= 243 µs    █                                 597     2.6%
  <= 456 µs    █                                 601     2.6%
  <= 856 µs    █                                 199     0.9%
  <= 1.6 ms    ██████████████████████████████   9226    40.3%
  <= 3.0 ms    ███████████████████              5876    25.7%
  <= 5.7 ms    ██████████████                   4436    19.4%
  <= 10.6 ms   █████                            1568     6.8%
  <= 19.9 ms   █                                 169     0.7%
```

(That run was against a toy server on the same machine that answers after a random pause averaging 2 ms.)

Sending JSON at a fixed rate:

```sh
hammer -n 400 -rate 200 -m POST -H "Authorization: Bearer demo" -H "Content-Type: application/json" -body '{"name":"x"}' http://127.0.0.1:8098/items
```

```
Hammering POST http://127.0.0.1:8098/items with 400 requests from 10 workers, at most 200 requests/s

Summary:
  Requests     400
  Duration     2.00 s
  Throughput   199.7 requests/s
  Received     0 B

Status codes:
  201   400   100.0%

Latency (requests that got a response):
  min    183 µs
  mean   3.0 ms
  p50    2.4 ms
  p90    5.8 ms
  p95    7.2 ms
  p99    9.8 ms
  max    19.4 ms
```

(The histogram is left out here.)

| Flag | Default | Meaning |
|---|---|---|
| `-n` | 200 | number of requests; with `-d` and no `-n` the number is not limited |
| `-d` | | how long to send requests, for example `30s` or `2m` |
| `-rate` | | limit on requests per second over all the workers, `0` for none |
| `-m` | GET | HTTP method |
| `-H` | | header to send, as `"Name: value"`; may be repeated |
| `-body` | | body to send; `@file` reads it from a file |
| `-c` | 10 | number of workers, that is requests in flight at once |
| `-timeout` | 10s | time limit for one request, `0` for none |
| `-json` | | print the report as JSON instead of text |
| `-version` | | print the version |

Flags may come before or after the URL. With both `-n` and `-d` the test stops at whichever comes first, and the report says when the time limit cut the number of requests short.

- `-rate 200` spaces the requests 5 ms apart over all the workers together. If the server is slower than that the test just runs as fast as the workers can; it never sends a burst to catch up. With `-c` lower than rate times latency the workers are the limit, so raise `-c` if the real rate falls short.
- A body is sent as it is, with its `Content-Length`; no `Content-Type` is added, so for JSON write `-H "Content-Type: application/json"`. A `Host` header changes the Host of the request, which is handy for testing a server by its address.
- `-json` prints the report as one JSON object on the standard output; the line about the test goes to stderr, so the output can be piped to a script or saved to compare two runs. Times are in milliseconds, the status codes are the keys of `statuses`, and `latency_ms` is `null` when nothing answered:

  ```sh
  hammer -json -n 300 http://127.0.0.1:8098/health > before.json
  ```

  ```json
  {
    "requests": 300,
    "planned": 300,
    "failed": 0,
    "interrupted": false,
    "timed_out": false,
    "duration_seconds": 0.083,
    "requests_per_second": 3595.9,
    "bytes_received": 600,
    "statuses": { "200": 300 },
    "errors": {},
    "latency_ms": { "min": 0.059, "mean": 2.646, "p50": 1.531, "p90": 5.311, "p95": 6.914, "p99": 10.459, "max": 15.914 },
    "histogram": [ { "up_to_ms": 0.103, "count": 3 }, "..." ]
  }
  ```

  (The real output is indented with one field per line.)
- Requests that got no response (refused connection, timeout) are listed under *Errors*, grouped by message. An error status such as 503 is an answer and goes under *Status codes*.
- Latency is measured from sending the request to reading the last byte of the body, for the requests that got a response. A percentile is the latency that this share of the responses did not exceed: p99 of 9.9 ms means 99% of them were that fast or faster. The histogram has ten bars whose widths grow by a constant factor, because latencies spread over orders of magnitude and equal widths would put nearly all of them into one bar. Each row is the upper bound of the bar. The scale starts at the shortest latency but no lower than a thousandth of the longest, so one response that a coarse clock reads as zero does not stretch it over empty bars.
- At the end of a time limit the requests in flight are dropped, not counted.
- Redirects are not followed: a 301 is reported as a 301.
- **Ctrl+C** stops the test and prints what has been measured so far. Requests that were cut off are not counted as errors.
- On a terminal a progress line is drawn while the test runs. Redirect the output to a file and it is left out.
- Exit status: `0` when at least one request got a response, `1` when none did, `2` for a wrong command line.

## Example: testing a real service

The numbers below are from [ewm-go](https://github.com/EvgenEng/ewm-go), a Go service with PostgreSQL, run with `docker compose` on the same laptop as hammer (Windows, Intel Core i7-12650H with 10 cores and 16 threads, 16 GB of memory, Docker Desktop with WSL2 and 7.6 GiB for Docker). The database held 11 categories and no events. Every run was 10 seconds with 20 workers, after a 5-second warm-up run, and every response was `200`.

| Request | Flags | Requests/s | p50 | p99 | max |
|---|---|---|---|---|---|
| `GET /categories?size=20` | `-d 10s -c 20` | 3935 | 4.4 ms | 9.8 ms | 849.8 ms |
| `GET /categories?size=20` | `-d 10s -c 20 -rate 500` | 499.7 | 978 µs | 2.4 ms | 22.0 ms |
| `GET /events` | `-d 10s -c 20` | 2169 | 8.6 ms | 17.3 ms | 71.8 ms |

```sh
hammer -d 10s -c 20 "http://localhost:8080/categories?size=20"
hammer -d 10s -c 20 -rate 500 "http://localhost:8080/categories?size=20"
hammer -d 10s -c 20 http://localhost:8080/events
```

What the numbers say:

- **Latency depends on the load.** At full speed the mean latency is 5.1 ms, and that is mostly waiting in line: 20 requests in flight at 3935 requests/s is 20 / 3935 = 5.1 ms each. At 500 requests/s the service is not busy, and the same request takes 1 ms. A latency figure without the load it was measured under says little, which is why `-rate` exists.
- **The slowest requests are the first ones.** In the full-speed run exactly 20 responses, as many as there are workers, took between 217 and 850 ms. They are most likely the first request on each new connection, which goes through the port forwarding of Docker Desktop; after that the connections are reused.
- **`/events` costs more than `/categories`.** It searches the database with filters, and every request is also recorded as a visit for the statistics service. That is the difference between 2169 and 3935 requests per second.
- A laptop that runs the load generator, the service and the database at once measures itself as much as the service. Take the figures as a comparison between endpoints and between versions, not as the capacity of the service. The clock of Windows is coarse, so the shortest latencies (min `0 µs`) are not exact there.

## How it works

`internal/load` starts one goroutine per worker. They take request numbers from a shared atomic counter, so exactly `-n` requests are sent however the workers are scheduled, and send their results over a channel to a single collector goroutine. The collector owns all the statistics, so they need no locks. The workers share one HTTP client with a connection kept for each of them, so the test measures the server and not TCP handshakes. A small pacer hands out the start times for `-rate`. Canceling the context stops the workers, drops the requests in flight and returns a report of what had finished.

Tests run against `httptest` servers with the race detector: the exact number of requests, the cap on concurrency, connection reuse, timeouts, grouping of errors and canceling in the middle of a test.

## Plan

- [x] a fixed number of requests from a pool of workers, status codes, summary
- [x] latency percentiles and a histogram, a time limit instead of a request count
- [x] a rate limit, custom method, headers and body
- [x] JSON report
- [x] results for a real service

## License

[MIT](LICENSE)
