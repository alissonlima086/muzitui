//go:build !linux

package secrets

// NewDefaultDEKCache returns nil on platforms without Freedesktop Secret Service.
func NewDefaultDEKCache() DEKCache {
	return nil
}
