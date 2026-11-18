package tui

import (
	"context"
	"strings"
	"time"

	"charm.land/bubbletea/v2"

	"music/internal/app"
	"music/internal/player"
	"music/internal/subsonic"
)

type NavView int

const (
	NavViewArtists NavView = iota
	NavViewAlbums
)

const (
	PanelNav = 0
	PanelContent = 1
)

// Messages
type (
	TickMsg time.Time

	ArtistsLoadedMsg struct {
		Artists []subsonic.Artist
		Err     error
	}

	AlbumsLoadedMsg struct {
		ArtistID string
		Albums   []subsonic.Album
		Err      error
	}

	SongsLoadedMsg struct {
		Album *subsonic.Album
		Songs []subsonic.Song
		Err   error
	}

	CoverLoadedMsg struct {
		CoverID  string
		FilePath string
	}
)

// Model is the Bubble Tea v2 state model.
type Model struct {
	app          *app.App
	width        int
	height       int
	activePanel  int // PanelNav or PanelContent
	navView      NavView

	// Artists
	artists      []subsonic.Artist
	artistIndex  int

	// Albums
	albums       []subsonic.Album
	albumIndex   int
	selectedArtist *subsonic.Artist

	// Songs
	currentAlbum *subsonic.Album
	songs        []subsonic.Song
	songIndex    int

	// Cover art
	coverArtPath string

	// Player status
	playerStatus player.Status

	// UI Overlays
	showHelp     bool
	searchMode   bool
	searchQuery  string
	statusMsg    string
	statusExpiry time.Time

	// Vim motion
	pendingKey   string
	lastTick     time.Time
}

// New creates a new Model.
func New(application *app.App) Model {
	return Model{
		app:         application,
		activePanel: PanelNav,
		navView:     NavViewArtists,
		statusMsg:   application.ServerStatusMsg,
		lastTick:    time.Now(),
	}
}

// Init initializes the Bubble Tea program.
func (m Model) Init() tea.Cmd {
	return tea.Batch(
		m.loadArtistsCmd(),
		m.tickCmd(),
	)
}

func (m Model) tickCmd() tea.Cmd {
	return tea.Tick(300*time.Millisecond, func(t time.Time) tea.Msg {
		return TickMsg(t)
	})
}

func (m Model) loadArtistsCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		artists, err := m.app.GetArtists(ctx)
		return ArtistsLoadedMsg{Artists: artists, Err: err}
	}
}

func (m Model) loadAlbumsCmd(artist subsonic.Artist) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		albums, err := m.app.GetArtistAlbums(ctx, artist.ID)
		return AlbumsLoadedMsg{ArtistID: artist.ID, Albums: albums, Err: err}
	}
}

func (m Model) loadSongsCmd(album subsonic.Album) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		songs, err := m.app.GetAlbumSongs(ctx, album.ID)
		return SongsLoadedMsg{Album: &album, Songs: songs, Err: err}
	}
}

func (m Model) loadCoverCmd(coverID string) tea.Cmd {
	if coverID == "" {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		path, err := m.app.GetCoverArtPath(ctx, coverID)
		if err == nil && path != "" {
			return CoverLoadedMsg{CoverID: coverID, FilePath: path}
		}
		return nil
	}
}

// Update handles incoming messages and updates state.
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
		m.playerStatus = m.app.Player.GetStatus()

		if m.statusExpiry.Before(now) && m.statusMsg != m.app.ServerStatusMsg {
			m.statusMsg = m.app.ServerStatusMsg
		}

		return m, m.tickCmd()

	case ArtistsLoadedMsg:
		if msg.Err != nil {
			m.statusMsg = "Erro ao carregar artistas: " + msg.Err.Error()
			m.statusExpiry = time.Now().Add(5 * time.Second)
			return m, nil
		}
		m.artists = msg.Artists
		m.artistIndex = 0
		if len(m.artists) > 0 {
			m.selectedArtist = &m.artists[0]
			return m, m.loadAlbumsCmd(m.artists[0])
		}
		return m, nil

	case AlbumsLoadedMsg:
		if msg.Err != nil {
			m.statusMsg = "Erro ao carregar álbuns: " + msg.Err.Error()
			m.statusExpiry = time.Now().Add(5 * time.Second)
			return m, nil
		}
		m.albums = msg.Albums
		m.albumIndex = 0
		if len(m.albums) > 0 {
			firstAlb := m.albums[0]
			return m, tea.Batch(
				m.loadSongsCmd(firstAlb),
				m.loadCoverCmd(firstAlb.CoverArt),
			)
		}
		return m, nil

	case SongsLoadedMsg:
		if msg.Err != nil {
			m.statusMsg = "Erro ao carregar músicas: " + msg.Err.Error()
			m.statusExpiry = time.Now().Add(5 * time.Second)
			return m, nil
		}
		m.currentAlbum = msg.Album
		m.songs = msg.Songs
		m.songIndex = 0
		return m, nil

	case CoverLoadedMsg:
		m.coverArtPath = msg.FilePath
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKeyPress(msg)
	}

	return m, nil
}

