//go:build linux

package main

import "syscall"

// selectFDs discards the count returned on Linux. The shared pipe tests
// check which descriptors are ready by reading the updated sets.
func selectFDs(
	n int,
	readSet, writeSet *syscall.FdSet,
	timeout *syscall.Timeval) error {
	_, err := syscall.Select(n, readSet, writeSet, nil, timeout)
	return err
}
