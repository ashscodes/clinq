# How clinq runs a query

The compiler prepares the query once. You can then run it against different sources of records.

```text
Query → Lexer → Parser → AST → Compiler → Plan
                                           │
                                           ▼
Source ────────────────────────────────→ Executor → Output
```

## Preparing the query

The lexer splits the query into tokens, such as field names, numbers and operators. The [parser](../internal/parser) turns those tokens into an abstract syntax tree (AST). [`ParsePipeline`](../internal/parser/pipeline.go) reads the stages in order and calls [`ParseExpression`](../internal/parser/expression.go) for each argument. Both use the same [cursor](../internal/parser/cursor.go) to track the next token.

For example, the Pratt parser groups `age + 5 > 30 && active` according to operator precedence.

```text
&&
├── >
│   ├── +
│   │   ├── age
│   │   └── 5
│   └── 30
└── active
```

This tree shows that clinq adds 5 to the age before comparing the result with 30. It looks up `active` only if that comparison succeeds.

The [compiler](../internal/compiler/pipeline.go) checks stage names, function names, argument counts and numeric limits before reading any input. It turns each expression into a reusable Go function. Field lookups and checks on record values happen as each record arrives.

For example, `where(age >= 18).select(name, age).take(2)` becomes three steps in the [execution plan](../internal/core/plan.go). The first checks the age, the second builds a record containing just the chosen fields and the third limits the results. The order matches the query.

## Processing records

The [executor](../internal/executor/executor.go) processes records as they arrive. Each run has its own workers and counters, so concurrent runs can share a plan. Workers pass records through unbuffered channels. A worker can send a record only when the next stage is ready to receive it.

When `take` reaches its limit, earlier stages stop and later stages finish processing the last record. This lets a query finish even when the source keeps producing records. Caller cancellation stops the whole run. The executor waits for all workers to exit before returning, so [sources and outputs](../internal/core/io.go) must cooperate with cancellation.

See the [performance measurements](performance.md) for the cost of adding stages and selecting more fields.

## Sorting records

The compiler turns the argument to `orderBy` or `orderByDescending` into a function that computes a sort key. The [ordering worker](../internal/executor/order.go) calls it once per record and stores the record and key together in a slice private to that run. It checks each key as it arrives, so a bad key or an upstream error stops the sort before it sends any records.

Once the input ends, the worker calls `slices.SortStableFunc`. For descending order it swaps the comparison operands. This keeps tied records in their original order in both directions. The worker checks for cancellation before and after sorting and while sending results. A sort already in progress can finish before cancellation takes effect.

Memory grows with the number and size of the records reaching the sort. In `take(100).orderBy(age)`, the worker holds at most 100 records. In `orderBy(age).take(100)`, it holds the entire input. See [how sorting compares with `minBy`](performance.md#finding-one-record-or-sorting).

## Returning a single value

A terminal operation finishes the query with one value. The compiler keeps these operations separate from stages that pass records along. Used alone, they read directly from the source. After a stage such as `where(active)`, they see only the matching records.

- `count()` keeps a running total and returns zero for empty input.
- `first()` stops earlier stages as soon as it receives a record. The executor keeps the output open so it can write that record.
- `last()` keeps just the most recent record until its input ends. For example, `take(2).last()` can finish as soon as the second record arrives.
- `min` and `max` keep the smallest or largest value seen so far.
- `minBy` and `maxBy` also keep the record that produced that value.

For all four minimum and maximum operations, the [executor](../internal/executor/terminal.go) evaluates the expression once per record and checks the first value even if it is the only one. It uses the [same comparison rules](../internal/eval/operator.go) as `<` and `>`, so equal values leave the first match in place. Each makes one pass and uses constant extra space as the record count grows.

In Go, `query.ResultKind()` tells you what your output will receive before you run the query.

| Result kind | What happens after `Begin` on a successful run |
| --- | --- |
| `clinq.Records` | The executor calls `WriteItem` for each record as it arrives. |
| `clinq.Value` | The executor waits for all workers to finish, then calls `WriteValue` once. |

`count()` returns an `int64`. `min` and `max` return an `int64`, `float64` or `string`. `first()`, `last()`, `minBy` and `maxBy` return a `clinq.Item`. On empty input, `count()` returns zero and the others return `nil`.

Both paths finish with `End` on success. If a terminal encounters an error while reading records, the executor skips both `WriteValue` and `End`.

## Go API and adapters

The [Go API](adapters.md) connects a compiled query to a source and an output. You can use either half of the JSON adapter independently. A custom source can call `clinq.NormalizeItem` before passing a record to the executor. The JSON source already supplies values in the expected form.

When a query fails, [`clinq.Diagnostic`](../diagnostic.go) keeps the underlying error and adds the available details about the query, stage or input record.

## Project structure

| Package | Responsibility |
| --- | --- |
| [clinq](../clinq.go) | Public query API and record, source and output types |
| [adapter/json](../adapter/json) | Public constructors for JSON and JSONL sources and outputs |
| [cmd/clinq](../cmd/clinq) | Command-line arguments, standard streams and signal handling |
| [internal/adapter/json](../internal/adapter/json) | Streaming JSON and JSONL input, number normalisation and output framing |
| [internal/ast](../internal/ast) | Expression, stage and pipeline nodes |
| [internal/compiler](../internal/compiler) | Expression compilation, stage validation and query planning |
| [internal/core](../internal/core) | Records, evaluators, compiled plans and I/O interfaces |
| [internal/eval](../internal/eval) | Field lookup, operators and built-in functions |
| [internal/executor](../internal/executor) | Streaming stages, sorting, terminal operations, cancellation, worker cleanup and runtime diagnostics |
| [internal/jsonnumber](../internal/jsonnumber) | Shared rules for converting JSON numbers to Go numbers |
| [internal/lexer](../internal/lexer) | Splitting query text into tokens and tracking their locations |
| [internal/normalize](../internal/normalize) | Checks custom records and converts their values without changing the input |
| [internal/parser](../internal/parser) | Pipeline stages, expression precedence, depth checks and syntax errors |
| [internal/token](../internal/token) | Token kinds, source positions and spans |
| [sample](../sample) | Generates the HTTP request log used in the walkthrough |
