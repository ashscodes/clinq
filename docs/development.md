# Development

The project uses only the Go standard library. Use Go 1.26 or later.

## Build and test

Clone the repository and build the CLI locally.

```sh
git clone https://github.com/ashscodes/clinq.git
cd clinq
go build -o ./dist/clinq ./cmd/clinq
```

Use `./dist/clinq` in place of `clinq` in the [quick start](../README.md#quick-start). Run the remaining commands from the repository root.

```sh
go build ./...
go test ./...
```

The [consumer tests](../test/consumer/consumer_test.go) use clinq from a separate Go module. They check that an application can use the public API without importing internal packages. Run them separately because `go test ./...` stops at the module boundary.

```sh
(cd test/consumer && GOWORK=off go test ./...)
(cd test/consumer && GOWORK=off go test -race ./...)
```

## Focused tests

The [CLI smoke test](../cmd/clinq/run_test.go) builds the executable and checks successful output, an invalid query and partial output after malformed input.

```sh
go test ./cmd/clinq -run '^TestCLIExecutableSmoke$' -v
```

The [execution tests](../internal/executor/executor_test.go) run `where(age >= 18).select(name).take(2)` against a fixed set of records and a source that repeats indefinitely. Both tests expect the same two names in order. The second also checks that the source has stopped before output is finalised.

```sh
go test ./internal/executor -run '^TestRunPipeline(EndlessSource)?$' -v
```

The [compiler test](../internal/compiler/pipeline_test.go) checks the three steps of the query above and evaluates the predicate and projection for ages 17 and 18.

```sh
go test ./internal/compiler -run '^TestCompilePipelineComplete$' -v
```

Run the [precedence test](../internal/parser/expression_test.go) to check the [expression tree](architecture.md#preparing-the-query), then the [compiler test](../internal/compiler/compiler_test.go) to see how the same expression behaves across records.

```sh
go test ./internal/parser -run '^TestParsePrecedence$' -v
go test ./internal/compiler -run '^TestCompileExpressionAcrossRecords$' -v
```

## Optional Makefile shortcuts

If you have Make installed, the [Makefile](../Makefile) provides shortcuts for common development tasks.

| Command | Description |
| --- | --- |
| `make` | Run tests, vet and build |
| `make build-cli` | Build the CLI in `dist/` with the OS and architecture in the filename |
| `make sample` | Generate the sample log. Override the default size with `make sample COUNT=1000000` |
| `make test` | Run tests in the root module |
| `make race` | Run tests in the root module with race detection |
| `make fuzz` | Run the executor's `FuzzRun` target for 30 seconds |
| `make bench` | Run benchmarks with allocation statistics |
| `make test-extended` | Run verbose tests, fuzzing and benchmarks |

You can choose a different fuzz target or adjust how long each benchmark runs.

```sh
make fuzz FUZZ_PACKAGE=./internal/adapter/json FUZZ_TARGET=FuzzJSONSource FUZZTIME=60s
make bench BENCHTIME=3s
```

## CI checks

The [CI workflow](../.github/workflows/ci.yml) builds and tests the project on Linux, macOS and Windows for pushes and pull requests targeting `main`. All three run the consumer tests. Linux also checks formatting and runs `go vet`, race detection and coverage.

```sh
gofmt -l .
go vet ./...
go build ./...
(cd test/consumer && GOWORK=off go test -race ./... -count=1 -timeout=2m)
```

A clean formatting check prints no filenames.

### Coverage

On Linux, CI runs the root module's tests with race detection and measures coverage across packages. For example, a parser test can also cover code in the lexer.

```sh
go test -race -coverpkg=./... -coverprofile=coverage.out ./... -count=1 -timeout=2m
go tool cover -func=coverage.out
go tool cover -html=coverage.out -o coverage.html
```

The last line of the function report gives the overall percentage of statements covered. Open `coverage.html` in a browser to see which lines ran. The report excludes the separate consumer tests and code run by the CLI binaries that the tests build and launch.

To inspect a CI run, download the **coverage** artifact from the summary of the selected [GitHub Actions run](https://github.com/ashscodes/clinq/actions/workflows/ci.yml). It contains `coverage.out` and `coverage.html` and is available for 14 days.

## Fuzz testing

The [executor fuzz test](../internal/executor/reference_test.go) compares streaming execution with a synchronous reference model. It checks record order, results emitted before a failure, error locations and whether execution changes the input records.

Regular tests run the seed cases. To explore additional inputs, run each fuzz target separately.

```sh
go test ./internal/lexer -run='^$' -fuzz='^FuzzLexer$' -fuzztime=30s
go test ./internal/parser -run='^$' -fuzz='^FuzzExpression$' -fuzztime=30s
go test ./internal/parser -run='^$' -fuzz='^FuzzPipeline$' -fuzztime=30s
go test ./internal/compiler -run='^$' -fuzz='^FuzzCompile$' -fuzztime=30s
go test ./internal/compiler -run='^$' -fuzz='^FuzzCompilePipeline$' -fuzztime=30s
go test ./internal/eval -run='^$' -fuzz='^FuzzCheckedArithmetic$' -fuzztime=30s
go test ./internal/eval -run='^$' -fuzz='^FuzzCompareMixedNumbers$' -fuzztime=30s
go test ./internal/normalize -run='^$' -fuzz='^FuzzNormalizeItem$' -fuzztime=30s
go test ./internal/executor -run='^$' -fuzz='^FuzzRun$' -fuzztime=30s
go test ./internal/executor -run='^$' -fuzz='^FuzzCountRun$' -fuzztime=30s
go test ./internal/executor -run='^$' -fuzz='^FuzzFirstLastRun$' -fuzztime=30s
go test ./internal/executor -run='^$' -fuzz='^FuzzExtremaRun$' -fuzztime=30s
go test ./internal/executor -run='^$' -fuzz='^FuzzOrderingRun$' -fuzztime=30s
go test ./internal/adapter/json -run='^$' -fuzz='^FuzzJSONSource$' -fuzztime=30s
go test ./internal/adapter/json -run='^$' -fuzz='^FuzzJSONReaderChunks$' -fuzztime=30s
go test ./internal/adapter/json -run='^$' -fuzz='^FuzzJSONNumericRoundTrip$' -fuzztime=30s
go test ./adapter/json -run='^$' -fuzz='^FuzzPublicJSONRoundTrip$' -fuzztime=30s
```

## CLI releases

Pushing a tag such as `v0.1.0` starts the [release workflow](../.github/workflows/release.yml). Wait for CI to pass on the commit you want to tag. The release job runs the main and consumer tests on Linux, then publishes a GitHub release automatically. Branch pushes and prerelease tags such as `v0.1.0-rc.1` skip this workflow.

[GoReleaser](../.goreleaser.yaml) builds AMD64 and ARM64 binaries for Linux, macOS and Windows. Each archive includes the CLI, README and licence. Windows uses ZIP files and the other platforms use tar.gz files. The release includes SHA-256 checksums in `checksums.txt`.

To check the packages locally without publishing, run these commands in a fresh checkout with GoReleaser v2.20.7 installed. The snapshot goes into `dist/`.

```sh
goreleaser check
goreleaser release --snapshot
```