func (m Model) handleKeyPress(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	keyStr := msg.String()

	// If help modal is visible, any key (especially ? or q or esc) closes it
	if m.showHelp {
		if keyStr == "?" || keyStr == "q" || keyStr == "esc" || keyStr == "enter" {
			m.showHelp = false
		}
		return m, nil
	}

	// Search mode typing
	if m.searchMode {
		switch keyStr {
		case "esc":
			m.searchMode = false
			m.searchQuery = ""
		case "enter":
			m.searchMode = false
		case "backspace":
			if len(m.searchQuery) > 0 {
				m.searchQuery = m.searchQuery[:len(m.searchQuery)-1]
			}
		default:
			// If printable character, append to query
			if len(keyStr) == 1 {
				m.searchQuery += keyStr
			}
		}
		return m, nil
	}

	// Normal Vim navigation and control
	switch keyStr {
	case "q":
		// If in albums view in nav panel, q goes back to artists view
		if m.activePanel == PanelNav && m.navView == NavViewAlbums {
			m.navView = NavViewArtists
			return m, nil
		}
		// Otherwise quit program
		return m, tea.Quit

	case "?":
		m.showHelp = true
		return m, nil

	case "/":
		m.searchMode = true
		m.searchQuery = ""
		return m, nil

	case "tab":
		if m.activePanel == PanelNav {
			m.activePanel = PanelContent
		} else {
			m.activePanel = PanelNav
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

	case "j", "down":
		m.moveSelection(1)
		return m, nil

	case "k", "up":
		m.moveSelection(-1)
		return m, nil

	case "g":
		if m.pendingKey == "g" {
			// 'gg': go to first item
			m.pendingKey = ""
			m.moveToFirst()
		} else {
			m.pendingKey = "g"
		}
		return m, nil

	case "G":
		m.pendingKey = ""
		m.moveToLast()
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

	default:
		m.pendingKey = ""
	}

	return m, nil
}

func (m *Model) moveSelection(delta int) {
	if m.activePanel == PanelNav {
		if m.navView == NavViewArtists {
			items := m.filteredArtists()
			if len(items) == 0 {
				return
			}
			m.artistIndex += delta
			if m.artistIndex < 0 {
				m.artistIndex = 0
			}
			if m.artistIndex >= len(items) {
				m.artistIndex = len(items) - 1
			}
		} else {
			items := m.filteredAlbums()
			if len(items) == 0 {
				return
			}
			m.albumIndex += delta
			if m.albumIndex < 0 {
				m.albumIndex = 0
			}
			if m.albumIndex >= len(items) {
				m.albumIndex = len(items) - 1
			}
		}
	} else {
		items := m.filteredSongs()
		if len(items) == 0 {
			return
		}
		m.songIndex += delta
		if m.songIndex < 0 {
			m.songIndex = 0
		}
		if m.songIndex >= len(items) {
			m.songIndex = len(items) - 1
		}
	}
}

func (m *Model) moveToFirst() {
	if m.activePanel == PanelNav {
		if m.navView == NavViewArtists {
			m.artistIndex = 0
		} else {
			m.albumIndex = 0
		}
	} else {
		m.songIndex = 0
	}
}

func (m *Model) moveToLast() {
	if m.activePanel == PanelNav {
		if m.navView == NavViewArtists {
			items := m.filteredArtists()
			if len(items) > 0 {
				m.artistIndex = len(items) - 1
			}
		} else {
			items := m.filteredAlbums()
			if len(items) > 0 {
				m.albumIndex = len(items) - 1
			}
		}
	} else {
		items := m.filteredSongs()
		if len(items) > 0 {
			m.songIndex = len(items) - 1
		}
	}
}

func (m Model) handleBack() (tea.Model, tea.Cmd) {
	if m.activePanel == PanelContent {
		m.activePanel = PanelNav
		return m, nil
	}

	if m.activePanel == PanelNav && m.navView == NavViewAlbums {
		m.navView = NavViewArtists
		return m, nil
	}

	return m, nil
}

func (m Model) handleEnterOrForward() (tea.Model, tea.Cmd) {
	if m.activePanel == PanelNav {
		if m.navView == NavViewArtists {
			items := m.filteredArtists()
			if len(items) > 0 && m.artistIndex >= 0 && m.artistIndex < len(items) {
				artist := items[m.artistIndex]
				m.selectedArtist = &artist
				m.navView = NavViewAlbums
				return m, m.loadAlbumsCmd(artist)
			}
		} else {
			// NavViewAlbums: user selected an album
			items := m.filteredAlbums()
			if len(items) > 0 && m.albumIndex >= 0 && m.albumIndex < len(items) {
				alb := items[m.albumIndex]
				m.currentAlbum = &alb
				m.activePanel = PanelContent
				return m, tea.Batch(
					m.loadSongsCmd(alb),
					m.loadCoverCmd(alb.CoverArt),
				)
			}
		}
	} else {
		// Content panel: play selected song
		items := m.filteredSongs()
		if len(items) > 0 && m.songIndex >= 0 && m.songIndex < len(items) {
			song := items[m.songIndex]
			m.app.PlaySong(song)
			m.playerStatus = m.app.Player.GetStatus()
			m.statusMsg = "Reproduzindo: " + song.Title
			m.statusExpiry = time.Now().Add(3 * time.Second)
		}
	}

	return m, nil
}

func (m Model) handleAddToQueue() (tea.Model, tea.Cmd) {
	if m.activePanel == PanelContent {
		items := m.filteredSongs()
		if len(items) > 0 && m.songIndex >= 0 && m.songIndex < len(items) {
			song := items[m.songIndex]
			m.app.EnqueueSong(song)
			m.playerStatus = m.app.Player.GetStatus()
			m.statusMsg = "Adicionado à fila: " + song.Title
			m.statusExpiry = time.Now().Add(3 * time.Second)
		}
	} else if m.activePanel == PanelNav && m.navView == NavViewAlbums {
		items := m.filteredAlbums()
		if len(items) > 0 && m.albumIndex >= 0 && m.albumIndex < len(items) {
			alb := items[m.albumIndex]
			// Enqueue all songs from this album
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			songs, err := m.app.GetAlbumSongs(ctx, alb.ID)
			if err == nil {
				for _, s := range songs {
					m.app.EnqueueSong(s)
				}
				m.statusMsg = "Álbum adicionado à fila: " + alb.Title
				m.statusExpiry = time.Now().Add(3 * time.Second)
			}
		}
	}
	return m, nil
}

func (m Model) filteredArtists() []subsonic.Artist {
	if m.searchQuery == "" {
		return m.artists
	}
	q := strings.ToLower(m.searchQuery)
	var res []subsonic.Artist
	for _, a := range m.artists {
		if strings.Contains(strings.ToLower(a.Name), q) {
			res = append(res, a)
		}
	}
	return res
}

func (m Model) filteredAlbums() []subsonic.Album {
	if m.searchQuery == "" {
		return m.albums
	}
	q := strings.ToLower(m.searchQuery)
	var res []subsonic.Album
	for _, a := range m.albums {
		if strings.Contains(strings.ToLower(a.Title), q) || strings.Contains(strings.ToLower(a.Artist), q) {
			res = append(res, a)
		}
	}
	return res
}

func (m Model) filteredSongs() []subsonic.Song {
	if m.searchQuery == "" {
		return m.songs
	}
	q := strings.ToLower(m.searchQuery)
	var res []subsonic.Song
	for _, s := range m.songs {
		if strings.Contains(strings.ToLower(s.Title), q) || strings.Contains(strings.ToLower(s.Artist), q) {
			res = append(res, s)
		}
	}
	return res
}
