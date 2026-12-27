package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"music/internal/i18n"
	"music/internal/library"
)

// HitboxType identifies the kind of interactive UI region clicked or hovered.
type HitboxType int

const (
	HitboxNone HitboxType = iota
	HitboxModalHelp
	HitboxModalNotifications
	HitboxSidebarCategory
	HitboxContentItem
	HitboxAlbumTrackItem
	HitboxAlbumPlayBtn
	HitboxAlbumQueueBtn
	HitboxAlbumFavoriteBtn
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

type albumCardHintLayout struct {
	hitboxType HitboxType
	startX     int
	width      int
}

func (m Model) albumCardHintLayouts() (infoBoxX int, hintsY int, layouts []albumCardHintLayout) {
	if m.selectedAlbum == nil || !IsKittySupported() || m.selectedAlbum.CoverArtPath == "" || m.width < 70 || m.height < 20 {
		return 0, 0, nil
	}

	contentStartX := 0
	if m.sidebarVisible {
		contentStartX = sidebarWidthFor(m.width)
	}
	_, _, cellCols, _ := m.getCoverLayout()
	infoBoxX = contentStartX + cellCols + 6
	hintsY = 3 + 5

	availInfoW := contentWidthFor(m.width, m.sidebarVisible) - cellCols - 6
	if availInfoW < 20 {
		availInfoW = 20
	}
	visibleW := max(0, availInfoW-2)

	msg := m.i18n
	if msg == nil {
		msg = i18n.T()
	}
	rawHints := msg.CardHintsFull
	if availInfoW < 50 {
		rawHints = msg.CardHintsShort
	}

	buttonTypes := []HitboxType{
		HitboxAlbumPlayBtn,
		HitboxAlbumQueueBtn,
		HitboxAlbumFavoriteBtn,
		HitboxAlbumBackBtn,
	}
	parts := strings.Split(rawHints, "  ")
	curX := 0
	for i, part := range parts {
		if i >= len(buttonTypes) || curX >= visibleW {
			break
		}
		partW := lipgloss.Width(part)
		w := min(partW, visibleW-curX)
		if w > 0 {
			layouts = append(layouts, albumCardHintLayout{
				hitboxType: buttonTypes[i],
				startX:     curX,
				width:      w,
			})
		}
		curX += partW + 2
	}
	return infoBoxX, hintsY, layouts
}

// resolveHitbox determines which interactive element (if any) is located at coordinate (x, y).
func (m Model) resolveHitbox(x, y int) Hitbox {
	if m.width < 50 || m.height < 12 {
		return Hitbox{Type: HitboxNone}
	}

	if m.showHelp {
		return Hitbox{Type: HitboxModalHelp, X: 0, Y: 0, W: m.width, H: m.height}
	}
	if m.showNotifications {
		return Hitbox{Type: HitboxModalNotifications, X: 0, Y: 0, W: m.width, H: m.height}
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

			scrobbled := m.app != nil && m.app.IsCurrentTrackScrobbled()
			volTag, metaRight := playerMetaRight(m.playerStatus, m.i18n, scrobbled)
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

	sidebarWidth := sidebarWidthFor(m.width)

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
			if infoBoxX, hintsY, layouts := m.albumCardHintLayouts(); len(layouts) > 0 && y == hintsY && x >= infoBoxX {
				relX := x - infoBoxX
				for _, btn := range layouts {
					if relX >= btn.startX && relX < btn.startX+btn.width {
						return Hitbox{Type: btn.hitboxType, X: infoBoxX + btn.startX, Y: y, W: btn.width, H: 1}
					}
				}
			}
			return Hitbox{Type: HitboxNone}
		}

		// Inside Album Tracklist
		if y >= trackListStartY {
			rows := m.currentContentListHeight(m.mainHeightWithoutInput(), cardH)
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

	// Normal list (Artists, Albums, Tracks, Playlists, Favorites Menu, Search results, etc.)
	listStartY := 3
	totalItems := m.getContentItemCount()
	if totalItems > 0 && y >= listStartY {
		rows := m.currentContentListHeight(m.mainHeightWithoutInput(), 0)
		start, end := m.contentWindow(totalItems, rows)
		offset := y - listStartY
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
	if m.showNotifications {
		m.showNotifications = false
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
		return m, m.switchCategory(LibraryCategory(hit.Index))

	case HitboxContentItem:
		m.activePanel = PanelContent
		m.contentIndex = hit.Index
		m.contentOffset = hit.listOffset
		if m.currentContentListKind() == contentListFavoritesMenu {
			m.mouseState.LastClickTime = time.Time{}
			return m.handleEnterOrForward()
		}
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

	case HitboxAlbumFavoriteBtn:
		m.activePanel = PanelContent
		return m.handleToggleDetailFavorite()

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
	if m.showUnlock || m.showHelp || m.showNotifications || m.commandMode || m.searchMode {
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

	sidebarWidth := sidebarWidthFor(m.width)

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
