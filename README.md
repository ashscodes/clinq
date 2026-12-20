# clinq

[![CI](https://github.com/ashscodes/clinq/actions/workflows/ci.yml/badge.svg)](https://github.com/ashscodes/clinq/actions/workflows/ci.yml) [![Go version](https://img.shields.io/github/go-mod/go-version/ashscodes/clinq)](go.mod)

A LINQ-inspired streaming query engine for JSON and other structured data, written in Go.

`clinq` aims to make data transformations easy to read from left to right. Each stage in a query takes the previous stage’s output and passes its results to the next.

> **Early development.** The lexer and expression parser are complete. You can [run the parser tests](#development) today. Expression evaluation, full pipelines, the public Go API and the CLI are still in development.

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

### Planned pipelines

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

### Expression syntax available today

The parser builds an abstract syntax tree (AST) and preserves source locations for diagnostics. It recognizes function calls and field paths without reading records or resolving names.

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

## Architecture

The goal is a reusable Go library and a thin CLI. A query will compile once into a plan that can run against multiple input streams.

```text
Query → Lexer → Parser → AST → Compiler → Compiled plan
                                                │
                                                ▼
Records → Input adapter ───────────────────→ Executor → Output adapter
```

Adapters will handle format-specific details, starting with JSON arrays and JSON Lines (JSONL). Filtering, projection and limiting should process records as they arrive. Operations such as sorting will need to buffer records.

## Roadmap

- [x] **M1** — Tokenization and source tracking
- [x] **M2** — Expression AST and Pratt parser
- [ ] **M3** — Values and expression compilation
- [ ] **M4** — Pipeline parsing and plan compilation
- [ ] **M5** — In-memory execution and stream lifecycle
- [ ] **M6** — JSON and JSONL adapters, CLI and first end-to-end queries
- [ ] **M7** — Remaining operators and aggregates
- [ ] **M8** — Public Go API and release preparation

## Development

Use Go 1.26 or later. The project currently uses only the Go standard library.

```sh
git clone https://github.com/ashscodes/clinq.git
cd clinq
```

Run the [precedence test](internal/parser/expression/expression_test.go) to check the tree shown above.

```sh
go test ./internal/parser/expression -run '^TestParsePrecedence$' -v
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
```

## Project structure

All implementation packages are private to the module while the public API takes shape.

| Package | Responsibility |
| --- | --- |
| [internal/ast](internal/ast) | Expression tree nodes |
| [internal/lexer](internal/lexer) | Tokenization and lexical diagnostics |
| [internal/parser](internal/parser) | Shared token cursor and syntax errors |
| [internal/parser/expression](internal/parser/expression) | Pratt parsing and expression depth checks |
| [internal/token](internal/token) | Token kinds, source positions and spans |
