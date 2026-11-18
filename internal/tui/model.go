package tui

import (
	"fmt"
	"time"

	"charm.land/bubbletea/v2"

	"music/internal/app"
	"music/internal/library"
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
	CategoryQueue
)

var CategoryNames = []string{
	"Artistas",
	"Álbuns",
	"Todas as Faixas",
	"Singles",
	"Playlists",
	"Favoritos",
	"Fila de Reprodução",
}

const (
	PanelSidebar = 0
	PanelContent = 1
)

// Messages
type (
	TickMsg time.Time

	DataLoadedMsg struct {
		Category LibraryCategory
		Artists  []library.Artist
		Albums   []library.Album
		Tracks   []library.Track
		Playlists []library.Playlist
		Err      error
	}

	SearchResultsMsg struct {
		Results []library.SearchResult
		Err     error
	}
)

// Model represents the Bubble Tea v2 TUI state.
type Model struct {
	app            *app.App
	width          int
	height         int
	activePanel    int // PanelSidebar or PanelContent
	sidebarVisible bool

	// Sidebar
	sidebarIndex   int
	activeCategory LibraryCategory

	// Content lists
	artists        []library.Artist
	albums         []library.Album
	tracks         []library.Track
	playlists      []library.Playlist
	searchResults  []library.SearchResult

	// Navigation Drill-Down State
	selectedArtist *library.Artist
	selectedAlbum  *library.Album
	selectedPlaylist *library.Playlist
	contentIndex   int

	// Player status
	playerStatus   player.Status

	// UI Overlays / Modes
	showHelp       bool
	searchMode     bool
	searchQuery    string
	commandMode    bool
	commandBuffer  string
	statusMsg      string
	statusExpiry   time.Time

	// Vim key state
	pendingKey     string
	lastTick       time.Time
}

// New creates a new Model.
func New(application *app.App) Model {
	return Model{
		app:            application,
		activePanel:    PanelSidebar,
		sidebarVisible: true,
		sidebarIndex:   0,
		activeCategory: CategoryArtists,
		statusMsg:      application.StatusMsg,
		lastTick:       time.Now(),
	}
}

// Init starts initial timers and data fetching.
func (m Model) Init() tea.Cmd {
	return tea.Batch(
		m.loadCategoryDataCmd(),
		m.tickCmd(),
	)
}

func (m Model) tickCmd() tea.Cmd {
	return tea.Tick(250*time.Millisecond, func(t time.Time) tea.Msg {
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
			favs, err := m.app.Storage.GetFavorites()
			return DataLoadedMsg{Category: cat, Tracks: favs, Err: err}
		case CategoryQueue:
			q := m.app.Player.GetQueue()
			return DataLoadedMsg{Category: cat, Tracks: q, Err: nil}
		default:
			return nil
		}
	}
}

func (m Model) searchCmd(query string) tea.Cmd {
	return func() tea.Msg {
		res, err := m.app.Storage.Search(query, 50)
		return SearchResultsMsg{Results: res, Err: err}
	}
}

// Update handles events and state transitions.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case TickMsg:
		now := time.Time(msg)
		delta := now.Sub(m.lastTick).Seconds()
		m.lastTick = now

		m.app.Player.TickMock(delta)
		m.app.UpdatePlayerTick()
		m.playerStatus = m.app.Player.GetStatus()

		if m.app.IsScanning {
			m.statusMsg = m.app.ScanProgress
		} else if m.statusExpiry.Before(now) && m.statusMsg != m.app.StatusMsg {
			m.statusMsg = m.app.StatusMsg
		}

		return m, m.tickCmd()

	case DataLoadedMsg:
		if msg.Err != nil {
			m.statusMsg = "Erro ao carregar dados: " + msg.Err.Error()
			return m, nil
		}
		switch msg.Category {
		case CategoryArtists:
			m.artists = msg.Artists
		case CategoryAlbums, CategorySingles:
			m.albums = msg.Albums
		case CategoryTracks, CategoryFavorites, CategoryQueue:
			m.tracks = msg.Tracks
		case CategoryPlaylists:
			m.playlists = msg.Playlists
		}
		return m, nil

	case SearchResultsMsg:
		if msg.Err == nil {
			m.searchResults = msg.Results
			m.contentIndex = 0
		}
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKeyPress(msg)
	}

	return m, nil
}

