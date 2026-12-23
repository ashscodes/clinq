//go:build darwin

package main

import "syscall"

func selectFDs(
	n int,
	readSet, writeSet *syscall.FdSet,
	timeout *syscall.Timeval) error {
	return syscall.Select(n, readSet, writeSet, nil, timeout)
}
