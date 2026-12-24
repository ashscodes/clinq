# clinq

[![CI](https://github.com/ashscodes/clinq/actions/workflows/ci.yml/badge.svg)](https://github.com/ashscodes/clinq/actions/workflows/ci.yml) [![Go version](https://img.shields.io/github/go-mod/go-version/ashscodes/clinq)](go.mod)

A LINQ-inspired streaming query engine for JSON and JSON Lines, written in Go.

Filter records with `where`, choose fields with `select` and combine `skip` and `take` to return a slice of the results. You can pipe data into the CLI or use the Go package with your own data sources.

## Quick start

Build the CLI with Go 1.26 or later. The examples below use a POSIX shell.

```sh
git clone https://github.com/ashscodes/clinq.git
cd clinq
go build -o ./dist/clinq ./cmd/clinq
```

Find the first two adults and return their names.

```sh
printf '%s\n' '{"name":"Alice","age":32}' '{"name":"Bob","age":16}' '{"name":"Charlie","age":24}' |
  ./dist/clinq 'where(age >= 18).select(name).take(2)'
```

```json
[{ "name": "Alice" }, { "name": "Charlie" }]
```

The CLI detects JSON arrays and JSON Lines automatically. For record queries, it writes a JSON array by default. Add `--output jsonl` for one object per line.

For a single match, finish with [`first()` or `last()`](docs/cli.md#first-and-last-matches). Both return `null` if nothing matches.

Most stages stream records as they arrive. [Sorting](docs/language.md#sorting-records) holds all its input in memory before returning the first record. **Check the exit status** before using the result, since a later error can leave partial output.

## Try a larger dataset

A customer in Manchester reports that checkout stopped working. Generate 100,000 sample HTTP requests and find the first five requests from Manchester that returned HTTP 503.

```sh
go run ./sample
./dist/clinq --output jsonl \
  'where(status == 503 && client.city == "Manchester").select(time, path, error).take(5)' \
  < sample/requests.json
```

The first match shows a payment service failure at 14:06 UTC. To count all matching requests, keep the filter and finish with `count()`.

```sh
./dist/clinq 'where(status == 503 && client.city == "Manchester").count()' < sample/requests.json
```

The default sample gives `19`. Follow the [checkout incident walkthrough](sample/README.md) to investigate those requests. You can also generate the log with `make sample`.

## Go API

Compile a query once with [`clinq`](clinq.go). Use [`adapter/json`](adapter/json) to read and write JSON, or supply your own source or output.

```go
query, err := clinq.Compile("where(age >= 18).select(name).take(2)")
if err != nil {
	return err
}
src := clinqjson.NewSource(r, clinqjson.Auto)
out := clinqjson.NewOutput(w, clinqjson.JSONL)
return query.Run(ctx, src, out)
```

The [complete example](example_test.go) imports `github.com/ashscodes/clinq/adapter/json` as `clinqjson`. The Go API is still evolving.

## Project status

The CLI and Go package support the same [query stages](docs/language.md#stages), including [`orderBy` and `orderByDescending`](docs/cli.md#sorting-results). The project uses only the Go standard library.

In an [in-memory benchmark](docs/performance.md#pipeline-throughput) on an Apple M1 Pro, `where(active)` processed 2.05 million records per second. This measures filtering alone, excluding compilation and JSON input and output.

## Documentation

| Guide | What you'll find |
| --- | --- |
| [Command line](docs/cli.md) | Input and output formats, exit codes and cancellation |
| [Query language](docs/language.md) | Stage order, nested fields, expressions and built-in functions |
| [Go API and adapters](docs/adapters.md) | Run queries, supply records and handle errors |
| [How clinq works](docs/architecture.md) | How a query becomes a streaming pipeline |
| [Performance](docs/performance.md) | Benchmarks, memory usage and commands to reproduce the results |
| [Development](docs/development.md) | Tests, Makefile shortcuts and CI checks |

## Licence

clinq is available under the [MIT License](LICENSE).
