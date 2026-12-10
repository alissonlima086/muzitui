//go:build linux

package main

import "golang.org/x/sys/unix"

// hardenProcess disables core dumps and prevents non-root ptrace attachment so
// decrypted credentials in process memory cannot be dumped or inspected easily.
func hardenProcess() error {
	return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
}
