# Investigate a checkout incident

A customer in Manchester reports that checkout stopped working shortly after 14:00 UTC. Which requests failed, where did they go, and how long did customers wait?

[requests.json](requests.json) contains **100,000 synthetic HTTP requests** in chronological order, covering ten hours on 15 January 2026. The file is a single JSON array of about 21 MB. Each object occupies one line so you can inspect individual records in an editor. All data is fictional.

## Get started

Run the commands from the **repository root** in a POSIX shell with Go 1.26 or later.

```sh
go build -o ./dist/clinq ./cmd/clinq
./dist/clinq 'take(1)' < sample/requests.json
```

The first record looks like this, formatted for readability.

```json
{
  "id": 1,
  "time": "2026-01-15T09:00:00.000Z",
  "region": "eu-west",
  "service": "catalog",
  "method": "GET",
  "path": "/api/categories",
  "status": 200,
  "durationMs": 59,
  "client": {"country": "DE", "city": "Berlin"},
  "error": null
}
```

`region` identifies the server region. The nested `client` object describes the caller's location. All timestamps use UTC and the same precision, so you can compare them as strings.

## Find the first checkout 503 after 14:00

```sh
./dist/clinq --output jsonl \
  'where(time >= "2026-01-15T14:00:00.000Z" && path == "/api/checkout" && status == 503).select(id, time, status, region, error).take(1)' \
  < sample/requests.json
```

The first match identifies a payment failure in `eu-west`. With `take(1)` after the filter, the CLI can stop as soon as it finds a match.

```json
{"error":"payment_unavailable","id":50865,"region":"eu-west","status":503,"time":"2026-01-15T14:05:11.040Z"}
```

## Check the Manchester report

```sh
./dist/clinq --output jsonl \
  'where(status == 503 && lower(client.city) == "manchester").select(id, time, client.city, durationMs)' \
  < sample/requests.json
```

Expect **9 matches**, starting with request `51020`. Projecting `client.city` gives the output field `city`. Remove the city condition to see all 77 requests that returned 503.

## Find failed requests that took at least two seconds

The first command streams the failed requests to the second as JSON Lines. The second filters by duration and selects three fields.

```sh
./dist/clinq --output jsonl 'where(status == 503)' < sample/requests.json |
  ./dist/clinq --output jsonl 'where(durationMs >= 2 * 1000).select(id, client.city, durationMs)'
```

Expect **43 matches**. The first is request `50874` from Berlin, which took 2,123 ms.

## Check for slow successes across the full log

Even a successful response can leave someone waiting. Count responses with a 2xx status that took at least one second.

```sh
./dist/clinq --output jsonl \
  'where(status >= 200 && status < 300 && durationMs >= 1000)' \
  < sample/requests.json | wc -l
```

Expect **343**. This query scans all 100,000 records. The shell's `wc -l` counts the matches because JSONL writes one line per result.
