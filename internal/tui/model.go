package tui

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"charm.land/bubbletea/v2"

	"music/internal/app"
	"music/internal/i18n"
	"music/internal/library"
	"music/internal/lyrics"
	"music/internal/player"
)

type LibraryCategory int

const (
	CategoryArtists LibraryCategory = iota
	CategoryAlbums
	CategoryTracks
	CategorySingles
	CategoryPlaylists
	CategoryFavorites
	CategoryMostPlayed
	CategoryQueue
)

type favoritesSection int

const (
	favoritesSectionMenu favoritesSection = iota
	favoritesSectionTracks
	favoritesSectionAlbums
	favoritesSectionArtists
)

type contentListKind int

const (
	contentListNone contentListKind = iota
	contentListSearch
	contentListArtists
	contentListAlbums
	contentListTracks
	contentListPlaylists
	contentListFavoritesMenu
)

// CategoryNames returns localized category display names for the current locale.
func CategoryNames() []string {
	return i18n.CategoryNames()
}

const (
	PanelSidebar = 0
	PanelContent = 1
)

// Messages
type (
	TickMsg time.Time

	DataLoadedMsg struct {
		Category  LibraryCategory
		Artists   []library.Artist
		Albums    []library.Album
		Tracks    []library.Track
		Playlists []library.Playlist
		Err       error
	}

	SearchResultsMsg struct {
		Query      string
		Generation uint64
		Results    []library.SearchResult
		Err        error
		Canceled   bool
	}
)

type notification struct {
	Message string
	At      time.Time
}

type contentPosition struct {
	contentIndex  int
	contentOffset int
}

// Model represents the Bubble Tea v2 TUI state.
type Model struct {
	app            *app.App
	coverManager   *CoverManager
	width          int
	height         int
	activePanel    int // PanelSidebar or PanelContent
	sidebarVisible bool

	// Sidebar
	sidebarIndex     int
	activeCategory   LibraryCategory
	favoritesSection favoritesSection

	// Content lists
	artists       []library.Artist
	albums        []library.Album
	tracks        []library.Track
	playlists     []library.Playlist
	searchResults []library.SearchResult

	// Navigation Drill-Down State
	selectedArtist   *library.Artist
	selectedAlbum    *library.Album
	selectedPlaylist *library.Playlist
	contentPosition
	savedFavoritesMenuPosition contentPosition
	savedArtistPosition        contentPosition
	savedAlbumPosition         contentPosition
	savedPlaylistPosition      contentPosition

	// Player status
	playerStatus           player.Status
	lyricsManager          *lyrics.Manager
	currentLyrics          *lyrics.Lyrics
	currentLyricsTrackPath string
	lyricsLeadOffset       float64
	i18n                   *i18n.Messages

	// UI Overlays / Modes
	showHelp              bool
	showSettings          bool
	showUnlock            bool
	showNotifications     bool
	settings              *settingsState
	unlock                *unlockState
	searchMode            bool
	searchQuery           string
	searchRestorePosition contentPosition
	searchRestorePanel    int
	searchGeneration      *atomic.Uint64
	commandMode           bool
	commandBuffer         string
	commandSuggestion     int
	statusMsg             string
	statusExpiry          time.Time
	scanCompletionMsg     string
	notifications         []notification

	// Vim key state
	pendingKey         string
	lastTick           time.Time
	lastScanGeneration uint64

	// Mouse state
	mouseState MouseState

	// Favorites
	favoriteMap       map[string]bool
	favoriteAlbumMap  map[string]bool
	favoriteArtistMap map[string]bool
}

// New creates a new Model.
func New(application *app.App) Model {
	favs, _ := application.Storage.GetFavoriteIDs()
	if favs == nil {
		favs = make(map[string]bool)
	}
	favAlbums, _ := application.Storage.GetFavoriteAlbumIDs()
	if favAlbums == nil {
		favAlbums = make(map[string]bool)
	}
	favArtists, _ := application.Storage.GetFavoriteArtistIDs()
	if favArtists == nil {
		favArtists = make(map[string]bool)
	}

	leadSec := 0.30
	if offsetMs := application.LyricsOffsetMs(); offsetMs != 0 {
		leadSec = float64(offsetMs) / 1000.0
	}

	msgBundle := i18n.T()
	if application != nil {
		msgBundle = application.Messages()
	}

	initialStatus := application.GetStatusMsg()
	initialExpiry := time.Time{}
	initialScanCompletion := ""
	if scanResult := application.GetLastScanResult(); scanResult != nil {
		expectedCompletion := fmt.Sprintf(msgBundle.ScanComplete,
			scanResult.TotalFilesScanned, scanResult.NewTracksAdded, scanResult.TracksUpdated,
			scanResult.TracksMoved, scanResult.TracksSkipped, scanResult.ErrorsCount)
		if initialStatus == expectedCompletion {
			initialScanCompletion = initialStatus
			initialExpiry = time.Now().Add(10 * time.Second)
		}
	}

	needsUnlock := application != nil && application.NeedsVaultUnlock()
	var initialUnlock *unlockState
	if needsUnlock {
		initialUnlock = &unlockState{}
	}

	return Model{
		app:                application,
		coverManager:       NewCoverManager(application.CoverCacheDir()),
		lyricsManager:      lyrics.NewManager(),
		activePanel:        PanelSidebar,
		sidebarVisible:     true,
		sidebarIndex:       0,
		activeCategory:     CategoryArtists,
		showUnlock:         needsUnlock,
		unlock:             initialUnlock,
		searchGeneration:   &atomic.Uint64{},
		lastScanGeneration: application.GetScanGeneration(),
		statusMsg:          initialStatus,
		statusExpiry:       initialExpiry,
		scanCompletionMsg:  initialScanCompletion,
		notifications:      []notification{{Message: initialStatus, At: time.Now()}},
		lastTick:           time.Now(),
		favoriteMap:        favs,
		favoriteAlbumMap:   favAlbums,
		favoriteArtistMap:  favArtists,
		lyricsLeadOffset:   leadSec,
		i18n:               msgBundle,
	}
}