func (m Model) handleKeyPress(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keyStr := msg.String()

	// 1. Help Modal Active
	if m.showHelp {
		if keyStr == "?" || keyStr == "q" || keyStr == "esc" || keyStr == "enter" {
			m.showHelp = false
		}
		return m, nil
	}

	// 2. Command Mode Active (:)
	if m.commandMode {
		switch keyStr {
		case "esc":
			m.commandMode = false
			m.commandBuffer = ""
		case "enter":
			cmdStr := m.commandBuffer
			m.commandMode = false
			m.commandBuffer = ""
			return m, m.ExecuteCommand(cmdStr)
		case "backspace":
			if len(m.commandBuffer) > 0 {
				m.commandBuffer = m.commandBuffer[:len(m.commandBuffer)-1]
			}
		default:
			if len(keyStr) == 1 {
				m.commandBuffer += keyStr
			}
		}
		return m, nil
	}

	// 3. Search Mode Active (/)
	if m.searchMode {
		switch keyStr {
		case "esc":
			m.searchMode = false
			m.searchQuery = ""
			m.searchResults = nil
			return m, m.loadCategoryDataCmd()
		case "enter":
			m.searchMode = false
			// Keep search results in content panel
		case "backspace":
			if len(m.searchQuery) > 0 {
				m.searchQuery = m.searchQuery[:len(m.searchQuery)-1]
				if len(m.searchQuery) > 0 {
					return m, m.searchCmd(m.searchQuery)
				} else {
					m.searchResults = nil
				}
			}
		default:
			if len(keyStr) == 1 {
				m.searchQuery += keyStr
				return m, m.searchCmd(m.searchQuery)
			}
		}
		return m, nil
	}

	// 4. Global Normal Mode Shortcuts
	switch keyStr {
	case "ctrl+b":
		m.sidebarVisible = !m.sidebarVisible
		if !m.sidebarVisible {
			m.activePanel = PanelContent
		}
		return m, nil

	case ":":
		m.commandMode = true
		m.commandBuffer = ""
		return m, nil

	case "/":
		m.searchMode = true
		m.searchQuery = ""
		m.activePanel = PanelContent
		return m, nil

	case "?":
		m.showHelp = true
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

	case "space":
		m.app.Player.TogglePause()
		m.playerStatus = m.app.Player.GetStatus()
		return m, nil

	case "n":
		m.app.Player.Next()
		m.playerStatus = m.app.Player.GetStatus()
		return m, nil

	case "p":
		m.app.Player.Prev()
		m.playerStatus = m.app.Player.GetStatus()
		return m, nil

	case "+", "=":
		m.app.Player.VolumeUp()
		m.playerStatus = m.app.Player.GetStatus()
		return m, nil

	case "-":
		m.app.Player.VolumeDown()
		m.playerStatus = m.app.Player.GetStatus()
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
			m.contentIndex = 0
		} else {
			m.pendingKey = "g"
		}
		return m, nil

	case "G":
		m.pendingKey = ""
		m.moveToEnd()
		return m, nil

	case "h":
		m.pendingKey = ""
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

	default:
		m.pendingKey = ""
	}

	return m, nil
}

func (m Model) handleQuitOrBack() (tea.Model, tea.Cmd) {
	// If viewing album detail or artist albums, go back
	if m.activePanel == PanelContent {
		if m.selectedAlbum != nil {
			m.selectedAlbum = nil
			m.contentIndex = 0
			return m, m.loadCategoryDataCmd()
		}
		if m.selectedArtist != nil {
			m.selectedArtist = nil
			m.contentIndex = 0
			return m, m.loadCategoryDataCmd()
		}
		if m.selectedPlaylist != nil {
			m.selectedPlaylist = nil
			m.contentIndex = 0
			return m, m.loadCategoryDataCmd()
		}
		// If at top level of content panel, focus sidebar
		if m.sidebarVisible {
			m.activePanel = PanelSidebar
			return m, nil
		}
	}
	return m, tea.Quit
}

