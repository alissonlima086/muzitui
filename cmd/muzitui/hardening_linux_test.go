//go:build linux

package main

import (
	"testing"

	"golang.org/x/sys/unix"
)

func TestHardenProcessDisablesDumpable(t *testing.T) {
	if err := hardenProcess(); err != nil {
		t.Fatalf("hardenProcess failed: %v", err)
	}
	dumpable, err := unix.PrctlRetInt(unix.PR_GET_DUMPABLE, 0, 0, 0, 0)
	if err != nil {
		t.Fatalf("PR_GET_DUMPABLE failed: %v", err)
	}
	if dumpable != 0 {
		t.Fatalf("expected PR_GET_DUMPABLE == 0, got %d", dumpable)
	}
}