func (m *Model) notify(message string) {
	message = strings.TrimSpace(message)
	if message == "" {
		return
	}
	m.statusMsg = message
	m.statusExpiry = time.Now().Add(10 * time.Second)
	if len(m.notifications) > 0 && m.notifications[len(m.notifications)-1].Message == message {
		return
	}
	m.notifications = append(m.notifications, notification{Message: message, At: time.Now()})
	if len(m.notifications) > 50 {
		m.notifications = append([]notification(nil), m.notifications[len(m.notifications)-50:]...)
	}
}

func (m Model) currentContentListKind() contentListKind {
	if m.selectedAlbum != nil {
		return contentListTracks
	}
	if len(m.searchResults) > 0 {
		return contentListSearch
	}
	switch m.activeCategory {
	case CategoryArtists:
		if m.selectedArtist == nil {
			return contentListArtists
		}
		return contentListAlbums
	case CategoryAlbums, CategorySingles:
		return contentListAlbums
	case CategoryTracks, CategoryMostPlayed, CategoryQueue:
		return contentListTracks
	case CategoryPlaylists:
		if m.selectedPlaylist == nil {
			return contentListPlaylists
		}
		return contentListTracks
	case CategoryFavorites:
		if m.selectedArtist != nil {
			return contentListAlbums
		}
		switch m.favoritesSection {
		case favoritesSectionTracks:
			return contentListTracks
		case favoritesSectionAlbums:
			return contentListAlbums
		case favoritesSectionArtists:
			return contentListArtists
		default:
			return contentListFavoritesMenu
		}
	}
	return contentListNone
}

func (m Model) selectedTrackForAction() *library.Track {
	switch m.currentContentListKind() {
	case contentListSearch:
		if m.contentIndex >= 0 && m.contentIndex < len(m.searchResults) {
			return m.searchResults[m.contentIndex].Track
		}
		return nil
	case contentListTracks:
		if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
			track := m.tracks[m.contentIndex]
			return &track
		}
		return nil
	}
	return nil
}

func (m *Model) resetSearchState() {
	if m.searchGeneration != nil {
		m.searchGeneration.Add(1)
	}
	m.searchMode = false
	m.searchQuery = ""
	m.searchResults = nil
	m.searchRestorePosition = contentPosition{}
	m.searchRestorePanel = PanelSidebar
}

func (m *Model) switchCategory(cat LibraryCategory) tea.Cmd {
	m.resetSearchState()
	if m.activeCategory != cat {
		m.artists = nil
		m.albums = nil
		m.tracks = nil
		m.playlists = nil
	} else if cat == CategoryFavorites && (m.selectedArtist != nil || m.selectedAlbum != nil) {
		m.artists = nil
		m.albums = nil
		m.tracks = nil
	}
	m.activeCategory = cat
	m.sidebarIndex = int(cat)
	m.favoritesSection = favoritesSectionMenu
	m.selectedArtist = nil
	m.selectedAlbum = nil
	m.selectedPlaylist = nil
	m.savedFavoritesMenuPosition = contentPosition{}
	m.savedArtistPosition = contentPosition{}
	m.savedAlbumPosition = contentPosition{}
	m.savedPlaylistPosition = contentPosition{}
	m.contentPosition = contentPosition{}
	m.activePanel = PanelContent
	return tea.Batch(m.loadCategoryDataCmd(), m.coverManager.ClearCmd())
}

func (m *Model) clampContentSelection() {
	count := m.getContentItemCount()
	if count == 0 {
		m.contentPosition = contentPosition{}
		return
	}
	if m.contentIndex >= count {
		m.contentIndex = count - 1
	}
	if m.contentIndex < 0 {
		m.contentIndex = 0
	}
	rows := m.currentContentListHeight(m.mainHeightWithoutInput(), m.getAlbumCardHeight())
	m.contentOffset, _ = m.contentWindow(count, rows)
}

func (m Model) shortcut(action, key string) bool {
	if m.app != nil {
		if configured := m.app.Shortcut(action); configured != "" {
			return key == configured
		}
	}
	return false
}

// Init starts initial timers and data fetching.
func (m Model) Init() tea.Cmd {
	return tea.Batch(
		m.loadCategoryDataCmd(),
		m.tickCmd(),
	)
}

func (m Model) tickCmd() tea.Cmd {
	interval := 250 * time.Millisecond
	if m.playerStatus.State == player.StatePlaying {
		interval = 50 * time.Millisecond
	}
	return tea.Tick(interval, func(t time.Time) tea.Msg {
		return TickMsg(t)
	})
}

func (m Model) loadCategoryDataCmd() tea.Cmd {
	cat := m.activeCategory
	return func() tea.Msg {
		switch cat {
		case CategoryArtists:
			artists, err := m.app.Storage.GetArtists()
			return DataLoadedMsg{Category: cat, Artists: artists, Err: err}
		case CategoryAlbums:
			albums, err := m.app.Storage.GetAlbums()
			return DataLoadedMsg{Category: cat, Albums: albums, Err: err}
		case CategoryTracks:
			tracks, err := m.app.Storage.GetTracks()
			return DataLoadedMsg{Category: cat, Tracks: tracks, Err: err}
		case CategorySingles:
			singles, err := m.app.Storage.GetSingles()
			return DataLoadedMsg{Category: cat, Albums: singles, Err: err}
		case CategoryPlaylists:
			pls, err := m.app.Storage.GetPlaylists()
			return DataLoadedMsg{Category: cat, Playlists: pls, Err: err}
		case CategoryFavorites:
			favTracks, err := m.app.Storage.GetFavorites()
			if err != nil {
				return DataLoadedMsg{Category: cat, Err: err}
			}
			favAlbums, err := m.app.Storage.GetFavoriteAlbums()
			if err != nil {
				return DataLoadedMsg{Category: cat, Err: err}
			}
			favArtists, err := m.app.Storage.GetFavoriteArtists()
			return DataLoadedMsg{Category: cat, Tracks: favTracks, Albums: favAlbums, Artists: favArtists, Err: err}
		case CategoryMostPlayed:
			mostPlayed, err := m.app.Storage.GetMostPlayedTracks(30)
			return DataLoadedMsg{Category: cat, Tracks: mostPlayed, Err: err}
		case CategoryQueue:
			q := m.app.Player.GetQueue()
			return DataLoadedMsg{Category: cat, Tracks: q, Err: nil}
		default:
			return nil
		}
	}
}

