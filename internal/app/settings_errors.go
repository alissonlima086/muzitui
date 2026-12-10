package app

import "fmt"

const (
	SettingsErrEmpty              = "empty"
	SettingsErrRequiredDir        = "required_music_dir"
	SettingsErrInvalidDir         = "invalid_music_dir"
	SettingsErrVolumeRange        = "volume_range"
	SettingsErrLBURL              = "listenbrainz_url"
	SettingsErrLBHTTPS            = "listenbrainz_https"
	SettingsErrLBToken            = "listenbrainz_token_required"
	SettingsErrLBInvalid          = "listenbrainz_token_invalid"
	SettingsErrLBOriginMismatch   = "listenbrainz_origin_mismatch"
	SettingsErrPassphraseRequired = "vault_passphrase_required"
	SettingsErrPassphraseWeak     = "vault_passphrase_weak"
	SettingsErrPassphraseMismatch = "vault_passphrase_mismatch"
	SettingsErrVaultLocked        = "vault_locked"
	SettingsErrVaultInvalidPass   = "vault_invalid_passphrase"
	SettingsErrInsecureVaultDir   = "vault_insecure_dir"
	SettingsErrEncrypt            = "token_encrypt"
	SettingsErrGeneric            = "generic"
)

// SettingsError carries a stable, language-neutral code across the app/TUI
// boundary. User-facing text belongs to the i18n catalog.
type SettingsError struct {
	Code   string
	Detail string
	Cause  error
}

func (e *SettingsError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Detail)
	}
	return e.Code
}

func (e *SettingsError) Unwrap() error { return e.Cause }

func settingsError(code, detail string, cause error) error {
	return &SettingsError{Code: code, Detail: detail, Cause: cause}
}
