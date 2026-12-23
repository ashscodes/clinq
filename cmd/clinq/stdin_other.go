//go:build !unix

package main

import (
	"io"
	"os"
)

func newInterruptibleStdin() (io.ReadCloser, bool, error) {
	return os.Stdin, false, nil
}
