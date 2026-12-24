# Using the command line

[Install clinq](../README.md#installation) or [build it from source](development.md#build-and-test). If you built it locally, replace `clinq` with `./dist/clinq` in the commands below. The examples below use a POSIX shell.

Pass the query as a single argument. You can put `--output` before or after the query. Use `--help` to see the available options.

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
clinq 'where(age >= 18).select(name, age).take(2)' < users.json
```

**Output**

```json
[
  { "age": 32, "name": "Alice" },
  { "age": 24, "name": "Charlie" }
]
```

`where` excludes Bob, `select` drops the city field and `take(2)` stops after Alice and Charlie.

## Counting matches

Use the same `users.json` file to count all the adults, including Dana.

```sh
clinq 'where(age >= 18).count()' < users.json
```

Both `--output json` and `--output jsonl` print `3` followed by a newline. An empty input or a filter that matches nobody gives `0`.

The CLI waits until it has counted every record it needs. If reading or evaluating a record fails, it prints no count. A limit such as `take(2).count()` lets the query finish as soon as two records arrive.

## First and last matches

Use `users.json` to find the first and last adults in the file.

```sh
clinq 'where(age >= 18).select(name).first()' < users.json
clinq 'where(age >= 18).select(name).last()' < users.json
```

The first command prints `{"name":"Alice"}` and the second prints `{"name":"Dana"}`. Both output formats write a single JSON value followed by a newline.

With the default JSON output, you can see the difference between keeping a stream of records and asking for one value.

| Query                  | With `users.json`    | With empty input |
| ---------------------- | -------------------- | ---------------- |
| `select(name).take(1)` | `[{"name":"Alice"}]` | `[]`             |
| `select(name).first()` | `{"name":"Alice"}`   | `null`           |
| `select(name).last()`  | `{"name":"Dana"}`    | `null`           |

## Minimum and maximum

Find the youngest adult in `users.json`. The first command asks for their age and the second asks for their record.

```sh
clinq 'where(age >= 18).min(age)' < users.json
clinq 'where(age >= 18).minBy(age)' < users.json
```

The first prints `24`. The second prints `{"age":24,"city":"Bath","name":"Charlie"}`.

For the oldest person, use `max(age)` to get `41` or `select(name, age).maxBy(age)` to get `{"age":41,"name":"Dana"}`.

All four commands write one JSON value followed by a newline in either output format. If nothing matches, they print `null`. If a later record fails to parse or its key is invalid, the CLI reports the error and writes no result.

## Sorting results

Find the two oldest adults in `users.json` and print their names and ages, oldest first.

```sh
clinq --output jsonl 'where(age >= 18).orderByDescending(age).take(2).select(name, age)' < users.json
```

```jsonl
{"age":41,"name":"Dana"}
{"age":32,"name":"Alice"}
```

For the two youngest adults, change `orderByDescending(age)` to `orderBy(age)`. You'll get Charlie followed by Alice.

Both queries read the whole file before printing a record. If you only need the oldest adult, `where(age >= 18).select(name, age).maxBy(age)` returns Dana's record and [uses less memory](performance.md#finding-one-record-or-sorting).

## Input and output

The CLI skips leading whitespace and looks at the first character. A `[` starts an array of objects. A `{` starts JSON Lines (JSONL), where each non-blank line must contain one complete object. Empty or whitespace-only input produces zero records.

| Output option | For queries that return records | No matches |
| --- | --- | --- |
| `--output json` (default) | One JSON array followed by a newline | `[]` followed by a newline |
| `--output jsonl` | One JSON object per line, including a final newline | No output |

The CLI compiles the query before reading input. When clinq reads a whole JSON array, it checks that only whitespace follows the closing bracket. When `take` or `first()` stops the input early, later records can go unchecked. For example, if the first record is valid but the second is malformed, `first()` succeeds. On the same input, `last()` reports an error and writes no result.

## Errors and exit codes

**Check the exit status before using the result.** If a later operation fails, earlier writes remain visible and a JSON array may be incomplete. Even if sorting fails before it returns a record, the CLI may already have written the opening `[`. Help and diagnostics go to standard error.

| Exit code | Meaning |
| --- | --- |
| `0` | Success or help requested |
| `1` | Input, evaluation or output failure, or cancellation handled by the CLI |
| `2` | Invalid arguments or query |

## Cancellation

On Unix, pressing Ctrl+C or sending SIGTERM can stop the CLI even while it waits to read from or write to a pipe. On Windows, the CLI can also interrupt pipe reads and writes. It closes its own copy of the pipe handle and leaves the original open.

For a larger example, [investigate a checkout incident](../sample/README.md) using a generated HTTP log.