func (m Model) handleBack() (tea.Model, tea.Cmd) {
	if m.activePanel == PanelContent {
		if m.selectedAlbum != nil {
			m.selectedAlbum = nil
			m.contentIndex = 0
			return m, m.loadCategoryDataCmd()
		}
		if m.selectedArtist != nil {
			m.selectedArtist = nil
			m.contentIndex = 0
			return m, m.loadCategoryDataCmd()
		}
		if m.selectedPlaylist != nil {
			m.selectedPlaylist = nil
			m.contentIndex = 0
			return m, m.loadCategoryDataCmd()
		}
		if m.sidebarVisible {
			m.activePanel = PanelSidebar
		}
	}
	return m, nil
}

func (m Model) handleEnterOrForward() (tea.Model, tea.Cmd) {
	if m.activePanel == PanelSidebar {
		// Change active category and focus content
		m.activeCategory = LibraryCategory(m.sidebarIndex)
		m.selectedArtist = nil
		m.selectedAlbum = nil
		m.selectedPlaylist = nil
		m.contentIndex = 0
		m.activePanel = PanelContent
		return m, m.loadCategoryDataCmd()
	}

	// Content Panel
	if len(m.searchResults) > 0 {
		if m.contentIndex >= 0 && m.contentIndex < len(m.searchResults) {
			res := m.searchResults[m.contentIndex]
			switch res.EntityType {
			case "track":
				if res.Track != nil {
					m.app.PlayTrack(*res.Track)
					m.statusMsg = "Reproduzindo: " + res.Track.Title
				}
			case "album":
				if res.Album != nil {
					m.selectedAlbum = res.Album
					m.searchResults = nil
					m.searchMode = false
					tracks, _ := m.app.Storage.GetTracksByAlbum(res.Album.ID)
					m.tracks = tracks
					m.contentIndex = 0
				}
			case "artist":
				if res.Artist != nil {
					m.selectedArtist = res.Artist
					m.searchResults = nil
					m.searchMode = false
					albums, _ := m.app.Storage.GetAlbumsByArtist(res.Artist.ID)
					m.albums = albums
					m.contentIndex = 0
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
				art := m.artists[m.contentIndex]
				m.selectedArtist = &art
				m.contentIndex = 0
				albums, _ := m.app.Storage.GetAlbumsByArtist(art.ID)
				m.albums = albums
			}
		} else if m.selectedAlbum == nil {
			// Select album of artist
			if m.contentIndex >= 0 && m.contentIndex < len(m.albums) {
				alb := m.albums[m.contentIndex]
				m.selectedAlbum = &alb
				m.contentIndex = 0
				tracks, _ := m.app.Storage.GetTracksByAlbum(alb.ID)
				m.tracks = tracks
			}
		} else {
			// Play track inside album
			if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
				m.app.PlayAlbum(m.selectedAlbum.ID, m.contentIndex)
				m.statusMsg = "Reproduzindo: " + m.tracks[m.contentIndex].Title
			}
		}

	case CategoryAlbums, CategorySingles:
		if m.selectedAlbum == nil {
			if m.contentIndex >= 0 && m.contentIndex < len(m.albums) {
				alb := m.albums[m.contentIndex]
				m.selectedAlbum = &alb
				m.contentIndex = 0
				tracks, _ := m.app.Storage.GetTracksByAlbum(alb.ID)
				m.tracks = tracks
			}
		} else {
			if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
				m.app.PlayAlbum(m.selectedAlbum.ID, m.contentIndex)
				m.statusMsg = "Reproduzindo: " + m.tracks[m.contentIndex].Title
			}
		}

	case CategoryTracks, CategoryFavorites:
		if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
			t := m.tracks[m.contentIndex]
			m.app.PlayTrack(t)
			m.statusMsg = "Reproduzindo: " + t.Title
		}

	case CategoryPlaylists:
		if m.selectedPlaylist == nil {
			if m.contentIndex >= 0 && m.contentIndex < len(m.playlists) {
				pl := m.playlists[m.contentIndex]
				m.selectedPlaylist = &pl
				m.contentIndex = 0
				tracks, _ := m.app.Storage.GetPlaylistTracks(pl.ID)
				m.tracks = tracks
			}
		} else {
			if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
				m.app.Player.PlayQueue(m.tracks, m.contentIndex)
				m.statusMsg = "Reproduzindo: " + m.tracks[m.contentIndex].Title
			}
		}

	case CategoryQueue:
		if m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
			m.app.Player.PlayQueue(m.tracks, m.contentIndex)
		}
	}

	return m, nil
}

