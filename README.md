# clinq

[![CI](https://github.com/ashscodes/clinq/actions/workflows/ci.yml/badge.svg)](https://github.com/ashscodes/clinq/actions/workflows/ci.yml) [![Go version](https://img.shields.io/github/go-mod/go-version/ashscodes/clinq)](go.mod)

A LINQ-inspired streaming query engine for JSON and other structured data, written in Go.

`clinq` reads a JSON array or JSON Lines (JSONL) from standard input. Chain `where`, `select` and `take` to filter records, choose fields and stop as soon as you have enough results. Records flow through the pipeline in input order.

## Quick start

Build the CLI from source with Go 1.26 or later. The examples use a POSIX shell.

```sh
git clone https://github.com/ashscodes/clinq.git
cd clinq
go build -o ./dist/clinq ./cmd/clinq
./dist/clinq --help
```

Try a query without creating an input file. Quote the query so the shell passes it as one argument.

```sh
printf '%s\n' '{"name":"Alice","age":32}' '{"name":"Bob","age":16}' |
  ./dist/clinq --output jsonl 'where(age >= 18).select(name)'
```

```json
{"name":"Alice"}
```

Run `go run ./sample` or `make sample` to generate 100,000 synthetic HTTP requests in `sample/requests.json`. Follow [Investigate a checkout incident](sample/README.md) to find the 19 requests from Manchester that returned HTTP 503. For a larger dataset, use `go run ./sample -count 1000000`.

## Example query

Find the first two adults in a stream of users and return their names and ages.

```text
where(age >= 18).select(name, age).take(2)
```

Save the following array as `users.json`.

```json
[
  { "name": "Alice", "age": 32, "city": "Leeds" },
  { "name": "Bob", "age": 16, "city": "York" },
  { "name": "Charlie", "age": 24, "city": "Bath" },
  { "name": "Dana", "age": 41, "city": "Hull" }
]
```

Run the query with the default JSON output format.

```sh
./dist/clinq 'where(age >= 18).select(name, age).take(2)' < users.json
```

**Output**

```json
[
  { "age": 32, "name": "Alice" },
  { "age": 24, "name": "Charlie" }
]
```

`where` excludes Bob, `select` drops the city field and `take(2)` stops after Alice and Charlie.

## CLI behaviour

The first non-whitespace byte selects the input format. A `[` starts an array of objects. A `{` starts JSONL, where each non-blank line must contain one complete object. Empty or whitespace-only input produces zero records.

| Output option | Standard output | No matches |
| --- | --- | --- |
| `--output json` (default) | One JSON array followed by a newline | `[]` followed by a newline |
| `--output jsonl` | One JSON object per line, including a final newline | No output |

The CLI compiles the query before reading input. A full scan checks for trailing data after a JSON array. A query that stops early with `take` can leave later records unvalidated.

**Check the exit status before using the result.** The CLI writes records as they arrive. If a later operation fails, earlier writes remain visible and a JSON array may be incomplete. Help and diagnostics go to standard error.

| Exit code | Meaning |
| --- | --- |
| `0` | Success or help requested |
| `1` | Input, evaluation or output failure, or cancellation handled by the CLI |
| `2` | Invalid arguments or query |

On Unix, the CLI can interrupt blocked pipe reads and writes when it receives SIGINT or SIGTERM. On Windows, the CLI duplicates redirected pipe handles and closes its duplicates on cancellation, allowing blocked reads and writes to be interrupted without closing inherited handles. Ordinary files and consoles remain borrowed.

## Go API

Import [`github.com/ashscodes/clinq`](clinq.go) to compile a query once and reuse it with your own `clinq.Source` and `clinq.Output`. The API is still evolving. The bundled JSON adapters are internal to the module.

```go
func adults(ctx context.Context, src clinq.Source, out clinq.Output) error {
	query, err := clinq.Compile("where(age >= 18).select(name, age).take(2)")
	if err != nil {
		return err
	}
	return query.Run(ctx, src, out)
}
```

A source emits read-only `clinq.Item` records in order. An output receives `Begin`, then one `WriteItem` per result and finally `End` on success. Both endpoints must cooperate with cancellation, including arranging to unblock any pending I/O. See the [Go API tests](clinq_test.go) for example implementations.

## Query language

### Compiling and running a pipeline

The [pipeline compiler](internal/compiler/pipeline.go) turns the example query into three steps in source order. It validates the entire query before reading any records.

| Stage | Compiled step | Argument rules |
| --- | --- | --- |
| `where(age >= 18)` | Filter with a compiled predicate | One expression that evaluates to a boolean |
| `select(name, age)` | Project the fields `name` and `age` | One or more field paths with unique output names |
| `take(2)` | Limit the result to two records | One non-negative integer literal that fits in `int64` |

`select(address.city)` uses the last part of the path, `city`, as the output name. In `select(home.city, work.city)`, both paths produce `city`, so compilation fails. The error identifies the stage and points to `work.city`.

Stage order determines which records count towards a limit. With the input above, `where(age >= 18).take(2)` returns Alice and Charlie. Reversing the stages to `take(2).where(age >= 18)` considers only Alice and Bob, so Alice is the sole result.

### Planned stages

Find the ten oldest active adults and return their names and ages.

```text
where(active && age >= 18)
.select(name, age)
.orderByDescending(age)
.take(10)
```

Count records whose nested address lists London as the city.

```text
where(address.city == "London").count()
```

### Expressions available today

The parser builds an abstract syntax tree (AST). The compiler turns that tree into a reusable Go function without reading any records. It checks literal ranges, function names and argument counts up front. Field lookups and operand type checks happen when the function runs. Errors in either phase point back to the original expression.

| Feature                 | Example                        |
| ----------------------- | ------------------------------ |
| Fields and nested paths | `name`, `address.city`         |
| Numbers                 | `42`, `3.14`, `1.5e-2`         |
| Strings                 | `"hello"`, `"café"`            |
| Booleans and null       | `true`, `false`, `null`        |
| Arithmetic              | `price * quantity`             |
| Comparisons             | `age >= 18`                    |
| Logical operators       | `active && verified`           |
| Unary operators         | `!active`, `-balance`          |
| Grouping                | `(price + tax) * quantity`     |
| Nested calls            | `contains(lower(name), "abc")` |

For example, the parser groups `age + 5 > 30 && active` according to operator precedence.

```text
&&
├── >
│   ├── +
│   │   ├── age
│   │   └── 5
│   └── 30
└── active
```

### Evaluating an expression

The [compiler test](internal/compiler/compiler_test.go) compiles `age + 5 > 30 && active` once and runs it against several records. The records below use JSON notation for readability.

| Record | Result | Why |
| --- | --- | --- |
| `{"age": 26, "active": true}` | `true` | Both conditions pass. |
| `{"age": 25}` | `false` | The first condition is false, so `&&` skips the lookup of `active`. |
| `{"age": 26}` | Missing field error | The first condition is true, so the evaluator needs `active`. |

Field names are case-sensitive. A field containing `null` is distinct from a missing field. For example, `name == null` returns `true` when `name` is explicitly null and raises an error when the key is absent.

| Built-in | Example | Result |
| --- | --- | --- |
| `len` counts Unicode code points | `len("café")` | `4` |
| `contains` checks for a case-sensitive substring | `contains("Alice", "ali")` | `false` |
| `lower` converts text to lowercase | `lower("ÉCOLE")` | `"école"` |

**Numeric precision.** Integer arithmetic checks for `int64` overflow. Decimal and exponent literals use `float64`, so decimal calculations can round. Division always returns a float. Arithmetic that requires converting an integer to a float fails if the conversion would lose precision. Comparisons preserve the integer's exact value.

JSON and JSONL output preserve the distinction between canonical `int64` and finite `float64` values, including in nested objects and arrays. An integral-looking float is emitted with a decimal point or exponent so that reading the output again keeps it a float; its original JSON spelling is not preserved.

## Performance

On an Apple M1 Pro, `where(active)` processed **2.05 million input records per second** in memory, with half the records matching. Adding `select(name)` and a limit high enough to scan all records yielded **1.16 million input records per second**. Both figures are medians of ten runs over 10,000 records and exclude compilation and I/O.

In a separate experiment with one million generated records and an output that retained none, sampled Go heap growth stayed below **3.5 MiB** for all three queries tested.

See [performance measurements and reproduction commands](docs/performance.md) for expression timings, pipeline throughput, projection costs, memory usage and CLI output cancellation overhead.

## Architecture

The pipeline parser delegates each argument to the expression parser. The compiler builds a [plan](internal/core/plan.go) with reusable predicates and field evaluators that can run concurrently against read-only records. Inspecting a plan returns a copy of its steps and projections.

```text
Query → Lexer → Parser → AST → Compiler → Plan
                                           │
                                           ▼
Source ────────────────────────────────→ Executor → Output
```

The [executor](internal/executor/executor.go) processes records as they arrive. Each run has its own workers and counters, so concurrent runs can share a plan. Unbuffered channels let slower stages limit how quickly upstream workers send records.

When `take` reaches its limit, it stops upstream work and lets downstream stages finish processing the last record. This lets a query finish even when the source keeps producing records. Caller cancellation stops the whole run. The executor waits for all workers to exit before returning, so [sources and outputs](internal/core/io.go) must cooperate with cancellation.

## Roadmap

- [x] Tokenization and source tracking
- [x] Expression AST and Pratt parser
- [x] Values and expression compilation
- [x] Pipeline parsing and plan compilation
- [x] In-memory execution and stream lifecycle
- [x] JSON and JSONL adapters, CLI and first end-to-end queries
- [x] Go API for compiling and running queries
- [ ] Remaining operators and aggregates
- [ ] API stabilisation and release preparation

## Development

The project uses only the Go standard library. Follow the [quick start](#quick-start) to build the CLI, then run these commands from the repository root.

The [CLI smoke test](cmd/clinq/run_test.go) builds the executable and checks successful output, an invalid query and partial output after malformed input.

```sh
go test ./cmd/clinq -run '^TestCLIExecutableSmoke$' -v
```

The [execution tests](internal/executor/executor_test.go) run `where(age >= 18).select(name).take(2)` against a fixed set of records and a source that repeats indefinitely. Both tests expect the same two names in order. The second also checks that the source has stopped before output is finalised.

```sh
go test ./internal/executor -run '^TestRunPipeline(EndlessSource)?$' -v
```

The [compiler test](internal/compiler/pipeline_test.go) checks the three steps of the same query and evaluates the predicate and projection for ages 17 and 18.

```sh
go test ./internal/compiler -run '^TestCompilePipelineComplete$' -v
```

Run the [precedence test](internal/parser/expression/expression_test.go) to check the expression tree shown above, then the [compiler test](internal/compiler/compiler_test.go) to see how the same expression behaves across records.

```sh
go test ./internal/parser/expression -run '^TestParsePrecedence$' -v
go test ./internal/compiler -run '^TestCompileExpressionAcrossRecords$' -v
```

### Build and test

```sh
go build ./...
go test ./...
```

### Optional Makefile shortcuts

If you have Make installed, the [Makefile](Makefile) provides shortcuts for common development tasks.

| Command | Description |
| --- | --- |
| `make` | Run tests, vet and build |
| `make build-cli` | Build the CLI in `dist/` with the OS and architecture in the filename |
| `make sample` | Generate the sample log. Override the default size with `make sample COUNT=1000000` |
| `make test` | Run all tests |
| `make race` | Run tests with race detection |
| `make fuzz` | Run the executor's `FuzzRun` target for 30 seconds |
| `make bench` | Run benchmarks with allocation statistics |
| `make test-extended` | Run verbose tests, fuzzing and benchmarks |

You can choose a different fuzz target or adjust how long each benchmark runs.

```sh
make fuzz FUZZ_PACKAGE=./internal/adapter/json FUZZ_TARGET=FuzzJSONSource FUZZTIME=60s
make bench BENCHTIME=3s
```

### CI checks

The [CI workflow](.github/workflows/ci.yml) builds and tests the project on Linux, macOS and Windows for pushes and pull requests targeting `main`. Linux also checks formatting and runs `go vet`, race detection and coverage.

```sh
gofmt -l .
go vet ./...
go build ./...
go test -race -cover ./...
```

A clean formatting check prints no filenames.

### Fuzz testing

The [executor fuzz test](internal/executor/reference_test.go) compares streaming execution with a synchronous reference model. It checks record order, results emitted before a failure, error locations and whether execution changes the input records.

Regular tests run the seed cases. To explore additional inputs, run each fuzz target separately.

```sh
go test ./internal/lexer -run='^$' -fuzz='^FuzzLexer$' -fuzztime=30s
go test ./internal/parser/expression -run='^$' -fuzz='^FuzzExpression$' -fuzztime=30s
go test ./internal/parser/pipeline -run='^$' -fuzz='^FuzzPipeline$' -fuzztime=30s
go test ./internal/compiler -run='^$' -fuzz='^FuzzCompile$' -fuzztime=30s
go test ./internal/compiler -run='^$' -fuzz='^FuzzCompilePipeline$' -fuzztime=30s
go test ./internal/eval -run='^$' -fuzz='^FuzzCheckedArithmetic$' -fuzztime=30s
go test ./internal/eval -run='^$' -fuzz='^FuzzCompareMixedNumbers$' -fuzztime=30s
go test ./internal/executor -run='^$' -fuzz='^FuzzRun$' -fuzztime=30s
go test ./internal/adapter/json -run='^$' -fuzz='^FuzzJSONSource$' -fuzztime=30s
```

## Project structure

| Package | Responsibility |
| --- | --- |
| [clinq](clinq.go) | Public query API and record, source and output types |
| [cmd/clinq](cmd/clinq) | Command-line arguments, standard streams and signal handling |
| [internal/adapter/json](internal/adapter/json) | Streaming JSON and JSONL input, number normalisation and output framing |
| [internal/ast](internal/ast) | Expression, stage and pipeline nodes |
| [internal/compiler](internal/compiler) | Expression compilation, stage validation and query planning |
| [internal/core](internal/core) | Records, evaluators, compiled plans and I/O interfaces |
| [internal/eval](internal/eval) | Field lookup, operators and built-in functions |
| [internal/executor](internal/executor) | Streaming execution, cancellation, worker cleanup and runtime diagnostics |
| [internal/lexer](internal/lexer) | Tokenization and lexical diagnostics |
| [internal/parser](internal/parser) | Shared token cursor and syntax errors |
| [internal/parser/expression](internal/parser/expression) | Pratt parsing and expression depth checks |
| [internal/parser/pipeline](internal/parser/pipeline) | Stage chains and argument lists |
| [internal/token](internal/token) | Token kinds, source positions and spans |
