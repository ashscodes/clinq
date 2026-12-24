// Package json connects clinq queries to JSON arrays and JSON Lines (JSONL).
// Use [NewSource] and [NewOutput] independently. For example, a query can
// read a JSON array and write one matching object per line.
package json

import (
	"io"

	"github.com/ashscodes/clinq"

	clinqjson "github.com/ashscodes/clinq/internal/adapter/json"
)

// InputFormat specifies how input records are encoded.
type InputFormat uint8

const (
	// Auto detects JSON array or JSON Lines input.
	Auto InputFormat = iota

	// Array reads records from a JSON array.
	Array

	// Lines reads one JSON object per non-blank line.
	Lines
)

// OutputFormat specifies how results are encoded.
type OutputFormat uint8

const (
	// JSON writes record results as a JSON array.
	JSON OutputFormat = iota

	// JSONL writes record results as JSON Lines.
	JSONL
)

// NewSource creates a JSON source without reading from r.
//
// The reader and input format are checked when Read is called. With [Auto],
// empty input or input containing only whitespace produces no records.
//
// A query can finish before all input has been checked. For example, take(0)
// can succeed even when the input format is invalid.
//
// The caller is responsible for closing r and interrupting any blocked reads
// when the context is cancelled.
func NewSource(r io.Reader, format InputFormat) clinq.Source {
	var internalFormat clinqjson.InputFormat

	switch format {
	case Auto:
		internalFormat = clinqjson.Auto

	case Array:
		internalFormat = clinqjson.Array

	case Lines:
		internalFormat = clinqjson.Lines

	default:
		internalFormat = clinqjson.InputFormat(255)
	}
	return clinqjson.NewSource(r, internalFormat)
}

// NewOutput creates a JSON output without writing to w.
//
// Begin checks the format and writer before the source starts. For a record
// stream, [JSON] writes an array and [JSONL] writes one object per line.
// Both formats write a single JSON value followed by a newline for queries
// such as count() or first(). A failed query can leave partial output.
//
// The caller owns w and must arrange to interrupt blocking writes on cancellation.
func NewOutput(w io.Writer, format OutputFormat) clinq.Output {
	var internalFormat clinqjson.OutputFormat

	switch format {
	case JSON:
		internalFormat = clinqjson.JSON

	case JSONL:
		internalFormat = clinqjson.JSONL

	default:
		internalFormat = clinqjson.OutputFormat(255)
	}

	return clinqjson.NewOutput(w, internalFormat)
}
