// Command clinq executes LINQ-inspired queries against JSON and JSON Lines data
// read from standard input.
//
// Results are written to standard output in the selected format. Help text and
// error messages are written to standard error.
//
// For example, the following command selects the names of adult users.
//
//	clinq 'where(age >= 18).select(name)' < users.json
package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"
)

// usage contains the command-line help text displayed when help is requested or
// invalid arguments are supplied.
const usage = `clinq - streaming queries for JSON data

Usage:
  clinq [OPTIONS] QUERY
  clinq QUERY [OPTIONS]
  clinq -- QUERY

Description:
  Read JSON or JSON Lines from standard input, execute QUERY, and write
  the resulting records to standard output. Input format is detected
  automatically. Output defaults to JSON and can be selected independently
  with --output. Quote QUERY so the shell passes it as one argument.

Options:
  --output FORMAT   Set the output format: json (default) or jsonl.
  -h, --help        Show this help and exit.

Examples:
  cat users.jsonl | clinq 'where(active).select(name)'
  cat users.json | clinq --output jsonl 'where(age >= 18).select(name)'
`

// main configures signal handling, runs the command and exits with the
// resulting status code.
func main() {
	sig, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	exitCode := runWithStreamFactories(
		sig,
		os.Args[1:],
		os.Stdin,
		func() (io.ReadCloser, bool, error) {
			return newInterruptibleStdin()
		},
		func() (io.WriteCloser, bool, error) {
			return newInterruptibleStdout()
		},
		os.Stdout,
		os.Stderr)

	// Stop receiving signals before exiting because os.Exit does not run
	// deferred functions.
	stop()
	os.Exit(exitCode)
}
