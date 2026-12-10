package tui

import (
	"fmt"
	"time"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"music/internal/library"
	"music/internal/player"
)

// HitboxType identifies the kind of interactive UI region clicked or hovered.
type HitboxType int

const (
	HitboxNone HitboxType = iota
	HitboxModalHelp
	HitboxSidebarCategory
	HitboxContentItem
	HitboxAlbumTrackItem
	HitboxAlbumPlayBtn
	HitboxAlbumQueueBtn
	HitboxAlbumBackBtn
	HitboxPlayerPlayPause
	HitboxPlayerVolume
	HitboxPlayerProgressBar
)

// Hitbox represents a bounded interactive rectangle on the terminal grid.
type Hitbox struct {
	Type       HitboxType
	X          int
	Y          int
	W          int
	H          int
	Index      int
	listOffset int
}

// MouseState encapsulates tracking for double-click timing, position, and drag gestures.
type MouseState struct {
	LastClickTime time.Time
	LastClickX    int
	LastClickY    int
	lastClickHit  Hitbox
	HoveredType   HitboxType
	HoveredIndex  int
	IsDragging    bool
	DragStartX    int
	DragStartY    int
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// getAlbumCardHeight calculates the exact line height of the album card box.
func (m Model) getAlbumCardHeight() int {
	if m.selectedAlbum == nil {
		return 0
	}
	alb := m.selectedAlbum
	durationStr := library.FormatDuration(alb.Duration)
	_, _, cellCols, cellRows := m.getCoverLayout()

	sidebarWidth := 24
	if m.width < 80 {
		sidebarWidth = 20
	}

	contentWidth := m.width - 2
	if m.sidebarVisible {
		contentWidth = m.width - sidebarWidth - 2
	}
	if contentWidth < 30 {
		contentWidth = 30
	}

	availBoxWidth := contentWidth - 4
	if availBoxWidth < 24 {
		availBoxWidth = 24
	}

	if IsKittySupported() && alb.CoverArtPath != "" && m.width >= 70 && m.height >= 20 {
		availInfoW := contentWidth - cellCols - 6
		if availInfoW < 20 {
			availInfoW = 20
		}
		cardBox := m.coverManager.RenderPlaceholder(cellCols, cellRows, alb.Title, alb.ArtistName, alb.Year, alb.TrackCount, durationStr, availInfoW)
		return lipgloss.Height(cardBox)
	}

	cardBox := TextCoverBox(alb.Title, alb.ArtistName, alb.Year, alb.TrackCount, durationStr, availBoxWidth)
	return lipgloss.Height(cardBox)
}

// resolveHitbox determines which interactive element (if any) is located at coordinate (x, y).
func (m Model) resolveHitbox(x, y int) Hitbox {
	if m.width < 50 || m.height < 12 {
		return Hitbox{Type: HitboxNone}
	}

	if m.showHelp {
		return Hitbox{Type: HitboxModalHelp, X: 0, Y: 0, W: m.width, H: m.height}
	}

	// Do not allow mouse clicks to interfere with command mode or search input
	if m.commandMode || m.searchMode {
		return Hitbox{Type: HitboxNone}
	}

	playerStartY := m.height - 6
	if playerStartY < 0 {
		playerStartY = 0
	}

	// 1. Check Player Bar (rows playerStartY .. m.height-1)
	if y >= playerStartY && y < m.height {
		// Row playerStartY + 2: Play/Pause button and Volume control
		if y == playerStartY+2 {
			if x >= 2 && x <= 16 {
				return Hitbox{Type: HitboxPlayerPlayPause, X: 2, Y: y, W: 15, H: 1}
			}

			volTag := fmt.Sprintf(m.i18n.VolLabel, m.playerStatus.Volume)
			if m.playerStatus.Muted {
				volTag = fmt.Sprintf(m.i18n.VolMuted, m.playerStatus.Volume)
			}
			queueTag := fmt.Sprintf(m.i18n.QueueCount, m.playerStatus.CurrentIndex+1, m.playerStatus.QueueLength)
			if m.playerStatus.QueueLength == 0 {
				queueTag = m.i18n.QueueEmpty
			}
			repeatTag := ""
			if m.playerStatus.Repeat != player.RepeatOff {
				if m.playerStatus.Repeat == player.RepeatOne {
					repeatTag = m.i18n.RepeatTrack
				} else {
					repeatTag = m.i18n.RepeatAll
				}
			}
			shuffleTag := ""
			if m.playerStatus.Shuffle {
				shuffleTag = " | " + m.i18n.ShuffleTag
			}
			metaRight := fmt.Sprintf("%s  │  %s%s%s", volTag, queueTag, repeatTag, shuffleTag)
			metaRightW := lipgloss.Width(metaRight)
			volTagW := lipgloss.Width(volTag)
			metaStartX := m.width - metaRightW - 4
			volEndX := metaStartX + volTagW
			if x >= metaStartX && x <= volEndX {
				mid := metaStartX + volTagW/2
				if x < mid {
					return Hitbox{Type: HitboxPlayerVolume, X: metaStartX, Y: y, W: volTagW, H: 1, Index: -1}
				}
				return Hitbox{Type: HitboxPlayerVolume, X: metaStartX, Y: y, W: volTagW, H: 1, Index: 1}
			}
		}

		// Row playerStartY + 3: Progress Bar
		if y == playerStartY+3 {
			currPosStr := library.FormatDuration(m.playerStatus.Position)
			barStartX := 2 + len(currPosStr) + 1
			progressWidth := m.width - 24
			if progressWidth < 10 {
				progressWidth = 10
			}
			barEndX := barStartX + progressWidth
			if x >= barStartX && x <= barEndX {
				return Hitbox{
					Type: HitboxPlayerProgressBar,
					X:    barStartX,
					Y:    y,
					W:    progressWidth,
					H:    1,
				}
			}
		}

		return Hitbox{Type: HitboxNone}
	}

	// 2. Check Main Area (rows 1 .. playerStartY - 1)
	if y < 1 || y >= playerStartY {
		return Hitbox{Type: HitboxNone}
	}

	sidebarWidth := 24
	if m.width < 80 {
		sidebarWidth = 20
	}

	// Sidebar Hitboxes
	if m.sidebarVisible && x < sidebarWidth {
		if y >= 3 && y < 3+len(CategoryNames()) {
			catIdx := y - 3
			return Hitbox{
				Type:  HitboxSidebarCategory,
				X:     1,
				Y:     y,
				W:     sidebarWidth - 2,
				H:     1,
				Index: catIdx,
			}
		}
		return Hitbox{Type: HitboxNone}
	}

	// Content Panel Hitboxes
	contentStartX := 0
	if m.sidebarVisible {
		contentStartX = sidebarWidth
	}

	if x < contentStartX {
		return Hitbox{Type: HitboxNone}
	}

	// Album Detail View
	if m.selectedAlbum != nil {
		cardH := m.getAlbumCardHeight()
		// Header is at screen row 0, the panel top border at row 1, and
		// breadcrumb/card/tracks header consume cardH+2 rows after that.
		// TracksHeader starts with a deliberate blank line. Account for it so
		// the first visible track maps to index 0 instead of index 1.
		trackListStartY := 5 + cardH

		// Inside album card
		if y >= 3 && y < 3+cardH {
			// Action buttons row (typically row 8 or 9)
			hintsY := 3 + 6
			if cardH <= 7 {
				hintsY = 3 + cardH - 1
			}
			if y == hintsY || y == hintsY-1 {
				_, _, cellCols, _ := m.getCoverLayout()
				infoBoxX := contentStartX + cellCols + 6
				if !IsKittySupported() || m.selectedAlbum.CoverArtPath == "" || m.width < 70 || m.height < 20 {
					infoBoxX = contentStartX + 4
				}
				if x >= infoBoxX {
					relX := x - infoBoxX
					if relX < 18 {
						return Hitbox{Type: HitboxAlbumPlayBtn, X: infoBoxX, Y: y, W: 18, H: 1}
					} else if relX < 38 {
						return Hitbox{Type: HitboxAlbumQueueBtn, X: infoBoxX + 18, Y: y, W: 20, H: 1}
					} else {
						return Hitbox{Type: HitboxAlbumBackBtn, X: infoBoxX + 38, Y: y, W: 16, H: 1}
					}
				}
			}
			return Hitbox{Type: HitboxNone}
		}

		// Inside Album Tracklist
		if y >= trackListStartY {
			rows := contentListHeight(m.mainHeightWithoutInput(), cardH)
			start, end := m.contentWindow(len(m.tracks), rows)
			offset := y - trackListStartY
			clickedIdx := start + offset
			if clickedIdx >= start && clickedIdx < end && clickedIdx < len(m.tracks) {
				return Hitbox{
					Type:       HitboxAlbumTrackItem,
					X:          contentStartX + 1,
					Y:          y,
					W:          m.width - contentStartX - 2,
					H:          1,
					Index:      clickedIdx,
					listOffset: start,
				}
			}
		}
		return Hitbox{Type: HitboxNone}
	}

	// Normal list (Artists, Albums, Tracks, Playlists, Search results, etc.)
	totalItems := m.getContentItemCount()
	if totalItems > 0 && y >= 3 {
		rows := contentListHeight(m.mainHeightWithoutInput(), 0)
		start, end := m.contentWindow(totalItems, rows)
		offset := y - 3
		clickedIdx := start + offset
		if clickedIdx >= start && clickedIdx < end && clickedIdx < totalItems {
			return Hitbox{
				Type:       HitboxContentItem,
				X:          contentStartX + 1,
				Y:          y,
				W:          m.width - contentStartX - 2,
				H:          1,
				Index:      clickedIdx,
				listOffset: start,
			}
		}
	}

	return Hitbox{Type: HitboxNone}
}

// handleMouseClick processes single and double mouse click messages.
func (m Model) handleMouseClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if m.showUnlock {
		return m, nil
	}
	if m.showSettings {
		return m.handleSettingsMouseClick(msg)
	}
	if m.searchMode {
		if msg.Button == tea.MouseLeft && !m.isInsideSearchBar(msg.X, msg.Y) {
			// Match Enter: close the editor while keeping the current query and
			// its results. Do not forward this click to the content underneath.
			m.searchMode = false
		}
		return m, nil
	}
	if m.mouseState.IsDragging {
		m.mouseState.IsDragging = false
		return m, nil
	}

	if msg.Button != tea.MouseLeft {
		return m, nil
	}

	hit := m.resolveHitbox(msg.X, msg.Y)
	now := time.Now()
	isDoubleClick := now.Sub(m.mouseState.LastClickTime) < 400*time.Millisecond &&
		absInt(msg.X-m.mouseState.LastClickX) <= 1 &&
		absInt(msg.Y-m.mouseState.LastClickY) <= 1 &&
		hit.Type == m.mouseState.lastClickHit.Type && hit.Index == m.mouseState.lastClickHit.Index

	if isDoubleClick {
		m.mouseState.LastClickTime = time.Time{}
	} else {
		m.mouseState.LastClickTime = now
	}
	m.mouseState.LastClickX = msg.X
	m.mouseState.LastClickY = msg.Y
	m.mouseState.lastClickHit = hit
	m.mouseState.DragStartX = msg.X
	m.mouseState.DragStartY = msg.Y
	m.mouseState.IsDragging = false

	if m.showHelp {
		m.showHelp = false
		if m.selectedAlbum != nil {
			return m, m.loadAlbumCoverCmd(m.selectedAlbum)
		}
		return m, nil
	}

	if m.commandMode || m.searchMode {
		return m, nil
	}

	switch hit.Type {
	case HitboxSidebarCategory:
		m.sidebarIndex = hit.Index
		m.activeCategory = LibraryCategory(hit.Index)
		m.selectedArtist = nil
		m.selectedAlbum = nil
		m.selectedPlaylist = nil
		m.savedArtistPosition = contentPosition{}
		m.savedAlbumPosition = contentPosition{}
		m.savedPlaylistPosition = contentPosition{}
		m.contentPosition = contentPosition{}
		m.activePanel = PanelContent
		return m, tea.Batch(m.loadCategoryDataCmd(), m.coverManager.ClearCmd())

	case HitboxContentItem:
		m.activePanel = PanelContent
		m.contentIndex = hit.Index
		m.contentOffset = hit.listOffset
		if isDoubleClick {
			return m.handleEnterOrForward()
		}
		return m, nil

	case HitboxAlbumTrackItem:
		m.activePanel = PanelContent
		m.contentIndex = hit.Index
		m.contentOffset = hit.listOffset
		if isDoubleClick {
			if m.selectedAlbum != nil && hit.Index >= 0 && hit.Index < len(m.tracks) {
				t := m.tracks[hit.Index]
				if !t.IsAvailable {
					m.statusMsg = fmt.Sprintf(m.i18n.TrackUnavailable, t.Title)
					return m, nil
				}
				m.app.PlayAlbum(m.selectedAlbum.ID, hit.Index)
				m.statusMsg = fmt.Sprintf(m.i18n.NowPlaying, t.Title)
				m.playerStatus = m.app.Player.GetStatus()
				m.updateCurrentLyrics()
			}
		}
		return m, nil

	case HitboxAlbumPlayBtn:
		m.activePanel = PanelContent
		if m.selectedAlbum != nil && len(m.tracks) > 0 {
			t := m.tracks[0]
			if !t.IsAvailable {
				m.statusMsg = fmt.Sprintf(m.i18n.TrackUnavailable, t.Title)
				return m, nil
			}
			m.app.PlayAlbum(m.selectedAlbum.ID, 0)
			m.statusMsg = fmt.Sprintf(m.i18n.NowPlaying, t.Title)
			m.playerStatus = m.app.Player.GetStatus()
			m.updateCurrentLyrics()
		}
		return m, nil

	case HitboxAlbumQueueBtn:
		m.activePanel = PanelContent
		return m.handleAddToQueue()

	case HitboxAlbumBackBtn:
		return m.handleBack()

	case HitboxPlayerPlayPause:
		m.app.Player.TogglePause()
		m.playerStatus = m.app.Player.GetStatus()
		m.updateCurrentLyrics()
		return m, nil

	case HitboxPlayerVolume:
		if hit.Index < 0 {
			m.app.Player.VolumeDown()
		} else {
			m.app.Player.VolumeUp()
		}
		m.playerStatus = m.app.Player.GetStatus()
		return m, nil

	case HitboxPlayerProgressBar:
		if m.playerStatus.Duration > 0 && hit.W > 0 {
			fraction := float64(msg.X-hit.X) / float64(hit.W)
			if fraction < 0 {
				fraction = 0
			}
			if fraction > 1 {
				fraction = 1
			}
			targetSec := fraction * m.playerStatus.Duration
			m.app.Player.SeekAbsolute(targetSec)
			m.playerStatus = m.app.Player.GetStatus()
			m.updateCurrentLyrics()
		}
		return m, nil
	}

	return m, nil
}

