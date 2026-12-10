//go:build !unix

package localfile

import "os"

func openReadOnly(path string) (*os.File, error) {
	return os.Open(path)
}