func (m Model) searchCmd(query string) tea.Cmd {
	if m.searchGeneration == nil {
		m.searchGeneration = &atomic.Uint64{}
	}
	generation := m.searchGeneration.Add(1)
	counter := m.searchGeneration
	return func() tea.Msg {
		time.Sleep(150 * time.Millisecond)
		if counter.Load() != generation {
			return SearchResultsMsg{Query: query, Generation: generation, Canceled: true}
		}
		res, err := m.app.Storage.Search(query, 50)
		return SearchResultsMsg{Query: query, Generation: generation, Results: res, Err: err}
	}
}

func (m Model) clearSearch() (tea.Model, tea.Cmd) {
	restorePos := m.searchRestorePosition
	restorePanel := m.searchRestorePanel
	m.resetSearchState()
	m.contentPosition = restorePos
	m.activePanel = restorePanel
	return m, nil
}

func (m Model) hasOverlayOpen() bool {
	return m.showHelp || m.showSettings || m.showUnlock || m.showNotifications
}

// Update handles events and state transitions.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

		if m.hasOverlayOpen() {
			return m, m.coverManager.ForceClearCmd()
		}

		if m.selectedAlbum != nil && m.selectedAlbum.CoverArtPath != "" {
			if m.width >= 70 && m.height >= 20 {
				m.coverManager.InvalidateDisplay()
				row, col, cellCols, cellRows := m.getCoverLayout()
				// Debounce cover reload by 50ms to let Bubble Tea's cursedRenderer flush resize (\x1b[2J)
				return m, m.coverManager.DebouncedLoadCoverCmd(
					m.selectedAlbum.CoverArtPath,
					row, col, cellCols, cellRows,
					50*time.Millisecond,
				)
			}
			return m, m.coverManager.ForceClearCmd()
		}
		if m.coverManager.IsDisplayed() {
			return m, m.coverManager.ClearCmd()
		}
		return m, nil

	case CoverLoadedMsg:
		if m.hasOverlayOpen() {
			return m, m.coverManager.ForceClearCmd()
		}
		if msg.Generation < m.coverManager.Generation() {
			return m, nil // Obsolete older resize or switch event, drop
		}
		if m.selectedAlbum != nil && m.selectedAlbum.CoverArtPath == msg.SourcePath {
			m.coverManager.SetDisplayed(msg.SourcePath, msg.Row, msg.Col, msg.Cols, msg.Rows)
			return m, tea.Raw(msg.EscapeSequence)
		}
		return m, nil

	case TickMsg:
		now := time.Time(msg)
		delta := now.Sub(m.lastTick).Seconds()
		m.lastTick = now

		m.app.Player.TickMock(delta)
		m.app.UpdatePlayerTick()
		m.playerStatus = m.app.Player.GetStatus()
		m.i18n = i18n.T()
		m.updateCurrentLyrics()

		isScanning, scanProg := m.app.GetScanState()
		scanGeneration := m.app.GetScanGeneration()
		var scanReload tea.Cmd
		scanCompleted := scanGeneration != m.lastScanGeneration
		if scanCompleted {
			m.lastScanGeneration = scanGeneration
			scanReload = m.loadCategoryDataCmd()
		}
		appStatus := m.app.GetStatusMsg()
		if scanCompleted {
			m.scanCompletionMsg = appStatus
			if !m.statusExpiry.After(now) {
				m.statusMsg = appStatus
				m.statusExpiry = now.Add(10 * time.Second)
			}
		}
		if m.statusExpiry.After(now) {
			// Preserve explicit command feedback long enough to be readable.
		} else if isScanning {
			m.statusMsg = scanProg
		} else if m.scanCompletionMsg != "" && appStatus == m.scanCompletionMsg {
			// A successful scan summary is useful briefly, but should not occupy
			// the header forever just because App retains its latest status.
			m.statusMsg = m.i18n.StatusReady
		} else if m.statusMsg != appStatus {
			m.scanCompletionMsg = ""
			m.statusMsg = appStatus
		}

		// Self-healing: if on album detail page, dimensions are valid, modal is not open,
		// and cover is not displayed or loading, automatically recover and trigger loadAlbumCoverCmd.
		if !m.hasOverlayOpen() && m.selectedAlbum != nil && m.selectedAlbum.CoverArtPath != "" &&
			m.width >= 70 && m.height >= 20 &&
			!m.coverManager.IsDisplayed() &&
			!m.coverManager.IsLoading() &&
			!m.coverManager.HasFailed(m.selectedAlbum.CoverArtPath) {
			return m, tea.Batch(m.tickCmd(), m.loadAlbumCoverCmd(m.selectedAlbum), scanReload)
		}

		return m, tea.Batch(m.tickCmd(), scanReload)

	case DataLoadedMsg:
		if msg.Err != nil {
			m.notify(fmt.Sprintf(m.i18n.OperationError, msg.Err))
			return m, nil
		}
		if favs, err := m.app.Storage.GetFavoriteIDs(); err == nil && favs != nil {
			m.favoriteMap = favs
		}
		if favAlbs, err := m.app.Storage.GetFavoriteAlbumIDs(); err == nil && favAlbs != nil {
			m.favoriteAlbumMap = favAlbs
		}
		if favArts, err := m.app.Storage.GetFavoriteArtistIDs(); err == nil && favArts != nil {
			m.favoriteArtistMap = favArts
		}
		if msg.Category != m.activeCategory {
			return m, nil
		}
		if m.selectedAlbum != nil || m.selectedArtist != nil || m.selectedPlaylist != nil {
			return m, nil
		}
		switch msg.Category {
		case CategoryArtists:
			m.artists = msg.Artists
		case CategoryAlbums, CategorySingles:
			m.albums = msg.Albums
		case CategoryTracks, CategoryMostPlayed, CategoryQueue:
			m.tracks = msg.Tracks
		case CategoryFavorites:
			m.tracks = msg.Tracks
			m.albums = msg.Albums
			m.artists = msg.Artists
		case CategoryPlaylists:
			m.playlists = msg.Playlists
		}
		m.clampContentSelection()
		return m, nil

	case SearchResultsMsg:
		if msg.Canceled || msg.Query != m.searchQuery || (m.searchGeneration != nil && msg.Generation != m.searchGeneration.Load()) {
			return m, nil
		}
		if msg.Err != nil {
			m.notify(fmt.Sprintf(m.i18n.OperationError, msg.Err))
			return m, nil
		}
		m.searchResults = msg.Results
		m.contentPosition = contentPosition{}
		return m, nil

	case settingsConnectionTestMsg:
		return m.handleSettingsConnectionResult(msg)

	case vaultUnlockResultMsg:
		return m.handleVaultUnlockResult(msg)

	case tea.KeyPressMsg:
		return m.handleKeyPress(msg)

	case tea.PasteMsg:
		if m.showUnlock {
			return m.handleUnlockPaste(msg.Content)
		}
		if m.showSettings {
			return m.handleSettingsPaste(msg.Content)
		}

	case tea.MouseClickMsg:
		if m.width < 50 || m.height < 12 {
			return m, nil
		}
		return m.handleMouseClick(msg)

	case tea.MouseWheelMsg:
		if m.width < 50 || m.height < 12 {
			return m, nil
		}
		return m.handleMouseWheel(msg)

	case tea.MouseMotionMsg:
		return m.handleMouseMotion(msg)

	case tea.MouseReleaseMsg:
		return m.handleMouseRelease(msg)
	}

	return m, nil
}

