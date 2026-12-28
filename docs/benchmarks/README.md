# Engine benchmarks

The [latest report](latest.md) measures the Go engine, scenario matching,
response generation, tool calls and registry lookups. These in-process
measurements exclude HTTP transport and client overhead.

## Reproduce the results

From the repository root, run `make bench` for a quick local measurement.
To compare a change with the [committed baseline](latest.json) without
overwriting it, use a temporary output directory.

```sh
out=$(mktemp -d)
go run ./tools/benchreport -pkg ./internal/engine/... -out "$out"
go run ./tools/benchguard -baseline docs/benchmarks/latest.json -candidate "$out/latest.json"
```

The [performance workflow](../../.github/workflows/perf-guard.yml) uses the
same comparison and uploads the measured report as `bench-report-<commit>`.
For a deliberate baseline update, use a comparable Linux AMD64 runner and
update both `latest.json` and `latest.md` together. Running `make bench-report`
replaces both files with local results.

## Interpret the comparison

- **allocs/op** counts allocations per operation. The guard flags any change.
- **B/op** measures bytes allocated per operation. Variable response sizes
  can affect this number, so the default tolerance is 20%.
- **ns/op** measures elapsed time per operation. Timing varies with processor
  speed and load. The default check reports timing changes for review.
- Missing baseline benchmarks fail the comparison. Keep logging quiet in
  benchmark loops so the report parser can read each row.

For a CPU profile of one case, run the following commands from the repository root.

```sh
out=$(mktemp -d)
go test -run='^$' -bench='^BenchmarkProcessRequest_StaticResponse$' \
  -cpuprofile="$out/cpu.out" -o "$out/engine.test" ./internal/engine
go tool pprof -top -cum "$out/engine.test" "$out/cpu.out"
```