func (m Model) handleAddToQueue() (tea.Model, tea.Cmd) {
	if m.activePanel == PanelContent {
		if len(m.tracks) > 0 && m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
			t := m.tracks[m.contentIndex]
			m.app.EnqueueTrack(t)
			m.statusMsg = "Adicionado à fila: " + t.Title
		} else if m.selectedAlbum == nil && len(m.albums) > 0 && m.contentIndex >= 0 && m.contentIndex < len(m.albums) {
			alb := m.albums[m.contentIndex]
			tracks, _ := m.app.Storage.GetTracksByAlbum(alb.ID)
			for _, t := range tracks {
				m.app.EnqueueTrack(t)
			}
			m.statusMsg = fmt.Sprintf("Álbum '%s' adicionado à fila", alb.Title)
		}
	}
	return m, nil
}

func (m Model) handleToggleFavorite() (tea.Model, tea.Cmd) {
	if m.activePanel == PanelContent && len(m.tracks) > 0 && m.contentIndex >= 0 && m.contentIndex < len(m.tracks) {
		t := m.tracks[m.contentIndex]
		isFav, err := m.app.Storage.ToggleFavorite(t.ID)
		if err == nil {
			if isFav {
				m.statusMsg = "Favoritado: " + t.Title
			} else {
				m.statusMsg = "Removido dos favoritos: " + t.Title
			}
		}
	}
	return m, nil
}

func (m *Model) moveSelection(delta int) {
	if m.activePanel == PanelSidebar {
		m.sidebarIndex += delta
		if m.sidebarIndex < 0 {
			m.sidebarIndex = 0
		}
		if m.sidebarIndex >= len(CategoryNames) {
			m.sidebarIndex = len(CategoryNames) - 1
		}
		return
	}

	// Content Panel
	count := m.getContentItemCount()
	if count == 0 {
		return
	}
	m.contentIndex += delta
	if m.contentIndex < 0 {
		m.contentIndex = 0
	}
	if m.contentIndex >= count {
		m.contentIndex = count - 1
	}
}

func (m *Model) moveToEnd() {
	count := m.getContentItemCount()
	if count > 0 {
		m.contentIndex = count - 1
	}
}

func (m *Model) getContentItemCount() int {
	if len(m.searchResults) > 0 {
		return len(m.searchResults)
	}

	switch m.activeCategory {
	case CategoryArtists:
		if m.selectedArtist == nil {
			return len(m.artists)
		}
		if m.selectedAlbum == nil {
			return len(m.albums)
		}
		return len(m.tracks)

	case CategoryAlbums, CategorySingles:
		if m.selectedAlbum == nil {
			return len(m.albums)
		}
		return len(m.tracks)

	case CategoryTracks, CategoryFavorites, CategoryQueue:
		return len(m.tracks)

	case CategoryPlaylists:
		if m.selectedPlaylist == nil {
			return len(m.playlists)
		}
		return len(m.tracks)
	}
	return 0
}
