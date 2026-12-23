# Using the command line

Follow the [quick start](../README.md#quick-start) to build clinq. The examples below use a POSIX shell.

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

## Counting matches

Use the same `users.json` file to count all the adults, including Dana.

```sh
./dist/clinq 'where(age >= 18).count()' < users.json
```

Both `--output json` and `--output jsonl` print `3` followed by a newline. An empty input or a filter that matches nobody gives `0`.

The CLI waits until it has counted every record it needs. If reading or evaluating a record fails, it prints no count. A limit such as `take(2).count()` lets the query finish as soon as two records arrive.

## Input and output

The CLI skips leading whitespace and looks at the first character. A `[` starts an array of objects. A `{` starts JSON Lines (JSONL), where each non-blank line must contain one complete object. Empty or whitespace-only input produces zero records.

| Output option | For queries that return records | No matches |
| --- | --- | --- |
| `--output json` (default) | One JSON array followed by a newline | `[]` followed by a newline |
| `--output jsonl` | One JSON object per line, including a final newline | No output |

The CLI compiles the query before reading input. When clinq reads a whole JSON array, it checks that only whitespace follows the closing bracket. A query that stops early with `take` can leave later records unvalidated.

## Errors and exit codes

**Check the exit status before using the result.** The CLI writes records as they arrive. If a later operation fails, earlier writes remain visible and a JSON array may be incomplete. Help and diagnostics go to standard error.

| Exit code | Meaning |
| --- | --- |
| `0` | Success or help requested |
| `1` | Input, evaluation or output failure, or cancellation handled by the CLI |
| `2` | Invalid arguments or query |

## Cancellation

On Unix, pressing Ctrl+C or sending SIGTERM can stop the CLI even while it waits to read from or write to a pipe. On Windows, the CLI can also interrupt pipe reads and writes. It closes its own copy of the pipe handle and leaves the original open.

For a larger example, [investigate a checkout incident](../sample/README.md) using a generated HTTP log.
