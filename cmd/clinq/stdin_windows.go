//go:build windows

package main

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

func newInterruptibleStdin() (io.ReadCloser, bool, error) {
	stdinHandle := syscall.Handle(os.Stdin.Fd())
	fileType, err := syscall.GetFileType(stdinHandle)
	if err != nil {
		return nil, false, fmt.Errorf("inspect stdin: %w", err)
	}

	if fileType != syscall.FILE_TYPE_PIPE {
		return os.Stdin, false, nil
	}

	file, err := duplicateWindowsPipeHandle(stdinHandle, "stdin")
	if err != nil {
		return nil, false, err
	}
	return &interruptibleStream{File: file}, true, nil
}