func (m Model) handleKeyPress(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keyStr := msg.String()
	if m.showUnlock {
		return m.handleUnlockKey(msg)
	}
	if m.showSettings {
		return m.handleSettingsKey(msg)
	}
	if m.showNotifications {
		if keyStr == "q" || keyStr == "esc" || keyStr == "enter" || keyStr == "?" {
			m.showNotifications = false
			if m.selectedAlbum != nil {
				return m, m.loadAlbumCoverCmd(m.selectedAlbum)
			}
		}
		return m, nil
	}

	// 1. Help Modal Active
	if m.showHelp {
		if keyStr == "?" || keyStr == "q" || keyStr == "esc" || keyStr == "enter" || keyStr == "p" || keyStr == "space" {
			m.showHelp = false
			if m.selectedAlbum != nil {
				return m, m.loadAlbumCoverCmd(m.selectedAlbum)
			}
		}
		return m, nil
	}

	// 2. Command Mode Active (:)
	if m.commandMode {
		switch keyStr {
		case "esc":
			m.commandMode = false
			m.commandBuffer = ""
			m.commandSuggestion = 0
		case "enter":
			cmdStr := m.commandBuffer
			m.commandMode = false
			m.commandBuffer = ""
			m.commandSuggestion = 0
			return m, m.ExecuteCommand(cmdStr)
		case "up":
			m.moveCommandSuggestion(-1)
		case "down":
			m.moveCommandSuggestion(1)
		case "tab", "right":
			m.completeCommandSuggestion()
		case "backspace":
			m.commandBuffer = deleteLastRune(m.commandBuffer)
			m.commandSuggestion = 0
		default:
			if ch := getPrintableChar(msg); ch != "" {
				m.commandBuffer += ch
				m.commandSuggestion = 0
			}
		}
		return m, nil
	}

	// 3. Search Mode Active (/)
	if m.searchMode {
		switch keyStr {
		case "esc":
			return m.clearSearch()
		case "enter":
			m.searchMode = false
			// Keep search results in content panel
		case "backspace":
			m.searchQuery = deleteLastRune(m.searchQuery)
			if len(m.searchQuery) > 0 {
				return m, m.searchCmd(m.searchQuery)
			} else {
				m.searchResults = nil
			}
		default:
			if ch := getPrintableChar(msg); ch != "" {
				m.searchQuery += ch
				return m, m.searchCmd(m.searchQuery)
			}
		}
		return m, nil
	}

	// 4. Global Normal Mode Shortcuts
	if m.shortcut("play_pause", keyStr) && keyStr != "p" {
		m.app.Player.TogglePause()
		m.playerStatus = m.app.Player.GetStatus()
		return m, nil
	}
	if m.shortcut("favorite", keyStr) && keyStr != "f" {
		return m.handleToggleFavorite()
	}
	if m.shortcut("add_queue", keyStr) && keyStr != "a" {
		return m.handleAddToQueue()
	}
	if m.shortcut("next", keyStr) && keyStr != "n" {
		m.app.Player.Next()
		return m, nil
	}
	if m.shortcut("previous", keyStr) && keyStr != "N" {
		m.app.Player.Prev()
		return m, nil
	}
	switch keyStr {
	case "ctrl+c":
		return m, tea.Sequence(m.coverManager.ClearCmd(), tea.Quit)

	case "ctrl+b":
		m.sidebarVisible = !m.sidebarVisible
		if !m.sidebarVisible {
			m.activePanel = PanelContent
		}
		if m.selectedAlbum != nil {
			return m, m.loadAlbumCoverCmd(m.selectedAlbum)
		}
		return m, nil

	case ":":
		m.commandMode = true
		m.commandBuffer = ""
		m.commandSuggestion = 0
		return m, nil

	case "/":
		if m.searchQuery == "" {
			m.searchRestorePosition = m.contentPosition
			m.searchRestorePanel = m.activePanel
		}
		// Opening search always starts a new query. A query confirmed with Enter
		// remains visible as results, but should not be restored into the input
		// the next time the user presses "/".
		if m.searchGeneration != nil {
			m.searchGeneration.Add(1)
		}
		m.searchQuery = ""
		m.searchResults = nil
		m.contentPosition = contentPosition{}
		m.searchMode = true
		m.activePanel = PanelContent
		return m, nil

	case "s":
		m.showSettings = true
		m.settings = newSettingsStateWithVault(m.app.SettingsSnapshot(), m.app.ActiveConfigSnapshot(), m.app.VaultStatus())
		return m, m.coverManager.ForceClearCmd()

	case "?":
		m.showHelp = !m.showHelp
		if m.showHelp {
			return m, m.coverManager.ClearCmd()
		}
		if m.selectedAlbum != nil {
			return m, m.loadAlbumCoverCmd(m.selectedAlbum)
		}
		return m, nil

	case "tab":
		if m.sidebarVisible {
			if m.activePanel == PanelSidebar {
				m.activePanel = PanelContent
			} else {
				m.activePanel = PanelSidebar
			}
		}
		return m, nil

	case "p", "space":
		m.app.Player.TogglePause()
		m.playerStatus = m.app.Player.GetStatus()
		m.updateCurrentLyrics()
		return m, nil

	case "L":
		m.app.Player.ToggleLoop()
		m.playerStatus = m.app.Player.GetStatus()
		if m.playerStatus.Repeat == player.RepeatOne {
			m.statusMsg = m.i18n.LoopTrackEnabled
		} else {
			m.statusMsg = m.i18n.LoopTrackDisabled
		}
		return m, nil

	case "n":
		m.app.Player.Next()
		m.playerStatus = m.app.Player.GetStatus()
		m.updateCurrentLyrics()
		return m, nil

	case "N", "[":
		m.app.Player.Prev()
		m.playerStatus = m.app.Player.GetStatus()
		m.updateCurrentLyrics()
		return m, nil

	case "+", "=":
		m.app.Player.VolumeUp()
		m.playerStatus = m.app.Player.GetStatus()
		return m, nil

	case "-":
		m.app.Player.VolumeDown()
		m.playerStatus = m.app.Player.GetStatus()
		return m, nil

	case "ctrl+m", "M":
		m.app.Player.ToggleMute()
		m.playerStatus = m.app.Player.GetStatus()
		if m.playerStatus.Muted {
			m.statusMsg = m.i18n.AudioMuted
		} else {
			m.statusMsg = fmt.Sprintf(m.i18n.AudioUnmuted, m.playerStatus.Volume)
		}
		return m, nil

	case "left":
		m.app.Player.Seek(-5.0)
		return m, nil

	case "right":
		m.app.Player.Seek(5.0)
		return m, nil

	case "q":
		return m.handleQuitOrBack()

	case "j", "down":
		m.moveSelection(1)
		return m, nil

	case "k", "up":
		m.moveSelection(-1)
		return m, nil

	case "g":
		if m.pendingKey == "g" {
			m.pendingKey = ""
			m.contentPosition = contentPosition{}
		} else {
			m.pendingKey = "g"
		}
		return m, nil

	case "G":
		m.pendingKey = ""
		m.moveToEnd()
		return m, nil

	case "h", "esc":
		m.pendingKey = ""
		if keyStr == "esc" && (m.searchQuery != "" || m.searchResults != nil) {
			return m.clearSearch()
		}
		return m.handleBack()

	case "l":
		m.pendingKey = ""
		return m.handleEnterOrForward()

	case "enter":
		m.pendingKey = ""
		return m.handleEnterOrForward()

	case "a":
		m.pendingKey = ""
		return m.handleAddToQueue()

	case "f":
		// Toggle favorite for current selection
		return m.handleToggleFavorite()

	case "F":
		return m.handleToggleDetailFavorite()

	default:
		m.pendingKey = ""
	}

	return m, nil
}