func (m Model) isInsideSearchBar(x, y int) bool {
	if x < 0 || x >= m.width || y < 0 || y >= m.height {
		return false
	}
	searchHeight := lipgloss.Height(m.renderSearchBar())
	playerHeight := lipgloss.Height(m.renderPlayer())
	searchStartY := m.height - playerHeight - searchHeight
	return y >= searchStartY && y < searchStartY+searchHeight
}

// handleMouseWheel processes mouse wheel scroll events across panels.
func (m Model) handleMouseWheel(msg tea.MouseWheelMsg) (tea.Model, tea.Cmd) {
	if m.showUnlock {
		return m, nil
	}
	if m.showSettings && m.settings != nil {
		if msg.Button == tea.MouseWheelUp {
			m.settings.moveFocus(-1)
		} else if msg.Button == tea.MouseWheelDown {
			m.settings.moveFocus(1)
		}
		return m, nil
	}
	playerStartY := m.height - 6
	if m.height >= 0 && msg.Y >= playerStartY {
		if msg.Button == tea.MouseWheelUp {
			m.app.Player.VolumeUp()
		} else if msg.Button == tea.MouseWheelDown {
			m.app.Player.VolumeDown()
		}
		m.playerStatus = m.app.Player.GetStatus()
		return m, nil
	}

	sidebarWidth := 24
	if m.width < 80 {
		sidebarWidth = 20
	}

	// Wheel on sidebar moves sidebarIndex without disturbing content view
	if m.sidebarVisible && msg.X < sidebarWidth && msg.Y >= 1 && msg.Y < playerStartY {
		if msg.Button == tea.MouseWheelUp {
			m.sidebarIndex--
			if m.sidebarIndex < 0 {
				m.sidebarIndex = 0
			}
		} else if msg.Button == tea.MouseWheelDown {
			m.sidebarIndex++
			if m.sidebarIndex >= len(CategoryNames()) {
				m.sidebarIndex = len(CategoryNames()) - 1
			}
		}
		return m, nil
	}

	// Wheel on content panel scrolls content list
	contentStartX := 0
	if m.sidebarVisible {
		contentStartX = sidebarWidth
	}
	if msg.X >= contentStartX && msg.Y >= 1 && msg.Y < playerStartY {
		m.activePanel = PanelContent
		m.mouseState.LastClickTime = time.Time{}
		if msg.Button == tea.MouseWheelUp {
			m.moveContentSelection(-3, true)
		} else if msg.Button == tea.MouseWheelDown {
			m.moveContentSelection(3, true)
		}
		return m, nil
	}

	return m, nil
}

