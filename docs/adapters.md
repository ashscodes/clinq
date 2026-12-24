# Using clinq from Go

A source supplies records. An output receives the results. You can use the [JSON adapter](../adapter/json) for either or both, or write your own.

## Run a query

This program finds the youngest active person. Save it as `main.go` in a separate Go module that depends on `github.com/ashscodes/clinq` and run `go run .`.

```go
package main

import (
	"context"
	"log"
	"os"
	"strings"

	"github.com/ashscodes/clinq"
	clinqjson "github.com/ashscodes/clinq/adapter/json"
)

func main() {
	q, err := clinq.Compile("where(active).select(name, age).minBy(age)")
	if err != nil {
		log.Fatal(err)
	}

	input := `[
		{"name":"Alice","age":32,"active":true},
		{"name":"Bob","age":17,"active":false},
		{"name":"Dan","age":21,"active":true}
	]`
	src := clinqjson.NewSource(strings.NewReader(input), clinqjson.Auto)
	out := clinqjson.NewOutput(os.Stdout, clinqjson.JSONL)
	if err := q.Run(context.Background(), src, out); err != nil {
		log.Fatal(err)
	}
}
```

```json
{ "age": 21, "name": "Dan" }
```

You can reuse the compiled query, including from several goroutines at once. Give each run its own source and output. See the [tested example](../example_test.go) and the [separate consumer module](../test/consumer/consumer_test.go).

## Choose a JSON format

| Constructor | Format | Behaviour |
| --- | --- | --- |
| `NewSource` | `Auto` (zero value) | Detects an array or JSON Lines. Blank input produces no records. |
| `NewSource` | `Array` | Reads objects from a JSON array. |
| `NewSource` | `Lines` | Reads one object per non-blank line. |
| `NewOutput` | `JSON` (zero value) | Writes a record stream as an array, including `[]` for an empty stream. |
| `NewOutput` | `JSONL` | Writes one object per line. An empty stream writes nothing. |

For a [terminal stage](language.md#stages) such as `minBy`, both output formats write one JSON value followed by a newline. On empty input, `count()` returns `0` and the other terminal stages return `null`.

The constructors do no I/O. `Begin` checks the output settings before the source starts. `Read` checks the input settings. A query such as `take(0)` needs no records and can succeed even with an invalid input format. An early result does not guarantee that the input was untouched or that every record was valid.

You own the reader and writer. Flush buffered output and close any files you open. If an operation can block, arrange to interrupt it on cancellation, for example by setting a deadline on a connection. Cancelling a context alone cannot unblock an arbitrary reader or writer. A failed run may leave partial output, including an unfinished JSON array.

## Writing a source

To implement [`clinq.Source`](../clinq.go), provide a `Read` method. This example uses `NormalizeItem` to convert values such as an age stored as a Go `int` before handing each record to the query.

```go
type rows []clinq.Item

func (r rows) Read(ctx context.Context, emit func(clinq.Item) error) error {
	for _, row := range r {
		if err := ctx.Err(); err != nil {
			return err
		}
		item, err := clinq.NormalizeItem(row)
		if err != nil {
			return err
		}
		if err := emit(item); err != nil {
			return err
		}
	}
	return nil
}
```

Call `emit` in order, one record at a time. Stop immediately if it returns an error and return that error unchanged. Do not keep the callback after `Read` returns. Once you emit a record, leave it and its nested values unchanged. The output may keep them.

A `clinq.Item` is a non-nil map. Its values can be booleans, valid UTF-8 strings, `int64`, finite `float64`, non-nil `map[string]any` or `[]any`, or `nil` for an explicit null. Looking up a missing field is an error.

[`NormalizeItem`](../normalize.go) is optional if you already supply these types. The JSON adapter handles its own conversions.

- Built-in integer types such as `int` and `int32` become `int64`. Unsigned values must fit in `int64`. The helper rejects `uintptr`.
- If you define a numeric type such as `type Age int`, convert its values to a supported type first, for example with `int(age)`.
- Finite `float32` values become `float64`. For `encoding/json.Number`, `42` becomes an integer while `42.0` and `4.2e1` become floats. A string such as `"42"` stays a string.
- A nested `clinq.Item` becomes a `map[string]any`, even inside an array. For a list of records, use `[]any{clinq.Item{"age": 32}}`. The helper doesn't accept `[]clinq.Item`.
- The helper checks nested values and copies only the maps and slices that need to change. The result can share storage with the original. Treat both as read-only after emission.
- Invalid values, cycles and excessive nesting return an error with the affected path and leave the input unchanged.

## Writing an output

`q.ResultKind()` tells you what the query will return. Implement all four methods of [`clinq.Output`](../clinq.go). The executor calls them sequentially.

| Method | When it runs |
| --- | --- |
| `Begin(context.Context, clinq.ResultKind) error` | Before the source starts, with `clinq.Records` or `clinq.Value`. |
| `WriteItem(context.Context, clinq.Item) error` | Once per record in a stream. You may retain records as long as you keep them read-only. |
| `WriteValue(context.Context, any) error` | Once for a successful terminal query, after the workers stop. |
| `End(context.Context) error` | After successful processing and all writes. Returning nil completes the run. |

`WriteValue` receives an `int64` for `count`, a number or string for `min` and `max`, or a record for `first`, `last`, `minBy` and `maxBy`. Handle `nil` for an empty input except with `count`. Keep essential cleanup outside `End` because earlier failures can skip it.

## Handling errors

Use `errors.As` with errors from `Compile` or `Run` to inspect a [diagnostic](../diagnostic.go). For example, to report where evaluation failed, import `errors` and `log` and use the following check.

```go
var d *clinq.Diagnostic
if errors.As(err, &d) && d.Phase == clinq.PhaseEvaluate {
	log.Printf("stage %d (%s), record %d: %v", d.StageIndex, d.Stage, d.Record, d)
}
```

`Phase` distinguishes lexing, parsing, compilation, input, evaluation and output. Use `errors.Is` to check for `context.Canceled` or `context.DeadlineExceeded` even when the error is wrapped.

- `StageIndex` counts stages from one. `Record` counts records reaching that stage, so the first record after a filter might be the tenth input record.
- `InputRecord` identifies the input record being attempted. A missing closing bracket can point to the next expected record. `InputLine` counts physical lines, including blank lines.
- `Span` points into the query from `Start` up to but excluding `End`. Lines and columns start at one. Columns count Unicode code points and byte offsets start at zero.

Unavailable record, line and stage numbers are zero. A missing query location has a nil `Span`.