func (m *Model) navigateBack() (bool, tea.Cmd) {
	if m.activePanel != PanelContent {
		return false, nil
	}
	if m.selectedAlbum != nil {
		m.selectedAlbum = nil
		m.contentPosition = m.savedAlbumPosition
		if m.selectedArtist != nil {
			albums, _ := m.app.Storage.GetAlbumsByArtist(m.selectedArtist.ID)
			m.albums = albums
			return true, m.coverManager.ClearCmd()
		}
		return true, tea.Batch(m.loadCategoryDataCmd(), m.coverManager.ClearCmd())
	}
	if m.selectedArtist != nil {
		m.selectedArtist = nil
		m.contentPosition = m.savedArtistPosition
		return true, m.loadCategoryDataCmd()
	}
	if m.selectedPlaylist != nil {
		m.selectedPlaylist = nil
		m.contentPosition = m.savedPlaylistPosition
		return true, m.loadCategoryDataCmd()
	}
	if m.activeCategory == CategoryFavorites && m.favoritesSection != favoritesSectionMenu {
		m.favoritesSection = favoritesSectionMenu
		m.contentPosition = m.savedFavoritesMenuPosition
		return true, m.loadCategoryDataCmd()
	}
	if m.sidebarVisible {
		m.activePanel = PanelSidebar
		return true, nil
	}
	return false, nil
}

func (m Model) handleQuitOrBack() (tea.Model, tea.Cmd) {
	if handled, cmd := m.navigateBack(); handled {
		return m, cmd
	}
	return m, tea.Sequence(m.coverManager.ClearCmd(), tea.Quit)
}

func (m Model) handleBack() (tea.Model, tea.Cmd) {
	_, cmd := m.navigateBack()
	return m, cmd
}

