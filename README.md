# hammer

[![ci](https://github.com/EvgenEng/hammer/actions/workflows/ci.yml/badge.svg)](https://github.com/EvgenEng/hammer/actions/workflows/ci.yml)

A small HTTP load tester written in Go. It sends requests to a URL from a pool of workers and reports throughput, status codes and latency percentiles. No dependencies beyond the standard library.

> Work in progress: the project is being built in small steps, see the plan below.

## Plan

- [ ] a fixed number of requests from a pool of workers, status codes, summary
- [ ] latency percentiles and a histogram, a time limit instead of a request count
- [ ] a rate limit, custom method, headers and body
- [ ] JSON report, results for a real service

## License

[MIT](LICENSE)
