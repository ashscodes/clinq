//go:build !unix && !windows

package main

import (
	"io"
	"os"
)

func newInterruptibleStdout() (io.WriteCloser, bool, error) {
	return os.Stdout, false, nil
}
