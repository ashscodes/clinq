//go:build !unix && !windows

package main

import (
	"io"
	"os"
)

// newInterruptibleStdout returns standard output unchanged on platforms without
// dedicated support for interruptible writes.
//
// The caller does not own the returned stream. Cancellation may have to wait
// for a pending write to complete.
func newInterruptibleStdout() (io.WriteCloser, bool, error) {
	return os.Stdout, false, nil
}
