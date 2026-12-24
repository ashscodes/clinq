# Query language

A query is a series of steps called stages. Join them with dots. Each stage works with the records it receives from the previous stage.

```text
where(age >= 18).select(name, age).take(2)
```

This query finds the first two adults and returns their names and ages. [Try it with a JSON array](cli.md#example-query).

## Stages

| Stage | What it does | Arguments |
| --- | --- | --- |
| `count()` | Returns the number of records that reach this stage | No arguments. Must be last. |
| `first()` | Returns the first record it receives, or `null` if there are none | No arguments. Must be last. |
| `last()` | Returns the last record it receives, or `null` if there are none | No arguments. Must be last. |
| `max(age)` | Returns the largest value | One expression. Must be last. |
| `maxBy(age)` | Returns the record with the largest value | One expression. Must be last. |
| `min(age)` | Returns the smallest value | One expression. Must be last. |
| `minBy(age)` | Returns the record with the smallest value | One expression. Must be last. |
| `orderBy(age)` | Sorts from smallest to largest | One expression |
| `orderByDescending(age)` | Sorts from largest to smallest | One expression |
| `select(name, age)` | Keeps the fields you choose | One or more field paths with unique output names |
| `skip(2)` | Skips the first two records and passes on the rest in order | One non-negative whole number that fits in an `int64` |
| `take(2)` | Stops after two records | One non-negative whole number that fits in an `int64` |
| `where(age >= 18)` | Keeps matching records | One expression that returns true or false |

Order matters. Suppose Alice is 32, Bob is 16 and Charlie is 24, in that order.

- `where(age >= 18).take(2)` returns Alice and Charlie.
- `take(2).where(age >= 18)` checks only Alice and Bob, so it returns Alice.
- `where(age >= 18).skip(1).take(1)` skips the first adult, Alice, and returns Charlie.
- `skip(1).take(1)` skips Alice and returns Bob.

After `select(name)`, later stages can only see `name`. For nested fields, `select(address.city)` returns a field called `city`. Selecting both `home.city` and `work.city` fails because both would have the same name.

For both `skip` and `take`, write the count as digits. Decimal numbers, exponents, field names and calculations such as `skip(1 + 1)` are rejected.

`skip(0)` passes every record through, while `take(0)` returns no records. If you skip more records than are available, the result is empty.

## Sorting records

Use `orderBy` for ascending order or `orderByDescending` for descending order. Both keep records with equal keys in their original order. The key is the value of the expression you pass in, such as `age` or `len(name)`. It follows the [same rules as `min` and `max`](#minimum-and-maximum).

With Alice, Bob and Charlie from the example above, moving `take` changes which people are considered.

| Query                            | Names in result order |
| -------------------------------- | --------------------- |
| `take(2).orderBy(age)`           | Bob, Alice            |
| `orderBy(age).take(2)`           | Bob, Charlie          |
| `orderByDescending(age).take(2)` | Alice, Charlie        |
| `orderBy(len(name))`             | Bob, Alice, Charlie   |

Sorting keeps all records it receives in memory until its input ends. For a continuous stream, put a limit before the sort, as in `take(100).orderBy(age)`. A limit after the sort only controls how many results you get.

If you only need the youngest person, `minBy(age)` gives the same record as `orderBy(age).first()` in [one pass without storing every record](performance.md#finding-one-record-or-sorting). Use `maxBy(age)` for the oldest.

## Choosing the first or last record

Use `first()` or `last()` on its own or at the end of a query. Both use the order in which records arrive. With Alice, Bob and Charlie in the same order as above, Charlie is the last adult even though Alice is older.

| Query                                   | Result               |
| --------------------------------------- | -------------------- |
| `where(age >= 18).select(name).first()` | `{"name":"Alice"}`   |
| `where(age >= 18).select(name).last()`  | `{"name":"Charlie"}` |
| `take(2).select(name).last()`           | `{"name":"Bob"}`     |
| `where(age >= 65).first()`              | `null`               |

Use `take(1)` if you want to keep working with the result. For example, `take(1).select(name)` is valid. With `first()`, put the selection first, as in `select(name).first()`.

## Counting records

Use `count()` on its own to count every record, or put it at the end of a query to count the results. With Alice, Bob and Charlie from the example above, the order of the stages changes the answer.

| Query | Result | What gets counted |
| --- | --- | --- |
| `count()` | `3` | Everyone |
| `where(age >= 18).count()` | `2` | Alice and Charlie |
| `take(2).where(age >= 18).count()` | `1` | Only Alice qualifies among the first two people |
| `where(age >= 65).count()` | `0` | Nobody matches |

A count is a single number, so no stage can follow it. To count people who live in London, put the condition in `where` and leave the parentheses in `count()` empty.

```text
where(address.city == "London").count()
```

## Minimum and maximum

Use `min` or `max` for the value itself. Use `minBy` or `maxBy` for the record that produced it. With Alice, Bob and Charlie from the example above, you can ask for the youngest adult's age or their whole record.

| Query                           | Result                        |
| ------------------------------- | ----------------------------- |
| `where(age >= 18).min(age)`     | `24`                          |
| `where(age >= 18).minBy(age)`   | `{"age":24,"name":"Charlie"}` |
| `max(len(name))`                | `7`                           |
| `select(name).maxBy(len(name))` | `{"name":"Charlie"}`          |
| `where(age >= 65).max(age)`     | `null`                        |

All four return `null` if no records reach them. If several records tie, the first wins. This also preserves the first value's type when numbers such as `2.0` and `2` compare equal.

The expression must produce numbers throughout the query or strings throughout it. Integers and finite floats can mix. Strings are compared byte by byte in UTF-8 order, with case preserved. A missing field, a `null`, a boolean, an array, an object or a mix of strings and numbers causes an error.

## Expressions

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

## When a field is missing

Field names are case-sensitive. If a record contains `{"name":null}`, then `name == null` is true. If the record has no `name` field, looking it up raises an error. In a path like `address.city`, `address` must be an object.

Clinq checks the right side of `&&` or `||` only when it needs that value to decide the result. For example, consider `age + 5 > 30 && active`.

| Record | Result | Why |
| --- | --- | --- |
| `{"age": 26, "active": true}` | `true` | Both conditions pass. |
| `{"age": 25}` | `false` | The first condition is false, so `&&` skips the lookup of `active`. |
| `{"age": 26}` | Missing field error | The first condition is true, so the evaluator needs `active`. |

## String functions

| Built-in | Example | Result |
| --- | --- | --- |
| `len` counts Unicode code points | `len("café")` | `4` |
| `contains` checks for a case-sensitive substring | `contains("Alice", "ali")` | `false` |
| `lower` converts text to lowercase | `lower("ÉCOLE")` | `"école"` |

## Numbers

Whole numbers such as `42` use Go's `int64` type. Numbers with a decimal point or exponent, such as `42.0` or `1e3`, use `float64`.

If you supply records from Go, [`clinq.NormalizeItem`](adapters.md#writing-a-source) can convert values such as `int` and `float32` before the query runs. The JSON adapter handles this automatically.

- Integer arithmetic fails if the result falls outside the `int64` range.
- Division always returns a floating-point number. The remainder operator (`%`) requires two integers.
- Floating-point calculations can round. If arithmetic requires converting an integer to a float, clinq checks that the conversion keeps the exact value.
- Comparisons keep the full precision of integers, even when comparing them with floats.

When writing JSON or JSONL, clinq keeps a decimal point or exponent on floats that represent whole numbers. Reading the output again preserves the difference between `42` and `42.0`, even inside nested objects and arrays.
