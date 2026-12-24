//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
)

// interruptibleStream wraps a private copy of a Windows pipe handle.
//
// A handle identifies an open operating system resource. Duplicating it allows
// the command to close its own copy to interrupt a pending read or write while
// leaving the original handle open.
type interruptibleStream struct {
	*os.File
	closeErr  error
	closeOnce sync.Once
}

// Close closes the duplicated pipe handle.
//
// It is safe to call Close multiple times or concurrently. Subsequent calls
// return the result of the first call.
func (s *interruptibleStream) Close() error {
	s.closeOnce.Do(func() {
		s.closeErr = s.File.Close()
	})
	return s.closeErr
}

// duplicateWindowsPipeHandle creates a duplicate of a Windows pipe handle with
// the same access rights as the original.
//
// The returned file owns the duplicated handle and must be closed by the
// caller. The original handle remains open.
func duplicateWindowsPipeHandle(handle syscall.Handle, stream string) (*os.File, error) {
	process, err := syscall.GetCurrentProcess()
	if err != nil {
		return nil, fmt.Errorf("get current process for %s: %w", stream, err)
	}

	var duplicate syscall.Handle

	// Give the duplicate the same access rights as the original. Prevent child
	// processes from inheriting it, as another open handle could keep the pipe
	// alive after the command closes it.
	err = syscall.DuplicateHandle(
		process,
		handle,
		process,
		&duplicate,
		0,
		false,
		syscall.DUPLICATE_SAME_ACCESS)

	if err != nil {
		return nil, fmt.Errorf("duplicate %s handle: %w", stream, err)
	}

	// Wrap the Windows handle in an os.File so the rest of the command can use
	// the standard Go reader and writer interfaces.
	file := os.NewFile(uintptr(duplicate), "clinq "+stream)
	if file == nil {
		// Release the duplicated handle if it cannot be wrapped in an os.File.
		closeErr := syscall.CloseHandle(duplicate)
		if closeErr != nil {
			closeErr = fmt.Errorf("close duplicated %s handle: %w", stream, closeErr)
		}

		return nil, errors.Join(
			fmt.Errorf("wrap duplicated %s handle", stream),
			closeErr)
	}
	return file, nil
}
