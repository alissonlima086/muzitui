//go:build !unix

package player

import (
	"errors"
	"net"
	"os"
)

func newIPCPair() (net.Conn, *os.File, error) {
	return nil, nil, errors.New("mpv IPC requires Unix file descriptors")
}
