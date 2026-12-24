//go:build darwin

package main

import "syscall"

// selectFDs lets the shared pipe tests use the same call on macOS and Linux.
// On macOS, Select returns only an error.
func selectFDs(
	n int,
	readSet, writeSet *syscall.FdSet,
	timeout *syscall.Timeval) error {
	return syscall.Select(n, readSet, writeSet, nil, timeout)
}
