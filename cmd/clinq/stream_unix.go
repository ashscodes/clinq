//go:build unix

package main

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
)

// interruptibleStream wraps a duplicated file descriptor so that pending I/O
// can be interrupted.
//
// It retains the original blocking mode so that any changes made during setup
// can be reversed when the stream is closed.
type interruptibleStream struct {
	*os.File
	closeErr            error
	closeOnce           sync.Once
	name                string
	originalFD          int
	originalNonblocking bool
	restoreMode         bool
}

// Close closes the duplicated descriptor and restores the original blocking
// mode if it was changed.
//
// It is safe to call Close multiple times or concurrently. Subsequent calls
// return the result of the first call.
func (s *interruptibleStream) Close() error {
	s.closeOnce.Do(func() {
		s.closeErr = errors.Join(
			s.File.Close(),
			restoreBlockingMode(
				s.originalFD,
				s.name,
				s.originalNonblocking,
				s.restoreMode))
	})
	return s.closeErr
}

// duplicateUnixStream duplicates a standard stream and enables
// non-blocking I/O where necessary.
//
// The caller owns the returned stream and must close it to release
// the duplicated descriptor and restore the original blocking mode.
func duplicateUnixStream(originalFD int, name string) (*interruptibleStream, error) {
	var stat syscall.Stat_t
	err := syscall.Fstat(originalFD, &stat)
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", name, err)
	}

	// Duplicate the descriptor so that the command can close its own copy
	// without closing the original standard stream.
	fd, err := syscall.Dup(originalFD)
	if err != nil {
		return nil, fmt.Errorf("duplicate %s: %w", name, err)
	}

	// Enable non-blocking I/O for stream types that may need to be interrupted
	// while waiting for data or available buffer space.
	kind := stat.Mode & syscall.S_IFMT
	needsNonblocking := kind == syscall.S_IFIFO ||
		kind == syscall.S_IFSOCK ||
		kind == syscall.S_IFCHR

	originalNonblocking := false
	restoreMode := false

	// Release the duplicated descriptor and restore any mode changes if
	// preparation fails before ownership passes to the caller.
	cleanupFD := func() error {
		closeErr := syscall.Close(fd)
		if closeErr != nil {
			closeErr = fmt.Errorf("close duplicated %s: %w", name, closeErr)
		}

		return errors.Join(
			closeErr,
			restoreBlockingMode(originalFD, name, originalNonblocking, restoreMode))
	}

	// Duplicated descriptors share file status flags with the original.
	// Preserve the existing blocking mode so that it can be restored.
	if needsNonblocking {
		flags, _, errno := syscall.Syscall(
			syscall.SYS_FCNTL,
			uintptr(originalFD),
			uintptr(syscall.F_GETFL),
			0)

		if errno != 0 {
			return nil, errors.Join(
				fmt.Errorf("get %s flags: %w", name, errno),
				cleanupFD())
		}

		originalNonblocking = flags&uintptr(syscall.O_NONBLOCK) != 0
		if !originalNonblocking {
			restoreMode = true
			err := syscall.SetNonblock(fd, true)
			if err != nil {
				return nil, errors.Join(
					fmt.Errorf("make duplicated %s nonblocking: %w", name, err),
					cleanupFD())
			}
		}
	}

	// Configure non-blocking mode before wrapping the descriptor so that Go can
	// register supported streams with its I/O poller.
	file := os.NewFile(uintptr(fd), "clinq "+name)
	if file == nil {
		return nil, errors.Join(fmt.Errorf("wrap duplicated %s", name), cleanupFD())
	}

	return &interruptibleStream{
		File:                file,
		name:                name,
		originalFD:          originalFD,
		originalNonblocking: originalNonblocking,
		restoreMode:         restoreMode,
	}, nil
}

// restoreBlockingMode restores the original blocking mode of a file
// descriptor if it was changed during preparation.
func restoreBlockingMode(
	fd int,
	name string,
	nonblocking bool,
	restore bool) error {
	if !restore {
		return nil
	}

	err := syscall.SetNonblock(fd, nonblocking)
	if err != nil {
		return fmt.Errorf("restore %s mode: %w", name, err)
	}
	return nil
}
