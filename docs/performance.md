# Performance

These measurements cover in-memory execution on an Apple M1 Pro (darwin/arm64). The pipeline benchmarks used Go 1.27.5 with eight logical processors available to Go. The timings exclude query compilation and external I/O. Only the CLI output benchmark includes JSON encoding. Hardware, Go version, record shape and filter selectivity all affect the results.

- [Pipeline throughput](#pipeline-throughput) measures a complete run of a compiled query.
- [Projection width](#projection-width) isolates the cost of selecting more fields.
- [Streaming memory](#streaming-memory) tracks heap growth and process memory as input grows.
- [Finding one record or sorting](#finding-one-record-or-sorting) compares `minBy` with `orderBy` followed by `first`.
- [Expression evaluation](#expression-evaluation) measures one compiled expression against one record.
- [Normalising Go records](#normalising-go-records) measures the cost of checking and converting custom records.
- [CLI output cancellation](#cli-output-cancellation) measures the cost of making JSONL writes interruptible.
- [Reproduce the measurements](#reproduce-the-measurements) gives commands to run from the module root.

## Pipeline throughput

[BenchmarkRun](../internal/executor/executor_test.go) uses a fixed set of records with an integer ID, a name and an `active` flag that alternates between true and false. Each iteration starts the workers, runs the query, checks the output count and waits for the workers to exit. The output counts records without retaining them.

The table shows medians of ten runs with 10,000 input records per operation. Throughput counts **input records**. The two queries using `where(active)` emit 5,000 records each. The other queries emit all 10,000.

| Query | Input records/s | ns/input record | Heap allocations/run |
| --- | --: | --: | --: |
| `where(active)` | 2,050,677 | 488 | 26 |
| `select(name)` | 1,139,237 | 878 | 20,027 |
| `select(id, name, active)` | 1,109,121 | 902 | 20,027 |
| `take(9223372036854775807)` | 1,499,397 | 667 | 26 |
| `where(active).select(name).take(9223372036854775807)` | 1,162,296 | 860 | 10,043 |
| `where(true)` | 1,493,051 | 670 | 26 |
| `where(true).where(true)` | 980,583 | 1,020 | 34 |
| `where(true).where(true).where(true)` | 792,381 | 1,262 | 42 |

The large limit forces a full scan. The last three queries pass every record through each stage. Adding a second filter cost about 350 ns per input record and a third added another 242 ns. Those differences include predicate evaluation, scheduling and channel communication.

### Early termination

When a query stops early, the available input size overstates the work performed. These medians report elapsed time per complete query across ten runs at each size.

| Query | 100 available | 1,000 available | 10,000 available | Heap allocations/run |
| --- | --: | --: | --: | --: |
| `where(active).take(5).select(name)` | 16.67 µs | 16.76 µs | 17.65 µs | 54 |
| `take(0)` | 2.05 µs | 2.08 µs | 2.23 µs | 25 |

The first query stops after five matches. Upstream workers may have started processing additional records by the time the stop reaches them. The zero limit consumes no records, although the executor still starts the source.

## Projection width

[BenchmarkProjectionWidths](../internal/executor/executor_test.go) uses the same 10,000 input records with 32 fields for every case. The input differs from the three-field fixture above. Only the selected fields vary within this experiment.

| Selected fields | Records/s | ns/record | Bytes allocated/record | Allocations/record |
| --: | --: | --: | --: | --: |
| 1 | 1,100,835 | 908 | 336 | 2 |
| 3 | 996,467 | 1,004 | 336 | 2 |
| 8 | 847,882 | 1,179 | 336 | 2 |
| 9 | 767,847 | 1,302 | 664 | 4 |
| 16 | 620,537 | 1,612 | 1,240 | 4 |
| 32 | 437,500 | 2,286 | 2,392 | 4 |

Values are rounded medians of ten samples per width. The step from eight to nine fields nearly doubled allocated bytes per record and increased elapsed time by about 10%. The exact boundary can change with the Go runtime.

The [projection worker](../internal/executor/stage.go) creates a fresh map with capacity for the selected fields. Allocation profiles for eight fields attributed allocations to map creation and insertion. At nine and 32 fields the sampled projection allocations were attributed to map creation. A fresh map lets an [output](../internal/core/io.go) retain an earlier result safely while the next record is processed.

## Streaming memory

[TestGeneratedMemoryRun](../internal/executor/memory_test.go) creates one fresh record at a time and counts outputs without storing them. Each combination of query and input size ran once in a separate process. The test samples Go's `HeapAlloc` every 1,000 input records, at source completion and after execution. Growth is the largest observed sample minus the baseline taken inside `Source.Read`.

| Query | 10,000 inputs | 100,000 inputs | 1,000,000 inputs |
| --- | --: | --: | --: |
| `where(true)` | 3.29 MiB | 3.32 MiB | 3.39 MiB |
| `select(name)` | 3.25 MiB | 3.38 MiB | 3.41 MiB |
| `where(active).select(id, name)` | 2.93 MiB | 3.33 MiB | 3.41 MiB |

At one million input records, projecting every record allocated about 320 MiB more over the run than filtering alone. Projecting half the records added about 160 MiB. Both are consistent with roughly 336 bytes per projected record.

| Query | Output records | Cumulative bytes allocated | Maximum resident set size |
| --- | --: | --: | --: |
| `where(true)` | 1,000,000 | 328.11 MiB | 12.92 MiB |
| `select(name)` | 1,000,000 | 648.55 MiB | 12.94 MiB |
| `where(active).select(id, name)` | 500,000 | 488.31 MiB | 13.09 MiB |

Cumulative allocation includes the generated input maps and memory later reclaimed by the garbage collector. `HeapAlloc` can include unreachable objects awaiting collection, and sampling can miss short peaks. Maximum resident set size (RSS) covers the whole test process. These observations describe the tested workloads and provide no fixed memory guarantee.

## Finding one record or sorting

If you only need the record with the lowest score, use `minBy(score)`. It keeps the best record seen so far. `orderBy(score).first()` gives the same result, including the first record on a tie, but stores and sorts every record. Both need to read the full input. The same choice applies to `maxBy(score)` and `orderByDescending(score).first()`.

### Time and total allocations

[BenchmarkExtremaVersusOrdering](../internal/executor/executor_test.go) uses records prepared before timing starts. Integer scores repeat from 0 to 99. Each run checks that the query returns the first record with score zero. The table shows medians of five runs per case. Allocated bytes include memory that can be reclaimed during the run.

| Records | `minBy` time | `orderBy` + `first` time | `minBy` bytes allocated | `orderBy` + `first` bytes allocated |
| --: | --: | --: | --: | --: |
| 1,000 | 0.321 ms | 0.392 ms | 1,066 | 61,105 |
| 10,000 | 3.16 ms | 4.39 ms | 1,067 | 978,622 |
| 100,000 | 31.68 ms | 45.93 ms | 1,080 | 12,971,719 |

### Live heap during collection

[TestOrderingLiveHeap](../internal/executor/memory_test.go) generates fresh records with an ID and score as the query runs. It pauses the source after the last record, waits for all keys to be evaluated and measures the heap while the sort still holds its input. Each cell shows the change in Go's `HeapAlloc` since the start of a single run in a fresh process. The test forces garbage collection before both readings.

|   Records | `minBy(score)` | `orderBy(score).first()` |
| --------: | -------------: | -----------------------: |
|    10,000 |      16.41 KiB |                 3.55 MiB |
|   100,000 |       7.05 KiB |                35.44 MiB |
| 1,000,000 |      34.05 KiB |               352.69 MiB |

The sorting buffer keeps the generated records alive, so these figures include the records themselves. Heap growth for sorting rose roughly tenfold each time the input grew tenfold. The smaller `minBy` readings include runtime variation. These snapshots measure retained memory at one point in the run, so peak usage can be higher.

## Expression evaluation

The [expression benchmarks](../internal/compiler/compiler_test.go) measure one evaluation of a precompiled expression against an in-memory record. All four numeric comparisons below ran without heap allocations.

| Expression | Record field | ns/op | B/op | allocs/op |
| --- | --- | --: | --: | --: |
| `price > 100` | `price = int64(125)` | 17.58 | 0 | 0 |
| `price > 100.0` | `price = float64(125.5)` | 19.13 | 0 | 0 |
| `price > 100.0` | `price = int64(125)` | 19.45 | 0 | 0 |
| `price > 100` | `price = float64(125.5)` | 18.51 | 0 | 0 |
| `name` | `name = "BLUEBIRD"` | 17.53 | 0 | 0 |
| `len(name)` | `name = "BLUEBIRD"` | 32.12 | 0 | 0 |
| `contains(name, "BLUE")` | `name = "BLUEBIRD"` | 37.01 | 0 | 0 |
| `contains(lower(name), "blue")` | `name = "BLUEBIRD"` | 90.08 | 24 | 2 |

For mixed numeric comparisons, every integer from −2⁵³ through 2⁵³ can be converted exactly to `float64`. Outside that range, the evaluator uses exact rational comparison, which can allocate.

The numeric rows show medians of five runs. The field and string rows show medians of ten runs.

## Normalising Go records

A [custom source](adapters.md#writing-a-source) can call `clinq.NormalizeItem` before emitting each record. The JSON source already returns the expected types, so it skips this step.

The [benchmark](../normalize_test.go) uses one record with 16 nested objects, each holding eight numbers. The table shows medians from five runs of 300 ms per case. Record creation is outside the timed loop.

| Values converted from `int` to `int64` | Time per record | Bytes allocated | Allocations |
| --- | --: | --: | --: |
| None | 2,170 ns | 0 | 0 |
| One | 2,703 ns | 1,728 | 8 |
| All 128 | 5,094 ns | 9,048 | 68 |

The helper checks every value and only copies maps and slices along paths that change. The unchanged record needed no allocations in this benchmark. Deeper records can need extra space to track nested objects and arrays.

## CLI output cancellation

[BenchmarkInterruptibleOutputWriteItem](../cmd/clinq/stdout_test.go) encodes a record containing an ID, a name, an active flag and two tags as JSONL. It writes to `io.Discard` to isolate encoding and cancellation overhead from pipe or terminal throughput. Each operation writes one record. The figures below are medians of five runs.

The CLI originally registered a cancellation callback and created a completion channel for every write. [The current implementation](../cmd/clinq/run.go) registers one callback for the lifetime of the query when the CLI owns stdout. With a background context, this change saved **304 bytes and four allocations per record**.

| Interruptible JSONL output | ns/record | Bytes allocated/record | Allocations/record |
| --- | --: | --: | --: |
| Callback per write | 1,009.0 | 664 | 18 |
| Callback per query | 857.7 | 360 | 14 |

Over a million records, that saves about 290 MiB of cumulative allocations. The following comparison uses the current implementation for both contexts. The cancellable context stays active throughout the benchmark.

| Context     | Direct ns/record | Interruptible ns/record | Median overhead |
| ----------- | ---------------: | ----------------------: | --------------: |
| Background  |            835.8 |                   857.7 |           2.62% |
| Cancellable |            853.1 |                   865.5 |           1.45% |

All four cases reported 360 bytes and 14 allocations per record. The one-time cost of registering the callback is spread across the writes. Separate [cancellation tests](../cmd/clinq/stdout_test.go) verify that cancellation releases a blocked writer and preserves independent write errors.

## Reproduce the measurements

Run the commands from the repository root. Record `go version`, `go env GOOS GOARCH`, the revision and any changes to the fixtures. Keep race detection separate from performance measurements.

### Benchmarks

```sh
go test ./internal/executor -run='^$' -bench='^BenchmarkRun$' -benchmem -count=10
go test ./internal/executor -run='^$' -bench='^BenchmarkProjectionWidths$' -benchmem -benchtime=250ms -count=10
go test ./internal/executor -run='^$' -bench='^BenchmarkExtremaVersusOrdering$' -benchmem -count=5
go test ./internal/compiler -run='^$' -bench='^BenchmarkEvaluateExpression$' -benchmem -count=5
go test ./internal/compiler -run='^$' -bench='^BenchmarkEvaluateBuiltin$' -benchmem -count=10
go test . -run='^$' -bench='^BenchmarkNormalizeItem$' -benchmem -benchtime=300ms -count=5
go test ./cmd/clinq -run='^$' -bench='^BenchmarkInterruptibleOutputWriteItem$' -benchmem -count=5
```

The executor benchmarks report `ns/op`, `B/op` and `allocs/op` for one complete execution. For full scans, divide these figures by the input count to get per-record costs. The expression benchmarks report one evaluation per operation. Compare matching cases using medians or `benchstat`.

To compare short and long strings, mixed numeric types and numbers near the precision boundary, run the ordering benchmarks by key type.

```sh
go test ./internal/executor -run='^$' -bench='^BenchmarkOrderingKeyTypes$' -benchmem -count=5
```

To include compilation, numeric comparisons, integer promotion and short-circuit evaluation, run the evaluation, compiler and executor benchmarks.

```sh
go test -p=1 ./internal/eval ./internal/compiler ./internal/executor -run='^$' -bench=. -benchmem
```

### Allocation profiles

Profile a single projection width at a time. Replace `Fields8` with `Fields9` or `Fields32` to compare allocation sites. The profile can include fixture setup outside the timed loop.

```sh
profiles=$(mktemp -d)
go test -o "$profiles/executor.test" ./internal/executor -run='^$' \
  -bench='^BenchmarkProjectionWidths$/^Fields8$/^N=10000$' -benchtime=3s \
  -memprofile="$profiles/width.mem"
go tool pprof -alloc_objects -list=startProject "$profiles/executor.test" "$profiles/width.mem"
go tool pprof -alloc_space -list=startProject "$profiles/executor.test" "$profiles/width.mem"
printf '%s\n' "$profiles"
```

### Generated input

The memory test is opt-in. Build once and run a fresh process for each combination. On macOS, `/usr/bin/time -l` reports maximum RSS in bytes. Omit that wrapper on other platforms to collect the Go heap measurements alone.

```sh
memory_dir=$(mktemp -d)
go test -c -o "$memory_dir/executor.test" ./internal/executor
for query_case in stream project filter-project; do
  for records in 10000 100000 1000000; do
    CLINQ_MEMORY_CASE="$query_case" CLINQ_MEMORY_RECORDS="$records" \
      /usr/bin/time -l "$memory_dir/executor.test" \
      -test.run='^TestGeneratedMemoryRun$' -test.v
  done
done
printf '%s\n' "$memory_dir"
```

Divide `peak_growth` and `total_allocated` by 1,048,576 to convert bytes to MiB. The test checks the expected record count for each query.

### Live heap for sorting

Run each case in a fresh process and read `growth` in bytes. The million-record sort needs several hundred MiB of available memory.

```sh
memory_dir=$(mktemp -d)
go test -c -o "$memory_dir/executor.test" ./internal/executor
for query_case in minBy orderByFirst; do
  for records in 10000 100000 1000000; do
    CLINQ_MEMORY_CASE="$query_case" CLINQ_MEMORY_RECORDS="$records" \
      "$memory_dir/executor.test" -test.run='^TestOrderingLiveHeap$' -test.v
  done
done
printf '%s\n' "$memory_dir"
```