// handleMouseMotion detects dragging gestures and flags IsDragging to avoid accidental seeks or clicks.
func (m Model) handleMouseMotion(msg tea.MouseMotionMsg) (tea.Model, tea.Cmd) {
	if msg.Button == tea.MouseLeft {
		dx := absInt(msg.X - m.mouseState.DragStartX)
		dy := absInt(msg.Y - m.mouseState.DragStartY)
		if dx > 1 || dy > 1 {
			m.mouseState.IsDragging = true
		}
		return m, nil
	}

	m.mouseState.HoveredType = HitboxNone
	m.mouseState.HoveredIndex = -1
	hit := m.resolveHitbox(msg.X, msg.Y)
	if hit.Type == HitboxSidebarCategory || hit.Type == HitboxContentItem || hit.Type == HitboxAlbumTrackItem {
		m.mouseState.HoveredType = hit.Type
		m.mouseState.HoveredIndex = hit.Index
	}
	return m, nil
}

func (m Model) contentItemHovered(index int) bool {
	hitboxType := HitboxContentItem
	if m.selectedAlbum != nil {
		hitboxType = HitboxAlbumTrackItem
	}
	return m.mouseState.HoveredType == hitboxType && m.mouseState.HoveredIndex == index
}

// handleMouseRelease resets drag state when button is released.
func (m Model) handleMouseRelease(msg tea.MouseReleaseMsg) (tea.Model, tea.Cmd) {
	m.mouseState.IsDragging = false
	return m, nil
}
