//go:build unix

package main

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
)

// interruptibleStream wraps a private copy of a Unix file descriptor.
//
// A file descriptor is an integer used by the operating system to identify an
// open file, pipe or other stream.
//
// The command can close its copy to interrupt a pending operation without
// closing the original standard stream.
//
// The original blocking mode is recorded so that any changes made during
// preparation can be reversed when the stream is closed.
type interruptibleStream struct {
	*os.File
	closeErr            error     // Result of the first close operation.
	closeOnce           sync.Once // Ensures cleanup runs only once.
	name                string    // Stream name used in error messages.
	originalFD          int       // Descriptor belonging to the original stream.
	originalNonblocking bool      // Blocking mode before preparation.
	restoreMode         bool      // Whether preparation changed that mode.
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

// duplicateUnixStream creates a private copy of a standard stream and enables
// non-blocking I/O where necessary.
//
// Non-blocking mode allows Go to wait for supported streams to become ready
// while still allowing a close operation to interrupt that wait.
//
// The caller owns the returned stream and must close it to release the
// duplicate and restore the original blocking mode.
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

	// Pipes, sockets and character devices can block while waiting for input or
	// available output space. These include common shell pipelines and
	// terminals.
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

	// Although the descriptors can be closed independently, they share the same
	// file status flags. Changing the blocking mode of our copy also changes
	// the original stream.
	//
	// Remember its previous mode so that other users of the stream are
	// unaffected once the command finishes.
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

	// Set non-blocking mode before creating the os.File. This allows Go's I/O
	// poller to manage the wait for data or available space on supported
	// streams and interrupt that wait when the file closes.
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
