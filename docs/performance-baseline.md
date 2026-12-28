# US2 performance baseline

This is the first reference point for catalog browsing and title search. It measures the authenticated Go HTTP handler and JSON encoding in-process, backed by a file-based SQLite database using the same WAL setup as the service. It excludes network, browser rendering, image transfer, database creation, seeding, and the pagination integrity walk. These numbers are a baseline for later comparisons, not a deployment capacity guarantee.

## Environment and dataset

- Captured: 2026-12-22
- OS/architecture: Linux/amd64
- CPU reported by Go: Intel(R) N100
- Go: 1.27.5 (`go1.27.0` module language version)
- SQLite driver: `modernc.org/sqlite` v1.64.0
- Database: temporary file database, WAL enabled, one open connection
- Catalog: 10,000 root-level movie records, stable titles `Movie 00000` through `Movie 09999`; no artwork or media files
- Request page size: 50; authenticated administrator session
- Machine load and thermal state were not controlled; repeat measurements on the target host before using these values for capacity decisions.

## Results

Each case ran for three seconds after fixture setup. `ns/op` is the Go benchmark mean per request; allocation values include handler, SQLite driver, and JSON response work. The directory endpoint returned the first 50 records. Search had to scan all hierarchy rows using normalized substring matching, once for the last matching title and once for no match.

| Request | Mean latency | Allocated/request | Allocations/request |
| --- | ---: | ---: | ---: |
| Directory first page | 0.303 ms | 60.7 KiB | 815 |
| Search, last title hit | 8.754 ms | 1.09 MiB | 60,178 |
| Search, no match | 8.477 ms | 1.09 MiB | 60,158 |

The benchmark first walked all pages at a limit of 50 and asserted that exactly 10,000 unique IDs were returned, so the measurements only run after stable cursor coverage passes. There are no p50/p95 claims in this initial baseline; the benchmark reports a mean.

## Release candidate and pre-release audit rerun

The same benchmark was rerun after the pre-release audit on 2026-12-24 on the same Intel N100 / Linux amd64 host with Go 1.27.5 and modernc.org/sqlite v1.64.0:

| Request | Mean latency | Allocated/request | Allocations/request |
| --- | ---: | ---: | ---: |
| Directory first page | 0.264 ms | 60.2 KiB | 851 |
| Search, last title hit | 7.364 ms | 1.09 MiB | 60,214 |
| Search, no match | 7.201 ms | 1.09 MiB | 60,194 |

The rerun remains well below the two-second requirement. It uses the same 10,000-record fixture and three-second benchmark duration; variations from the earlier baseline are treated as normal host variance.

## Reproduce

From the repository root, use Go 1.27.5 or a compatible Go 1.27 toolchain:

```sh
go test ./internal/web ./internal/httpapi/v1
go test ./internal/httpapi/v1 -run '^$' -bench '^BenchmarkCatalog10K$' -benchtime=3s -count=1
```

The benchmark fixture and cursor integrity check are in `internal/httpapi/v1/catalog_benchmark_test.go`. Compare runs on the same host and toolchain. Record changes in database mode, fixture shape, page size, or benchmark duration alongside future results.
