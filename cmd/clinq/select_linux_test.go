//go:build linux

package main

import "syscall"

func selectFDs(
	n int,
	readSet, writeSet *syscall.FdSet,
	timeout *syscall.Timeval) error {
	_, err := syscall.Select(n, readSet, writeSet, nil, timeout)
	return err
}
