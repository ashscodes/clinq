// Command sample generates a reproducible dataset of synthetic HTTP requests
// for demonstrating and testing clinq queries.
//
// The generated records include successful requests, common HTTP errors and a
// simulated payment service incident.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"time"
)

// client represents the geographical location of a simulated caller.
type client struct {
	Country string `json:"country"`
	City    string `json:"city"`
}

// request represents a single HTTP request and its outcome, including the
// responding service, duration and any error.
type request struct {
	ID         int     `json:"id"`
	Time       string  `json:"time"`
	Region     string  `json:"region"`
	Service    string  `json:"service"`
	Method     string  `json:"method"`
	Path       string  `json:"path"`
	Status     int     `json:"status"`
	DurationMs int     `json:"durationMs"`
	Client     client  `json:"client"`
	Error      *string `json:"error"`
}

// clients contains the locations available to simulated callers.
var clients = []client{
	{"GB", "Manchester"},
	{"GB", "London"},
	{"FR", "Paris"},
	{"ES", "Madrid"},
	{"IE", "Dublin"},
	{"DE", "Berlin"},
	{"US", "Boston"},
	{"CA", "Toronto"},
	{"GB", "Leeds"},
}

// routes defines the service, HTTP method and path combinations used to
// generate requests.
var routes = []struct{ service, method, path string }{
	{"catalog", "GET", "/api/products"},
	{"catalog", "GET", "/api/search"},
	{"orders", "POST", "/api/checkout"},
	{"orders", "GET", "/api/orders"},
	{"accounts", "POST", "/api/login"},
	{"accounts", "GET", "/api/profile"},
	{"catalog", "GET", "/api/categories"},
}

// generate writes the requested number of synthetic HTTP requests to w as a
// JSON array in chronological order.
//
// A fixed random seed, starting timestamp and interval ensure that increasing
// the record count preserves all previously generated requests.
func generate(w io.Writer, count int) error {
	// Keep the generated data reproducible so that the example queries
	// consistently return the same results.
	rng := rand.New(rand.NewPCG(14783, 1))
	now := time.Date(2026, time.January, 15, 9, 0, 0, 0, time.UTC)

	// Simulate a ten-minute payment service incident starting at 14:05 UTC.
	incidentStart := now.Add(5*time.Hour + 5*time.Minute)
	incidentEnd := incidentStart.Add(10 * time.Minute)

	out := bufio.NewWriter(w)
	out.WriteByte('[')

	for i := range count {
		incident := !now.Before(incidentStart) && now.Before(incidentEnd)
		row, err := json.Marshal(nextRequest(rng, i+1, now, incident))
		if err != nil {
			return err
		}

		if i > 0 {
			out.WriteByte(',')
		}

		out.WriteByte('\n')

		_, err = out.Write(row)
		if err != nil {
			return err
		}

		// Space requests 360 milliseconds apart so that the default dataset
		// covers ten hours.
		now = now.Add(360 * time.Millisecond)
	}
	out.WriteString("\n]\n")
	return out.Flush()
}

// main validates the requested record count and generates the sample dataset in
// sample/requests.json.
func main() {
	count := flag.Int("count", 100_000, "number of HTTP requests to generate")
	flag.Parse()
	if *count < 0 || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: go run ./sample [-count N] (N must be non-negative)")
		os.Exit(2)
	}

	path := filepath.Join("sample", "requests.json")
	err := writeSample(path, *count)
	if err != nil {
		fmt.Fprintln(os.Stderr, "generate sample:", err)
		os.Exit(1)
	}
	fmt.Printf("Generated %d requests in %s\n", *count, path)
}

// nextRequest generates a synthetic HTTP request with a randomly selected
// route, client location and response.
//
// During the simulated incident, checkout requests in the eu-west region have
// an increased likelihood of returning a payment error.
func nextRequest(rng *rand.Rand, id int, now time.Time, incident bool) request {
	route := routes[rng.IntN(len(routes))]
	c := clients[rng.IntN(len(clients))]

	region := "eu-west"
	if c.Country == "US" || c.Country == "CA" {
		region = "us-east"
	} else if rng.IntN(3) == 0 {
		region = "eu-central"
	}

	r := request{
		Client:     c,
		DurationMs: 10 + rng.IntN(240),
		ID:         id,
		Method:     route.method,
		Path:       route.path,
		Region:     region,
		Service:    route.service,
		Status:     200,
		Time:       now.Format("2006-01-02T15:04:05.000Z"),
	}

	// The payment service is intermittently unavailable for ten minutes.
	roll := rng.IntN(1000)
	switch {
	case incident &&
		r.Path == "/api/checkout" &&
		region == "eu-west" &&
		rng.IntN(5) != 0:
		r.Status, r.Error = 503, new("payment_unavailable")
		r.DurationMs = 1200 + rng.IntN(1601)

	case roll < 3:
		r.Status, r.Error = 504, new("upstream_timeout")
		r.DurationMs = 3000 + rng.IntN(51)

	case roll < 10:
		r.Status, r.Error = 500, new("internal_error")

	case roll < 20:
		r.Status, r.Error = 429, new("rate_limited")

	case roll < 50 && r.Service == "accounts":
		r.Status, r.Error = 401, new("unauthorised")

	case roll < 50 && r.Method == "POST":
		r.Status, r.Error = 400, new("invalid_request")

	case roll < 50:
		r.Status, r.Error = 404, new("not_found")

	default:
		if r.Path == "/api/checkout" {
			r.Status = 201
		}

		if roll >= 996 {
			r.DurationMs += 1000
		}
	}
	return r
}

// writeSample generates the dataset in a temporary file and replaces the
// destination only after the complete JSON array has been written and the file
// has been closed successfully.
func writeSample(path string, count int) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".requests-*.tmp")
	if err != nil {
		return err
	}

	defer os.Remove(file.Name())

	err = generate(file, count)
	closeErr := file.Close()
	if err != nil {
		return err
	}

	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}