func (m Model) handleEnterOrForward() (tea.Model, tea.Cmd) {
	if m.activePanel == PanelSidebar {
		return m, m.switchCategory(LibraryCategory(m.sidebarIndex))
	}

	// Content Panel
	if m.selectedAlbum != nil {
		if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
			t := m.tracks[m.contentIndex]
			if !t.IsAvailable {
				m.statusMsg = fmt.Sprintf(m.i18n.TrackUnavailable, t.Title)
				return m, nil
			}
			m.app.PlayAlbum(m.selectedAlbum.ID, m.contentIndex)
			m.statusMsg = fmt.Sprintf(m.i18n.NowPlaying, t.Title)
			m.playerStatus = m.app.Player.GetStatus()
			m.updateCurrentLyrics()
		}
		return m, nil
	}

	if len(m.searchResults) > 0 {
		if m.contentIndex >= 0 && m.contentIndex < len(m.searchResults) {
			res := m.searchResults[m.contentIndex]
			switch res.EntityType {
			case "track":
				if res.Track != nil {
					if !res.Track.IsAvailable {
						m.statusMsg = fmt.Sprintf(m.i18n.TrackUnavailable, res.Track.Title)
						return m, nil
					}
					m.app.PlayTrack(*res.Track)
					m.playerStatus = m.app.Player.GetStatus()
					m.updateCurrentLyrics()
					m.statusMsg = fmt.Sprintf(m.i18n.NowPlaying, res.Track.Title)
				}
			case "album":
				if res.Album != nil {
					m.selectedAlbum = res.Album
					m.resetSearchState()
					tracks, _ := m.app.Storage.GetTracksByAlbum(res.Album.ID)
					m.tracks = tracks
					m.contentPosition = contentPosition{}
					return m, m.loadAlbumCoverCmd(res.Album)
				}
			case "artist":
				if res.Artist != nil {
					m.selectedArtist = res.Artist
					m.resetSearchState()
					albums, _ := m.app.Storage.GetAlbumsByArtist(res.Artist.ID)
					m.albums = albums
					m.contentPosition = contentPosition{}
				}
			case "playlist":
				if res.Playlist != nil {
					m.selectedPlaylist = res.Playlist
					m.resetSearchState()
					tracks, _ := m.app.Storage.GetPlaylistTracks(res.Playlist.ID)
					m.tracks = tracks
					m.contentPosition = contentPosition{}
					return m, m.coverManager.ClearCmd()
				}
			}
		}
		return m, nil
	}

	switch m.activeCategory {
	case CategoryArtists:
		if m.selectedArtist == nil {
			// Select artist and show albums
			if m.contentIndex >= 0 && m.contentIndex < len(m.artists) {
				m.savedArtistPosition = m.contentPosition
				art := m.artists[m.contentIndex]
				m.selectedArtist = &art
				m.contentPosition = contentPosition{}
				albums, _ := m.app.Storage.GetAlbumsByArtist(art.ID)
				m.albums = albums
			}
		} else if m.selectedAlbum == nil {
			// Select album of artist
			if m.contentIndex >= 0 && m.contentIndex < len(m.albums) {
				m.savedAlbumPosition = m.contentPosition
				alb := m.albums[m.contentIndex]
				m.selectedAlbum = &alb
				m.contentPosition = contentPosition{}
				tracks, _ := m.app.Storage.GetTracksByAlbum(alb.ID)
				m.tracks = tracks
				return m, m.loadAlbumCoverCmd(&alb)
			}
		} else {
			// Play track inside album
			if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
				t := m.tracks[m.contentIndex]
				if !t.IsAvailable {
					m.statusMsg = fmt.Sprintf(m.i18n.TrackUnavailable, t.Title)
					return m, nil
				}
				m.app.PlayAlbum(m.selectedAlbum.ID, m.contentIndex)
				m.statusMsg = fmt.Sprintf(m.i18n.NowPlaying, t.Title)
			}
		}

	case CategoryAlbums, CategorySingles:
		if m.selectedAlbum == nil {
			if m.contentIndex >= 0 && m.contentIndex < len(m.albums) {
				m.savedAlbumPosition = m.contentPosition
				alb := m.albums[m.contentIndex]
				m.selectedAlbum = &alb
				m.contentPosition = contentPosition{}
				tracks, _ := m.app.Storage.GetTracksByAlbum(alb.ID)
				m.tracks = tracks
				return m, m.loadAlbumCoverCmd(&alb)
			}
		} else {
			if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
				t := m.tracks[m.contentIndex]
				if !t.IsAvailable {
					m.statusMsg = fmt.Sprintf(m.i18n.TrackUnavailable, t.Title)
					return m, nil
				}
				m.app.PlayAlbum(m.selectedAlbum.ID, m.contentIndex)
				m.statusMsg = fmt.Sprintf(m.i18n.NowPlaying, t.Title)
			}
		}

	case CategoryTracks, CategoryMostPlayed:
		if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
			t := m.tracks[m.contentIndex]
			if !t.IsAvailable {
				m.statusMsg = fmt.Sprintf(m.i18n.TrackUnavailable, t.Title)
				return m, nil
			}
			m.app.PlayQueue(m.tracks, m.contentIndex)
			m.statusMsg = fmt.Sprintf(m.i18n.NowPlaying, t.Title)
		}

	case CategoryFavorites:
		if m.selectedArtist != nil {
			if m.contentIndex >= 0 && m.contentIndex < len(m.albums) {
				m.savedAlbumPosition = m.contentPosition
				alb := m.albums[m.contentIndex]
				m.selectedAlbum = &alb
				m.contentPosition = contentPosition{}
				tracks, _ := m.app.Storage.GetTracksByAlbum(alb.ID)
				m.tracks = tracks
				return m, m.loadAlbumCoverCmd(&alb)
			}
		} else {
			switch m.favoritesSection {
			case favoritesSectionMenu:
				m.savedFavoritesMenuPosition = m.contentPosition
				switch m.contentIndex {
				case 0:
					m.favoritesSection = favoritesSectionTracks
				case 1:
					m.favoritesSection = favoritesSectionAlbums
				case 2:
					m.favoritesSection = favoritesSectionArtists
				default:
					return m, nil
				}
				m.contentPosition = contentPosition{}
				return m, m.loadCategoryDataCmd()
			case favoritesSectionTracks:
				if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
					t := m.tracks[m.contentIndex]
					if !t.IsAvailable {
						m.statusMsg = fmt.Sprintf(m.i18n.TrackUnavailable, t.Title)
						return m, nil
					}
					m.app.PlayQueue(m.tracks, m.contentIndex)
					m.statusMsg = fmt.Sprintf(m.i18n.NowPlaying, t.Title)
				}
			case favoritesSectionAlbums:
				if m.contentIndex >= 0 && m.contentIndex < len(m.albums) {
					m.savedAlbumPosition = m.contentPosition
					alb := m.albums[m.contentIndex]
					m.selectedAlbum = &alb
					m.contentPosition = contentPosition{}
					tracks, _ := m.app.Storage.GetTracksByAlbum(alb.ID)
					m.tracks = tracks
					return m, m.loadAlbumCoverCmd(&alb)
				}
			case favoritesSectionArtists:
				if m.contentIndex >= 0 && m.contentIndex < len(m.artists) {
					m.savedArtistPosition = m.contentPosition
					art := m.artists[m.contentIndex]
					m.selectedArtist = &art
					m.contentPosition = contentPosition{}
					albums, _ := m.app.Storage.GetAlbumsByArtist(art.ID)
					m.albums = albums
				}
			}
		}

	case CategoryPlaylists:
		if m.selectedPlaylist == nil {
			if m.contentIndex >= 0 && m.contentIndex < len(m.playlists) {
				m.savedPlaylistPosition = m.contentPosition
				pl := m.playlists[m.contentIndex]
				m.selectedPlaylist = &pl
				m.contentPosition = contentPosition{}
				tracks, _ := m.app.Storage.GetPlaylistTracks(pl.ID)
				m.tracks = tracks
			}
		} else {
			if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
				t := m.tracks[m.contentIndex]
				if !t.IsAvailable {
					m.statusMsg = fmt.Sprintf(m.i18n.TrackUnavailable, t.Title)
					return m, nil
				}
				m.app.PlayQueue(m.tracks, m.contentIndex)
				m.statusMsg = fmt.Sprintf(m.i18n.NowPlaying, t.Title)
			}
		}

	case CategoryQueue:
		if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
			t := m.tracks[m.contentIndex]
			if !t.IsAvailable {
				m.statusMsg = fmt.Sprintf(m.i18n.TrackUnavailable, t.Title)
				return m, nil
			}
			m.app.PlayQueue(m.tracks, m.contentIndex)
			m.statusMsg = fmt.Sprintf(m.i18n.NowPlaying, t.Title)
		}
	}

	m.playerStatus = m.app.Player.GetStatus()
	m.updateCurrentLyrics()
	return m, nil
}

