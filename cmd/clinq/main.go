package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"
)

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

func main() {
	sig, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	exitCode := runWithInputFactory(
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

	stop()
	os.Exit(exitCode)
}
