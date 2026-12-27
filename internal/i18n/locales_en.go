package i18n

var enMessages = Messages{
	// Sidebar Categories
	CatArtists:    "Artists",
	CatAlbums:     "Albums",
	CatTracks:     "All Tracks",
	CatSingles:    "Singles",
	CatPlaylists:  "Playlists",
	CatFavorites:  "Favorites",
	CatMostPlayed: "Most Played",
	CatQueue:      "Queue",

	// Header & Panels
	AppTitle:          "MuziTUI",
	LibraryHeader:     "── LIBRARY ──",
	StartingPlayer:    "Starting music player...",
	SearchResults:     "Search Results (%d)",
	TracksHeader:      "\n── Tracks (%d) ──────────────────────────",
	YearLabel:         "Year: %d",
	DurationLabel:     "Duration: %s",
	EmptyArtists:      "No artists in library. Press :rescan to index.",
	EmptyAlbums:       "No albums found.",
	EmptyTracks:       "No tracks found.",
	EmptyPlaylists:    "No playlists created.",
	EmptyMostPlayed:   "No tracks played yet.",
	EmptyFavTracks:    "No favorite tracks yet. Press f on a track to favorite it.",
	EmptyFavAlbums:    "No favorite albums yet. Press f on an album to favorite it.",
	EmptyFavArtists:   "No favorite artists yet. Press f on an artist to favorite it.",
	FavSectionTracks:  "Tracks",
	FavSectionAlbums:  "Albums",
	FavSectionArtists: "Artists",
	VariousArtists:    "Various Artists",

	// Entity Labels & Tags
	TagArtist:     "[ARTIST]",
	TagAlbum:      "[ALBUM]",
	TagTrack:      "[TRACK]",
	TagPlaylist:   "[PLAYLIST]",
	LabelArtist:   "Artist",
	LabelAlbum:    "Album",
	LabelTrack:    "Track",
	LabelPlaylist: "Playlist",

	// Card Box & Cover
	CardAlbumLabel:  "Album:",
	CardArtistLabel: "Artist:",
	CardInfoLabel:   "Info:",
	CardYearLabel:   "Year: %d",
	CardMetaText:    "Tracks: %d • Duration: %s",
	CardHintsFull:   "[Enter] Play album  [a] Add to queue  [F] Favorite  [h/q] Back",
	CardHintsShort:  "[Enter] Play  [a] Queue  [F] Fav  [h] Back",

	// Player Bar
	PlayingTag:      "▶ PLAYING",
	PausedTag:       "⏸ PAUSED",
	StoppedTag:      "■ STOPPED",
	NoTrackPlaying:  "No track playing",
	VolLabel:        "Vol: %d%%",
	VolMuted:        "Vol: MUTED (%d%%)",
	QueueCount:      "Queue: %d/%d",
	QueueEmpty:      "Queue: empty",
	RepeatTrack:     " | [Rep: Track]",
	RepeatAll:       " | [Rep: All]",
	ShuffleTag:      " | [Shuffle]",
	FooterShortcuts: "Shortcuts: [p] Play/Pause  [f] Favorite  [L] Loop  [s] Settings  [Ctrl+B] Sidebar  [?] Help",

	// Input Prompts
	SearchPrompt:     "/ Search: ",
	SearchHints:      "[Enter: pin | Esc: clear]",
	CommandPrompt:    ": Command: ",
	CommandHints:     "  [Tab: complete | ↑/↓: select | Enter: run | Esc: cancel]",
	CommandListTitle: "AVAILABLE COMMANDS",
	CmdDescQuit:      "Quit the application", CmdDescHelp: "Open keyboard shortcuts and help",
	CmdDescSettings: "Open application settings", CmdDescRescan: "Rescan the music library",
	CmdDescQueue: "Open the playback queue", CmdDescTop: "Show the most played tracks",
	CmdDescMute: "Mute or unmute audio", CmdDescClear: "Clear the playback queue",
	CmdDescRepeat: "Change repeat mode", CmdDescShuffle: "Toggle shuffle mode",
	CmdDescLB: "Show ListenBrainz command options", CmdDescLBStatus: "Show connection and submission diagnostics",
	CmdDescLBSync: "Synchronize pending scrobbles", CmdDescLBRetry: "Retry failed scrobbles",
	CmdDescLBUnlock: "Unlock ListenBrainz vault", CmdDescUnlock: "Unlock ListenBrainz vault",
	CmdDescOffset: "Set the lyrics timing offset in milliseconds", CmdDescLanguage: "Change the interface language",
	CmdDescPlaylist: "Create and manage playlists", CmdDescNotifications: "Open notification history",

	// Status & Notifications
	StatusReady:        "Ready",
	StatusScanning:     "Scanning library...",
	StatusScanCount:    "%d tracks",
	ManualScanStarted:  "Starting manual scan...",
	QueueCleared:       "Queue cleared",
	LoopTrackEnabled:   "Track loop enabled",
	LoopTrackDisabled:  "Track loop disabled",
	RepeatModeChanged:  "Repeat mode toggled",
	ShuffleModeChanged: "Shuffle mode toggled",
	AudioMuted:         "Audio muted",
	AudioUnmuted:       "Audio unmuted (%d%%)",
	NowPlaying:         "Playing: %s",
	PlayerError:        "Player error: %s",
	TrackUnavailable:   "Track unavailable (file not found): %s",
	TagUnavailable:     "[OFFLINE]",
	AddedToQueue:       "Added to queue: %s",
	AlbumAddedToQueue:  "Album '%s' added to queue",
	FavAdded:           "Added to favorites: %s",
	FavRemoved:         "Removed from favorites: %s",
	FavAlbumAdded:      "Album added to favorites: %s",
	FavAlbumRemoved:    "Album removed from favorites: %s",
	FavArtistAdded:     "Artist added to favorites: %s",
	FavArtistRemoved:   "Artist removed from favorites: %s",
	OffsetAdjusted:     "Lyrics offset adjusted to: %+.0fms",
	OffsetCurrent:      "Current lyrics offset: %+.0fms (usage: :offset <ms>)",
	LangAdjusted:       "Language set to: %s",
	LangCurrent:        "Current language: %s (usage: :lang [en|pt])",
	UnknownCommand:     "Unknown command: :%s (type :help)",
	ListenBrainzUsage:  "Usage: :listenbrainz [status | sync | retry | unlock]",
	ListenBrainzSync:   "Syncing ListenBrainz...",
	ListenBrainzRetry:  "Retrying %d failed scrobbles...",
	ListenBrainzNoFail: "No failed scrobbles to retry",
	PlaylistUsage:      "Usage: :playlist create <name> | add <name> | rename <name> | remove | delete",
	PlaylistCreated:    "Playlist created: %s", PlaylistRenamed: "Playlist renamed: %s", PlaylistDeleted: "Playlist deleted: %s",
	PlaylistTrackAdded: "Added '%s' to playlist '%s'", PlaylistTrackRemoved: "Removed '%s' from playlist '%s'",
	PlaylistNeedTrack: "Select a track first", PlaylistNeedOpen: "Open a playlist first", OperationError: "Error: %v",
	NotificationsTitle: "NOTIFICATIONS", NotificationsEmpty: "No notifications yet",
	TerminalTooSmall: "Terminal too small", TerminalSizeHint: "Resize to at least 50x12 • q quits • ? opens help",
	PlayerUnavailable: "Player unavailable: %v", PlayerUnavailableSimple: "Player unavailable", LBSecretUnavailable: "ListenBrainz unavailable: could not open token vault",
	LBVaultLocked:         "ListenBrainz locked — use :unlock or Settings",
	LBVaultOriginMismatch: "ListenBrainz paused: API URL differs from the origin authorized for the saved token",
	LBVaultUnlocked:       "ListenBrainz vault unlocked", LBVaultNotLocked: "ListenBrainz vault is not locked",
	LBCacheCleanupPending: "Warning: could not remove the previous key from the system keyring; remove it manually if needed",
	ScanCanceled:          "Scan canceled", ScanFailed: "Scan failed: %v",
	ScanComplete:            "Scan complete: %d files, %d new, %d updated, %d moved, %d skipped, %d errors",
	ListenBrainzUnavailable: "ListenBrainz unavailable",
	ListenBrainzStatus:      "ListenBrainz: %s | pending: %d", LBStateDisabled: "disabled", LBStateLocked: "locked", LBStateValidating: "validating",
	LBStateOnline: "online", LBStateOffline: "offline", LBStateInvalid: "invalid token",

	UnlockTitle: "UNLOCK LISTENBRAINZ VAULT", UnlockPrompt: "Enter your vault passphrase to enable scrobbling for this session.",
	UnlockHint: "Enter unlock • Esc continue without ListenBrainz", Unlocking: "Unlocking vault...",
	UnlockInvalidPass: "Incorrect passphrase. Try again or press Esc.", UnlockSkipped: "ListenBrainz paused — use :unlock whenever you want to unlock",
	UnlockPassLabel: "Passphrase:",

	SettingsTitle: "SETTINGS", SettingsHint: "↑/↓ navigate • Enter edit • Ctrl+S save • Esc back",
	SettingsPageLibrary: "Library", SettingsPageAdvanced: "Advanced", SettingsEncryptedLocal: "password-protected vault",
	SettingsVaultLocked:         "locked — :unlock or enter a new token",
	SettingsVaultOriginMismatch: "origin changed — re-enter token to authorize new origin", SettingsVaultMissing: "vault missing — enter token and passphrase",
	SettingsNotConfigured: "(not configured)", SettingsRemove: "(remove)", SettingsSave: " Save ", SettingsCancel: " Cancel ", SettingsDiscard: " Discard ",
	SettingsErrorPrefix: "Error: ", SettingsSaved: "Settings saved", SettingsSavedRestart: "Settings saved; restart to apply pending changes", SettingsTextRejected: "This field does not accept text",
	SettingsUnsaved: "● Unsaved changes", SettingsDiscardConfirm: "Unsaved changes — press Esc again to discard",
	SettingsNoDirectories: "(no directories configured)", SettingsDirectoryActions: "[a] Add   [d] Remove   [b] Browse",
	SettingsTestConnection: " Test connection ", SettingsTesting: "Testing connection...", SettingsTestSuccess: "Connected as %s", SettingsTestFailure: "Connection failed: %v",
	SettingsPendingRestart: "Will be applied after restart",
	SettingsBrowseHint:     "Directory browser • Enter open • s select current • Backspace parent • Esc cancel",
	SettingsBrowseEmpty:    "(no subdirectories)", SettingsBrowseError: "Could not open directory: %v",
	SettingsSelectDirectory: " Select this directory ",
	SettingsMusicDirs:       "Music directories", SettingsScanStartup: "Scan on startup", SettingsDefaultVolume: "Default volume",
	SettingsLanguage: "Language (pt/en)", SettingsLyricsOffset: "Lyrics offset (ms)", SettingsMPRIS: "MPRIS (restart)",
	SettingsLBEnabled: "ListenBrainz enabled", SettingsLBAPI: "ListenBrainz API", SettingsLBKeyringCache: "Use system keyring cache", SettingsLBToken: "ListenBrainz token",
	SettingsLBPassphrase: "Vault passphrase (min. 8 chars)", SettingsLBPassphraseConfirm: "Confirm vault passphrase",
	SettingsPassphraseHint: "(required when setting token)", SettingsPassphraseOptional: "(leave empty to keep current)",
	SettingsMPVPath: "mpv executable (restart)", SettingsDatabasePath: "Database path (restart)",
	SettingsErrRequiredDir: "Add at least one music directory", SettingsErrInvalidDir: "Invalid music directory: %s",
	SettingsErrVolume: "Invalid volume", SettingsErrVolumeRange: "Volume must be between 0 and 100",
	SettingsErrLyrics: "Invalid lyrics offset", SettingsErrLBURL: "Invalid ListenBrainz API URL",
	SettingsErrLBHTTPS: "The ListenBrainz API must use HTTPS", SettingsErrLBToken: "Enter a token to enable ListenBrainz",
	SettingsErrLBInvalid: "Invalid ListenBrainz token or service unavailable", SettingsErrLBOriginMismatch: "API origin differs from the authorized origin; re-enter the token to authorize the new origin",
	SettingsErrPassRequired: "Set a passphrase to protect the token vault",
	SettingsErrPassWeak:     "The vault passphrase must be at least 8 characters", SettingsErrPassMismatch: "Vault passphrases do not match",
	SettingsErrVaultLocked: "Unlock the vault (:unlock) before performing this action", SettingsErrInsecureVaultDir: "Vault directory has insecure permissions or an invalid path",
	SettingsErrEncrypt: "Could not encrypt the token locally",
	SettingsErrGeneric: "Could not save settings",

	// Meta Formatting
	ArtistMetaFormat: "(%d albums, %d tracks)",
	AlbumMetaFormat:  "%s (%d tracks)",
	PlaylistMeta:     "(%d tracks)",

	// Help Modal Window
	HelpTitle: "SHORTCUTS & COMMANDS",
	HelpModalText: `
   Navigation
   ──────────
   j / ↓            Move selection down
   k / ↑            Move selection up
   h / Esc / ←      Go back / focus sidebar
   l / Enter / →    Open selected item / play
   gg / G           Go to first / last list item
   Tab              Toggle focus between Sidebar and Main Content
   Ctrl+B           Hide or show Sidebar

   Playback & Controls
   ───────────────────
   p / Space        Play or pause playback
   f                Favorite / unfavorite selected item (track, album, artist)
   F                Favorite / unfavorite currently open album or artist
   L                Toggle loop for current track
   Ctrl+M           Mute or unmute audio
   a                Add selected track (or album) to queue
   n / N            Next / previous track
   → / ←            Fast-forward / rewind 5 seconds
   + / -            Increase / decrease volume (or scroll on player)

	   Modes & Commands
	   ────────────────
	   s                Open settings (:settings or :config)
	   /                Search library in real time
	   :                Enter command line mode (:q, :help, :rescan, :top, :mute, :clear,
	                     :settings, :repeat, :shuffle, :offset, :lang, :listenbrainz status)
   ?                Open or close this help window
   q                Go back or quit application
   Mouse            Click to select, double-click to play,
                    scroll to browse lists & volume, click progress bar to seek
`,
	HelpModalFooter: "[ Press ?, q or Enter to close ]",
}
