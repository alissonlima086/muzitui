//go:build unix

package player

import (
	"net"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// newIPCPair gives mpv a private connection through an inherited descriptor.
func newIPCPair() (net.Conn, *os.File, error) {
	syscall.ForkLock.RLock()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(fds[0])
		unix.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, nil, err
	}

	local := os.NewFile(uintptr(fds[0]), "mpv-ipc-local")
	defer local.Close()
	child := os.NewFile(uintptr(fds[1]), "mpv-ipc-child")
	conn, err := net.FileConn(local)
	if err != nil {
		_ = child.Close()
		return nil, nil, err
	}
	return conn, child, nil
}
