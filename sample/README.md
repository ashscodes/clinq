# Investigate a checkout incident

A customer in Manchester reports that checkout stopped working shortly after 14:00 UTC. Which requests failed, where did they go, and how long did customers wait?

Generate **100,000 synthetic HTTP requests** in chronological order, covering ten hours on 15 January 2026. The resulting `sample/requests.json` is a single JSON array of about 21 MB, with one object per line.

## Get started

From the **repository root**, run the [Go generator](generate.go) with Go 1.26 or later. The same command works in Bash and PowerShell.

```sh
go run ./sample
```

You can also use `make sample`. Both commands replace the Git-ignored `sample/requests.json` using a fixed seed. The results below use the default 100,000 records.

For a larger log, run `go run ./sample -count 1000000` or `make sample COUNT=1000000`. Each request is 360 ms after the previous one, so increasing the count extends the timeline. Run the default command again to restore the walkthrough data.

### Bash

```sh
go build -o ./dist/clinq ./cmd/clinq
./dist/clinq 'take(1)' < sample/requests.json
```

### PowerShell

```powershell
go build -o ./dist/clinq.exe ./cmd/clinq
Get-Content -Raw ./sample/requests.json | ./dist/clinq.exe 'take(1)'
```

The remaining examples use Bash. In PowerShell, pipe the file into the executable as above and replace `take(1)` with the query you want to try.

The first record looks like this, formatted for readability.

```json
{
  "id": 1,
  "time": "2026-01-15T09:00:00.000Z",
  "region": "eu-west",
  "service": "catalog",
  "method": "GET",
  "path": "/api/products",
  "status": 200,
  "durationMs": 125,
  "client": {"country": "GB", "city": "London"},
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
{"error":"payment_unavailable","id":50866,"region":"eu-west","status":503,"time":"2026-01-15T14:05:11.400Z"}
```

## Check the Manchester report

```sh
./dist/clinq --output jsonl \
  'where(status == 503 && lower(client.city) == "manchester").select(id, time, client.city, durationMs)' \
  < sample/requests.json
```

Expect **19 matches**, starting with request `51017`. Projecting `client.city` gives the output field `city`. Remove the city condition to see all 110 requests that returned 503.

## Find failed requests that took at least two seconds

The first command streams the failed requests to the second as JSON Lines. The second filters by duration and selects three fields.

```sh
./dist/clinq --output jsonl 'where(status == 503)' < sample/requests.json |
  ./dist/clinq --output jsonl 'where(durationMs >= 2 * 1000).select(id, client.city, durationMs)'
```

Expect **61 matches**. The first is request `50876` from Leeds, which took 2,583 ms.

## Check for slow successes across the full log

Even a successful response can leave someone waiting. Count responses with a 2xx status that took at least one second.

```sh
./dist/clinq --output jsonl \
  'where(status >= 200 && status < 300 && durationMs >= 1000)' \
  < sample/requests.json | wc -l
```

Expect **390**. This query scans all 100,000 records. The shell's `wc -l` counts the matches because JSONL writes one line per result.