func (m Model) handleAddToQueue() (tea.Model, tea.Cmd) {
	if m.activePanel != PanelContent {
		return m, nil
	}
	enqueueAlbum := func(alb library.Album) {
		tracks, _ := m.app.Storage.GetTracksByAlbum(alb.ID)
		enqueued := 0
		for _, t := range tracks {
			if t.IsAvailable {
				m.app.EnqueueTrack(t)
				enqueued++
			}
		}
		if enqueued > 0 {
			m.statusMsg = fmt.Sprintf(m.i18n.AlbumAddedToQueue, alb.Title)
		}
	}

	switch m.currentContentListKind() {
	case contentListSearch:
		if m.contentIndex >= 0 && m.contentIndex < len(m.searchResults) {
			res := m.searchResults[m.contentIndex]
			if res.Track != nil {
				if !res.Track.IsAvailable {
					m.statusMsg = fmt.Sprintf(m.i18n.TrackUnavailable, res.Track.Title)
					return m, nil
				}
				m.app.EnqueueTrack(*res.Track)
				m.statusMsg = fmt.Sprintf(m.i18n.AddedToQueue, res.Track.Title)
			} else if res.Album != nil {
				enqueueAlbum(*res.Album)
			}
		}
	case contentListTracks:
		if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
			t := m.tracks[m.contentIndex]
			if !t.IsAvailable {
				m.statusMsg = fmt.Sprintf(m.i18n.TrackUnavailable, t.Title)
				return m, nil
			}
			m.app.EnqueueTrack(t)
			m.statusMsg = fmt.Sprintf(m.i18n.AddedToQueue, t.Title)
		}
	case contentListAlbums:
		if m.contentIndex >= 0 && m.contentIndex < len(m.albums) {
			enqueueAlbum(m.albums[m.contentIndex])
		}
	}
	return m, nil
}

func (m *Model) toggleFavoriteTrack(t library.Track) (bool, error) {
	isFav, err := m.app.Storage.ToggleFavorite(t.ID)
	if err != nil {
		return false, err
	}
	if m.favoriteMap == nil {
		m.favoriteMap = make(map[string]bool)
	}
	m.favoriteMap[t.ID] = isFav
	if isFav {
		m.statusMsg = fmt.Sprintf(m.i18n.FavAdded, t.Title)
	} else {
		m.statusMsg = fmt.Sprintf(m.i18n.FavRemoved, t.Title)
	}
	return isFav, nil
}

func (m *Model) toggleFavoriteAlbum(alb library.Album) (bool, error) {
	isFav, err := m.app.Storage.ToggleFavoriteAlbum(alb.ID)
	if err != nil {
		return false, err
	}
	if m.favoriteAlbumMap == nil {
		m.favoriteAlbumMap = make(map[string]bool)
	}
	m.favoriteAlbumMap[alb.ID] = isFav
	if isFav {
		m.statusMsg = fmt.Sprintf(m.i18n.FavAlbumAdded, alb.Title)
	} else {
		m.statusMsg = fmt.Sprintf(m.i18n.FavAlbumRemoved, alb.Title)
	}
	return isFav, nil
}

func (m *Model) toggleFavoriteArtist(art library.Artist) (bool, error) {
	isFav, err := m.app.Storage.ToggleFavoriteArtist(art.ID)
	if err != nil {
		return false, err
	}
	if m.favoriteArtistMap == nil {
		m.favoriteArtistMap = make(map[string]bool)
	}
	m.favoriteArtistMap[art.ID] = isFav
	if isFav {
		m.statusMsg = fmt.Sprintf(m.i18n.FavArtistAdded, art.Name)
	} else {
		m.statusMsg = fmt.Sprintf(m.i18n.FavArtistRemoved, art.Name)
	}
	return isFav, nil
}

func (m Model) handleToggleFavorite() (tea.Model, tea.Cmd) {
	if m.activePanel != PanelContent {
		return m, nil
	}
	switch m.currentContentListKind() {
	case contentListSearch:
		if m.contentIndex < 0 || m.contentIndex >= len(m.searchResults) {
			return m, nil
		}
		res := m.searchResults[m.contentIndex]
		switch res.EntityType {
		case "track":
			if res.Track != nil {
				_, _ = m.toggleFavoriteTrack(*res.Track)
			}
		case "album":
			if res.Album != nil {
				_, _ = m.toggleFavoriteAlbum(*res.Album)
			}
		case "artist":
			if res.Artist != nil {
				_, _ = m.toggleFavoriteArtist(*res.Artist)
			}
		}

	case contentListTracks:
		if m.contentIndex < 0 || m.contentIndex >= len(m.tracks) {
			return m, nil
		}
		t := m.tracks[m.contentIndex]
		isFav, err := m.toggleFavoriteTrack(t)
		if err == nil && !isFav && m.activeCategory == CategoryFavorites && m.selectedAlbum == nil {
			m.tracks = append(m.tracks[:m.contentIndex], m.tracks[m.contentIndex+1:]...)
			m.clampContentSelection()
			return m, m.loadCategoryDataCmd()
		}

	case contentListAlbums:
		if m.contentIndex < 0 || m.contentIndex >= len(m.albums) {
			return m, nil
		}
		alb := m.albums[m.contentIndex]
		isFav, err := m.toggleFavoriteAlbum(alb)
		if err == nil && !isFav && m.activeCategory == CategoryFavorites && m.selectedArtist == nil {
			m.albums = append(m.albums[:m.contentIndex], m.albums[m.contentIndex+1:]...)
			m.clampContentSelection()
			return m, m.loadCategoryDataCmd()
		}

	case contentListArtists:
		if m.contentIndex < 0 || m.contentIndex >= len(m.artists) {
			return m, nil
		}
		art := m.artists[m.contentIndex]
		isFav, err := m.toggleFavoriteArtist(art)
		if err == nil && !isFav && m.activeCategory == CategoryFavorites {
			m.artists = append(m.artists[:m.contentIndex], m.artists[m.contentIndex+1:]...)
			m.clampContentSelection()
			return m, m.loadCategoryDataCmd()
		}
	}
	return m, nil
}

