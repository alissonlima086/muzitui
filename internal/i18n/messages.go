package i18n

import "fmt"

// Messages defines all user-facing strings in the music player interface.
type Messages struct {
	// Sidebar Categories
	CatArtists    string
	CatAlbums     string
	CatTracks     string
	CatSingles    string
	CatPlaylists  string
	CatFavorites  string
	CatMostPlayed string
	CatQueue      string

	// Header & Panels
	AppTitle          string
	LibraryHeader     string
	StartingPlayer    string
	SearchResults     string // "Search Results (%d)"
	TracksHeader      string // "── Tracks (%d) ──"
	YearLabel         string // "Year: %d"
	DurationLabel     string // "Duration: %s"
	EmptyArtists      string
	EmptyAlbums       string
	EmptyTracks       string
	EmptyPlaylists    string
	EmptyMostPlayed   string
	EmptyFavTracks    string
	EmptyFavAlbums    string
	EmptyFavArtists   string
	FavSectionTracks  string // "Tracks"
	FavSectionAlbums  string // "Albums"
	FavSectionArtists string // "Artists"
	VariousArtists    string // "Various Artists"

	// Entity Labels & Tags
	TagArtist     string // "[ARTIST]"
	TagAlbum      string // "[ALBUM]"
	TagTrack      string // "[TRACK]"
	TagPlaylist   string // "[PLAYLIST]"
	LabelArtist   string // "Artist"
	LabelAlbum    string // "Album"
	LabelTrack    string // "Track"
	LabelPlaylist string // "Playlist"

	// Card Box & Cover
	CardAlbumLabel  string // "Album:"
	CardArtistLabel string // "Artist:"
	CardInfoLabel   string // "Info:"
	CardYearLabel   string // "Year: %d"
	CardMetaText    string // "Tracks: %d • Duration: %s"
	CardHintsFull   string // "[Enter] Play album  [a] Add to queue  [h/q] Back"
	CardHintsShort  string // "[Enter] Play  [a] Queue  [h] Back"

	// Player Bar
	PlayingTag      string // "▶ PLAYING"
	PausedTag       string // "⏸ PAUSED"
	StoppedTag      string // "■ STOPPED"
	NoTrackPlaying  string // "No track playing"
	VolLabel        string // "Vol: %d%%"
	VolMuted        string // "Vol: MUTED (%d%%)"
	QueueCount      string // "Queue: %d/%d"
	QueueEmpty      string // "Queue: empty"
	RepeatTrack     string // "[Rep: Track]"
	RepeatAll       string // "[Rep: All]"
	ShuffleTag      string // "[Shuffle]"
	FooterShortcuts string // "Shortcuts: [p] Play/Pause  [f] Favorite  [L] Loop  [Ctrl+B] Sidebar  [?] Help"

	// Input Prompts
	SearchPrompt         string // "/ Search: "
	SearchHints          string // "[Enter: pin | Esc: clear]"
	CommandPrompt        string // ": Command: "
	CommandHints         string // "  [Enter: run | Esc: cancel | :help for help]"
	CommandListTitle     string
	CmdDescQuit          string
	CmdDescHelp          string
	CmdDescSettings      string
	CmdDescRescan        string
	CmdDescQueue         string
	CmdDescTop           string
	CmdDescMute          string
	CmdDescClear         string
	CmdDescRepeat        string
	CmdDescShuffle       string
	CmdDescLB            string
	CmdDescLBStatus      string
	CmdDescLBSync        string
	CmdDescLBRetry       string
	CmdDescLBUnlock      string
	CmdDescUnlock        string
	CmdDescOffset        string
	CmdDescLanguage      string
	CmdDescPlaylist      string
	CmdDescNotifications string

	// Status & Notifications
	StatusReady             string // "Ready"
	StatusScanning          string // "Scanning library..."
	StatusScanCount         string // "%d tracks"
	ManualScanStarted       string // "Starting manual scan..."
	QueueCleared            string // "Queue cleared"
	LoopTrackEnabled        string // "Track loop enabled"
	LoopTrackDisabled       string // "Track loop disabled"
	RepeatModeChanged       string // "Repeat mode toggled"
	ShuffleModeChanged      string // "Shuffle mode toggled"
	AudioMuted              string // "Audio muted"
	AudioUnmuted            string // "Audio unmuted (%d%%)"
	NowPlaying              string // "Playing: %s"
	PlayerError             string // "Player error: %s"
	TrackUnavailable        string // "Track unavailable (file not found): %s"
	TagUnavailable          string // "[OFFLINE]"
	AddedToQueue            string // "Added to queue: %s"
	AlbumAddedToQueue       string // "Album '%s' added to queue"
	FavAdded                string // "Added to favorites: %s"
	FavRemoved              string // "Removed from favorites: %s"
	FavAlbumAdded           string // "Album added to favorites: %s"
	FavAlbumRemoved         string // "Album removed from favorites: %s"
	FavArtistAdded          string // "Artist added to favorites: %s"
	FavArtistRemoved        string // "Artist removed from favorites: %s"
	OffsetAdjusted          string // "Lyrics offset adjusted to: %+.0fms"
	OffsetCurrent           string // "Current lyrics offset: %+.0fms (usage: :offset <ms>)"
	LangAdjusted            string // "Language set to: %s"
	LangCurrent             string // "Current language: %s (usage: :lang [en|pt])"
	UnknownCommand          string // "Unknown command: :%s (type :help)"
	ListenBrainzUsage       string // "Usage: :listenbrainz [status | sync | retry]"
	ListenBrainzSync        string // "Syncing ListenBrainz..."
	ListenBrainzRetry       string // "Retrying %d failed scrobbles..."
	ListenBrainzNoFail      string // "No failed scrobbles to retry"
	PlaylistUsage           string
	PlaylistCreated         string
	PlaylistRenamed         string
	PlaylistDeleted         string
	PlaylistTrackAdded      string
	PlaylistTrackRemoved    string
	PlaylistNeedTrack       string
	PlaylistNeedOpen        string
	OperationError          string
	NotificationsTitle      string
	NotificationsEmpty      string
	TerminalTooSmall        string
	TerminalSizeHint        string
	PlayerUnavailable       string
	PlayerUnavailableSimple string
	LBSecretUnavailable     string
	LBVaultLocked           string
	LBVaultOriginMismatch   string
	LBVaultUnlocked         string
	LBVaultNotLocked        string
	LBCacheCleanupPending   string
	ScanCanceled            string
	ScanFailed              string
	ScanComplete            string
	ListenBrainzUnavailable string
	ListenBrainzStatus      string
	LBStateDisabled         string
	LBStateLocked           string
	LBStateValidating       string
	LBStateOnline           string
	LBStateOffline          string
	LBStateInvalid          string

	// Unlock Vault Modal
	UnlockTitle       string
	UnlockPrompt      string
	UnlockHint        string
	Unlocking         string
	UnlockInvalidPass string
	UnlockSkipped     string
	UnlockPassLabel   string

	// Settings
	SettingsTitle               string
	SettingsHint                string
	SettingsPageLibrary         string
	SettingsPageAdvanced        string
	SettingsEncryptedLocal      string
	SettingsVaultLocked         string
	SettingsVaultOriginMismatch string
	SettingsVaultMissing        string
	SettingsNotConfigured       string
	SettingsRemove              string
	SettingsSave                string
	SettingsCancel              string
	SettingsDiscard             string
	SettingsErrorPrefix         string
	SettingsSaved               string
	SettingsSavedRestart        string
	SettingsUnsaved             string
	SettingsDiscardConfirm      string
	SettingsNoDirectories       string
	SettingsDirectoryActions    string
	SettingsTestConnection      string
	SettingsTesting             string
	SettingsTestSuccess         string
	SettingsTestFailure         string
	SettingsPendingRestart      string
	SettingsBrowseHint          string
	SettingsBrowseEmpty         string
	SettingsBrowseError         string
	SettingsSelectDirectory     string
	SettingsTextRejected        string
	SettingsMusicDirs           string
	SettingsScanStartup         string
	SettingsDefaultVolume       string
	SettingsLanguage            string
	SettingsLyricsOffset        string
	SettingsMPRIS               string
	SettingsLBEnabled           string
	SettingsLBAPI               string
	SettingsLBKeyringCache      string
	SettingsLBToken             string
	SettingsLBPassphrase        string
	SettingsLBPassphraseConfirm string
	SettingsPassphraseHint      string
	SettingsPassphraseOptional  string
	SettingsMPVPath             string
	SettingsDatabasePath        string
	SettingsErrRequiredDir      string
	SettingsErrInvalidDir       string
	SettingsErrVolume           string
	SettingsErrVolumeRange      string
	SettingsErrLyrics           string
	SettingsErrLBURL            string
	SettingsErrLBHTTPS          string
	SettingsErrLBToken          string
	SettingsErrLBInvalid        string
	SettingsErrLBOriginMismatch string
	SettingsErrPassRequired     string
	SettingsErrPassWeak         string
	SettingsErrPassMismatch     string
	SettingsErrVaultLocked      string
	SettingsErrInsecureVaultDir string
	SettingsErrEncrypt          string
	SettingsErrGeneric          string

	// Meta Formatting
	ArtistMetaFormat string // "(%d albums, %d tracks)"
	AlbumMetaFormat  string // "%s (%d tracks)"
	PlaylistMeta     string // "(%d tracks)"

	// Help Modal Window
	HelpTitle       string
	HelpModalText   string
	HelpModalFooter string
}

// FormatArtistMeta formats artist statistics.
func (m *Messages) FormatArtistMeta(albums, tracks int) string {
	return fmt.Sprintf(m.ArtistMetaFormat, albums, tracks)
}

// FormatAlbumMeta formats album metadata.
func (m *Messages) FormatAlbumMeta(artist string, tracks int) string {
	return fmt.Sprintf(m.AlbumMetaFormat, artist, tracks)
}

// FormatPlaylistMeta formats playlist track count.
func (m *Messages) FormatPlaylistMeta(tracks int) string {
	return fmt.Sprintf(m.PlaylistMeta, tracks)
}
