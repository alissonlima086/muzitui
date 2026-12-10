//go:build linux

package secrets

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

const maxVaultFileSize = 1 << 20 // 1 MiB

func readSecureFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		if errors.Is(err, syscall.ELOOP) {
			return nil, ErrSymlink
		}
		return nil, fmt.Errorf("open secret vault: %w", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat secret vault: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("secret vault is not a regular file")
	}
	if info.Mode().Perm()&0077 != 0 {
		return nil, ErrInsecurePermissions
	}
	if info.Size() > maxVaultFileSize {
		return nil, errors.New("secret vault exceeds maximum size")
	}

	data, err := io.ReadAll(io.LimitReader(f, maxVaultFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("read secret vault: %w", err)
	}
	if len(data) > maxVaultFileSize {
		clear(data)
		return nil, errors.New("secret vault exceeds maximum size")
	}
	return data, nil
}

func validateExistingSecretDir(info os.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return ErrSymlink
	}
	if !info.IsDir() {
		return errors.New("secret directory path is not a directory")
	}
	if info.Mode().Perm()&0022 != 0 {
		return ErrInsecureDirectory
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		if int(st.Uid) != os.Geteuid() {
			return ErrInsecureDirectory
		}
	}
	return nil
}