func (m Model) handleToggleDetailFavorite() (tea.Model, tea.Cmd) {
	if m.selectedAlbum != nil {
		_, _ = m.toggleFavoriteAlbum(*m.selectedAlbum)
		return m, nil
	}
	if m.selectedArtist != nil {
		_, _ = m.toggleFavoriteArtist(*m.selectedArtist)
		return m, nil
	}
	return m, nil
}

func (m Model) isFavorite(trackID string) bool {
	if m.favoriteMap == nil || trackID == "" {
		return false
	}
	return m.favoriteMap[trackID]
}

func (m Model) isFavoriteAlbum(albumID string) bool {
	if m.favoriteAlbumMap == nil || albumID == "" {
		return false
	}
	return m.favoriteAlbumMap[albumID]
}

func (m Model) isFavoriteArtist(artistID string) bool {
	if m.favoriteArtistMap == nil || artistID == "" {
		return false
	}
	return m.favoriteArtistMap[artistID]
}

func (m *Model) moveSelection(delta int) {
	if m.activePanel == PanelSidebar {
		m.sidebarIndex += delta
		if m.sidebarIndex < 0 {
			m.sidebarIndex = 0
		}
		if m.sidebarIndex >= len(CategoryNames()) {
			m.sidebarIndex = len(CategoryNames()) - 1
		}
		return
	}

	m.moveContentSelection(delta, false)
}

func (m *Model) moveContentSelection(delta int, scroll bool) {
	count := m.getContentItemCount()
	if count == 0 {
		return
	}
	rows := m.currentContentListHeight(m.mainHeightWithoutInput(), m.getAlbumCardHeight())
	m.contentOffset, _ = m.contentWindow(count, rows)
	if scroll {
		m.contentOffset += delta
	}
	m.contentIndex = min(max(0, m.contentIndex+delta), count-1)
	m.contentOffset, _ = m.contentWindow(count, rows)
}

func (m *Model) moveToEnd() {
	m.moveContentSelection(m.getContentItemCount(), false)
}

func (m Model) getContentItemCount() int {
	switch m.currentContentListKind() {
	case contentListSearch:
		return len(m.searchResults)
	case contentListArtists:
		return len(m.artists)
	case contentListAlbums:
		return len(m.albums)
	case contentListTracks:
		return len(m.tracks)
	case contentListPlaylists:
		return len(m.playlists)
	case contentListFavoritesMenu:
		return 3
	}
	return 0
}

func (m Model) getCoverLayout() (row, col, cellCols, cellRows int) {
	headerHeight := 1
	breadcrumbHeight := 1

	// Row 1: Header
	// Row 2: Content panel top border
	// Row 3: Breadcrumb line
	// Row 4: Placeholder top border
	// Row 5: First inner line of placeholder
	row = headerHeight + breadcrumbHeight + 3

	sidebarWidth := sidebarWidthFor(m.width)

	if m.sidebarVisible {
		// sidebar (sidebarWidth) + content left border (1) + padding (1) + placeholder left border (1) + 1
		col = sidebarWidth + 4
	} else {
		// content left border (1) + padding (1) + placeholder left border (1) + 1
		col = 4
	}

	// Dynamic, proportional dimensions:
	// Monospace terminal fonts have an aspect ratio of ~1:2.3 (width:height, ~10.8px x ~25px per cell).
	// To maintain a visually square image without horizontal flattening: cellCols ≈ 2.3 * cellRows.
	cellRows = 9
	cellCols = 21

	if m.height >= 30 && m.width >= 100 {
		cellRows = 10
		cellCols = 23
	} else if m.height < 24 || m.width < 80 {
		cellRows = 8
		cellCols = 18
	}

	return row, col, cellCols, cellRows
}

func (m Model) loadAlbumCoverCmd(alb *library.Album) tea.Cmd {
	if alb == nil || alb.CoverArtPath == "" || m.width < 70 || m.height < 20 {
		return m.coverManager.ForceClearCmd()
	}
	row, col, cellCols, cellRows := m.getCoverLayout()
	return m.coverManager.LoadCoverCmd(alb.CoverArtPath, row, col, cellCols, cellRows)
}

func (m *Model) updateCurrentLyrics() {
	cur := m.playerStatus.CurrentTrack
	if cur == nil {
		m.currentLyrics = nil
		m.currentLyricsTrackPath = ""
		return
	}
	if cur.Path != m.currentLyricsTrackPath {
		m.currentLyricsTrackPath = cur.Path
		m.currentLyrics = m.lyricsManager.GetLyricsForTrack(cur.Path, cur.Title)
	}
}

func getPrintableChar(msg tea.KeyPressMsg) string {
	if msg.Text != "" {
		return msg.Text
	}
	s := msg.String()
	if s == "space" {
		return " "
	}
	runes := []rune(s)
	if len(runes) == 1 && !strings.Contains(s, "+") {
		return s
	}
	return ""
}

func deleteLastRune(s string) string {
	runes := []rune(s)
	if len(runes) == 0 {
		return ""
	}
	return string(runes[:len(runes)-1])
}
