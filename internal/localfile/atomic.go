package localfile

import (
	"os"
	"path/filepath"
)

// ReplacePrivate writes a private file and publishes it atomically in its directory.
func ReplacePrivate(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".music-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}
