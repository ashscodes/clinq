//go:build !unix && !windows

package main

import (
	"io"
	"os"
)

// newInterruptibleStdin returns standard input unchanged on platforms without
// dedicated support for interruptible reads.
//
// The caller does not own the returned stream. Cancellation may have to wait
// for a pending read to complete.
func newInterruptibleStdin() (io.ReadCloser, bool, error) {
	return os.Stdin, false, nil
}
