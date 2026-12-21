# clinq

[![CI](https://github.com/ashscodes/clinq/actions/workflows/ci.yml/badge.svg)](https://github.com/ashscodes/clinq/actions/workflows/ci.yml) [![Go version](https://img.shields.io/github/go-mod/go-version/ashscodes/clinq)](go.mod)

A LINQ-inspired streaming query engine for JSON and other structured data, written in Go.

`clinq` aims to make data transformations easy to read from left to right. Each stage in a query takes the previous stage’s output and passes its results to the next.

> **Current status.** `clinq` parses and compiles `where`, `select` and `take` into reusable query plans. You can [run the example tests](#development) to inspect a plan and evaluate individual expressions against in-memory records. Running a complete pipeline is next. The CLI and public Go API are still planned.

## Preview

The planned CLI will let you filter a stream of users, keep selected fields and limit the number of results in one query.

```sh
clinq 'where(age >= 18).select(name, age).take(2)' < users.json
```

**Input (`users.json`)**

```json
[
  { "name": "Alice", "age": 32, "city": "Leeds" },
  { "name": "Bob", "age": 16, "city": "York" },
  { "name": "Charlie", "age": 24, "city": "Bath" },
  { "name": "Dana", "age": 41, "city": "Hull" }
]
```

**Expected output**

```json
[
  { "name": "Alice", "age": 32 },
  { "name": "Charlie", "age": 24 }
]
```

`where` excludes Bob, `select` drops the city field and `take(2)` stops after Alice and Charlie.

## Query language

### Compiling a pipeline

The [pipeline compiler](internal/compiler/pipeline.go) turns the preview query into three steps in source order. It validates the entire query before reading any records.

| Stage | Compiled step | Argument rules |
| --- | --- | --- |
| `where(age >= 18)` | Filter with a compiled predicate | One expression |
| `select(name, age)` | Project the fields `name` and `age` | One or more field paths with unique output names |
| `take(2)` | Limit the result to two records | One non-negative integer literal that fits in `int64` |

`select(address.city)` uses the last part of the path, `city`, as the output name. In `select(home.city, work.city)`, both paths produce `city`, so compilation fails. The error identifies the stage and points to `work.city`.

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

## Performance

The [expression benchmarks](internal/compiler/compiler_test.go) measure one evaluation of a precompiled expression against an in-memory record. All four numeric comparisons below ran without heap allocations.

| Expression | Record field | ns/op | B/op | allocs/op |
| --- | --- | ---: | ---: | ---: |
| `price > 100` | `price = int64(125)` | 20.12 | 0 | 0 |
| `price > 100.0` | `price = float64(125.5)` | 20.48 | 0 | 0 |
| `price > 100.0` | `price = int64(125)` | 21.39 | 0 | 0 |
| `price > 100` | `price = float64(125.5)` | 21.60 | 0 | 0 |
| `name` | `name = "BLUEBIRD"` | 17.53 | 0 | 0 |
| `len(name)` | `name = "BLUEBIRD"` | 32.12 | 0 | 0 |
| `contains(name, "BLUE")` | `name = "BLUEBIRD"` | 37.01 | 0 | 0 |
| `contains(lower(name), "blue")` | `name = "BLUEBIRD"` | 90.08 | 24 | 2 |

For mixed numeric comparisons, every integer from −2⁵³ through 2⁵³ can be converted exactly to `float64`. Outside that range, the evaluator uses exact rational comparison, which can allocate.

Results are medians of ten runs on an Apple M1 Pro (darwin/arm64). They exclude compilation and I/O. Timings and allocations can vary with hardware, Go version and input data. [Run the benchmarks](#benchmarks) to compare results on your machine.

## Architecture

The pipeline parser delegates each argument to the expression parser. The compiler builds a [plan](internal/core/plan.go) with reusable predicates and field evaluators that can run concurrently against read-only records. Inspecting a plan returns a copy of its steps and projections.

```text
Query → Lexer → Parser → AST → Compiler → Compiled plan
                                                │
                                                ▼
Records → Input adapter ───────────────────→ Executor → Output adapter  (planned)
```

Adapters will handle format-specific details, starting with JSON arrays and JSON Lines (JSONL). Filtering, projection and limiting should process records as they arrive. Operations such as sorting will need to buffer records.

## Roadmap

- [x] Tokenization and source tracking
- [x] Expression AST and Pratt parser
- [x] Values and expression compilation
- [x] Pipeline parsing and plan compilation
- [ ] In-memory execution and stream lifecycle
- [ ] JSON and JSONL adapters, CLI and first end-to-end queries
- [ ] Remaining operators and aggregates
- [ ] Public Go API and release preparation

## Development

Use Go 1.26 or later. The project currently uses only the Go standard library.

```sh
git clone https://github.com/ashscodes/clinq.git
cd clinq
```

The [pipeline test](internal/compiler/pipeline_test.go) compiles `where(age >= 18).select(name).take(2)`, checks the three steps and evaluates the predicate and projection for ages 17 and 18.

```sh
go test ./internal/compiler -run '^TestCompilePipelineComplete$' -v
```

Run the [precedence test](internal/parser/expression/expression_test.go) to check the expression tree shown above, then the [compiler test](internal/compiler/compiler_test.go) to see how the same expression behaves across records.

```sh
go test ./internal/parser/expression -run '^TestParsePrecedence$' -v
go test ./internal/compiler -run '^TestCompileExpressionAcrossRecords$' -v
```

### Build and test

`go build ./...` checks that the packages compile. There is no CLI binary yet.

```sh
go build ./...
go test ./...
```

### CI checks

The [CI workflow](.github/workflows/ci.yml) checks formatting, runs static analysis, builds the packages and runs the tests with race detection and coverage. It runs on pushes to `main` and pull requests targeting `main`.

```sh
gofmt -l .
go vet ./...
go build ./...
go test -race -cover ./...
```

A clean formatting check prints no filenames.

### Fuzz testing

Regular tests run the seed cases. To explore additional inputs, run each fuzz target separately.

```sh
go test ./internal/lexer -run='^$' -fuzz='^FuzzLexer$' -fuzztime=30s
go test ./internal/parser/expression -run='^$' -fuzz='^FuzzExpression$' -fuzztime=30s
go test ./internal/parser/pipeline -run='^$' -fuzz='^FuzzPipeline$' -fuzztime=30s
go test ./internal/compiler -run='^$' -fuzz='^FuzzCompile$' -fuzztime=30s
go test ./internal/compiler -run='^$' -fuzz='^FuzzCompilePipeline$' -fuzztime=30s
go test ./internal/eval -run='^$' -fuzz='^FuzzCheckedArithmetic$' -fuzztime=30s
go test ./internal/eval -run='^$' -fuzz='^FuzzCompareMixedNumbers$' -fuzztime=30s
```

### Benchmarks

To run the [performance examples](#performance), benchmark the compiled comparisons and built-in calls together.

```sh
go test ./internal/compiler -run='^$' -bench='^BenchmarkEvaluate(Expression|Builtin)$' -benchmem
```

The full suite also measures compilation, numeric comparisons, integer promotion and short-circuit evaluation.

```sh
go test ./internal/eval ./internal/compiler -run='^$' -bench=. -benchmem
```

Use `-count=10` to collect ten samples per benchmark for a before-and-after comparison.

```sh
go test ./internal/eval ./internal/compiler -run='^$' -bench=. -benchmem -count=10
```

## Project structure

All implementation packages are private to the module while the public API takes shape.

| Package | Responsibility |
| --- | --- |
| [internal/ast](internal/ast) | Expression, stage and pipeline nodes |
| [internal/compiler](internal/compiler) | Expression compilation, stage validation and query planning |
| [internal/core](internal/core) | Records, evaluators, plans and steps |
| [internal/eval](internal/eval) | Field lookup, operators and built-in functions |
| [internal/lexer](internal/lexer) | Tokenization and lexical diagnostics |
| [internal/parser](internal/parser) | Shared token cursor and syntax errors |
| [internal/parser/expression](internal/parser/expression) | Pratt parsing and expression depth checks |
| [internal/parser/pipeline](internal/parser/pipeline) | Stage chains and argument lists |
| [internal/token](internal/token) | Token kinds, source positions and spans |
