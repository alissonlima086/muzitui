package tui

import (
	"fmt"
	"regexp"
	"strings"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"music/internal/i18n"
	"music/internal/library"
	"music/internal/player"
)

var ansiSequence = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)

// View renders the terminal user interface according to Bubble Tea v2 specifications.
func (m Model) View() tea.View {
	if m.i18n == nil {
		m.i18n = i18n.T()
	}

	if m.width == 0 || m.height == 0 {
		v := tea.NewView(m.i18n.StartingPlayer)
		v.AltScreen = true
		return v
	}
	if m.width < 50 || m.height < 12 {
		body := fmt.Sprintf("%s\n\n%d×%d\n%s", m.i18n.TerminalTooSmall, m.width, m.height, m.i18n.TerminalSizeHint)
		body = lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, body)
		if m.app != nil && m.app.Config != nil && m.app.Config.NoColor {
			body = ansiSequence.ReplaceAllString(body, "")
		}
		v := tea.NewView(body)
		v.AltScreen = true
		return v
	}
	if m.showSettings {
		v := tea.NewView(m.renderSettings())
		v.AltScreen = true
		v.MouseMode = tea.MouseModeCellMotion
		return v
	}

	headerView := m.renderHeader()
	playerView := m.renderPlayer()

	headerHeight := lipgloss.Height(headerView)
	playerHeight := lipgloss.Height(playerView)

	inputHeight := 0
	var inputView string
	if m.commandMode {
		inputView = m.renderCommandBar()
		inputHeight = lipgloss.Height(inputView)
	} else if m.searchMode {
		inputView = m.renderSearchBar()
		inputHeight = lipgloss.Height(inputView)
	}

	mainHeight := m.height - headerHeight - playerHeight - inputHeight
	if mainHeight < 6 {
		mainHeight = 6
	}

	var mainView string
	if m.sidebarVisible {
		sidebarWidth := 24
		if m.width < 80 {
			sidebarWidth = 20
		}
		contentWidth := m.width - sidebarWidth - 2
		if contentWidth < 30 {
			contentWidth = 30
		}

		sidePanel := m.renderSidebar(sidebarWidth, mainHeight)
		contentPanel := m.renderContent(contentWidth, mainHeight)
		mainView = lipgloss.JoinHorizontal(lipgloss.Top, sidePanel, contentPanel)
	} else {
		contentWidth := m.width - 2
		mainView = m.renderContent(contentWidth, mainHeight)
	}

	var fullScreen string
	if inputView != "" {
		fullScreen = lipgloss.JoinVertical(lipgloss.Left, headerView, mainView, inputView, playerView)
	} else {
		fullScreen = lipgloss.JoinVertical(lipgloss.Left, headerView, mainView, playerView)
	}

	if m.showUnlock {
		fullScreen = m.renderUnlockModal()
	} else if m.showHelp {
		fullScreen = m.renderHelpModal(fullScreen)
	} else if m.showNotifications {
		fullScreen = m.renderNotificationsModal()
	}
	if m.app != nil && m.app.Config != nil && m.app.Config.NoColor {
		fullScreen = ansiSequence.ReplaceAllString(fullScreen, "")
	}

	v := tea.NewView(fullScreen)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeAllMotion
	return v
}

func (m Model) renderNotificationsModal() string {
	lines := []string{m.i18n.NotificationsTitle, ""}
	start := 0
	maxItems := max(1, m.height-8)
	if len(m.notifications) > maxItems {
		start = len(m.notifications) - maxItems
	}
	if len(m.notifications) == 0 {
		lines = append(lines, m.i18n.NotificationsEmpty)
	} else {
		for _, item := range m.notifications[start:] {
			lines = append(lines, fmt.Sprintf("%s  %s", item.At.Format("15:04:05"), truncateString(displayText(item.Message), max(20, m.width-16))))
		}
	}
	lines = append(lines, "", m.i18n.HelpModalFooter)
	modal := HelpModalStyle.Render(strings.Join(lines, "\n"))
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, modal, lipgloss.WithWhitespaceChars(" "))
}

func (m Model) renderHeader() string {
	if m.i18n == nil {
		m.i18n = i18n.T()
	}
	title := AppTitleStyle.Render(m.i18n.AppTitle)

	if m.playerStatus.State != player.StatePlaying || m.playerStatus.CurrentTrack == nil {
		return title
	}

	statusText := "● " + fmt.Sprintf(m.i18n.NowPlaying, displayText(m.playerStatus.CurrentTrack.Title))
	maxStatusWidth := m.width - lipgloss.Width(title) - 1
	if maxStatusWidth < 1 {
		maxStatusWidth = 1
	}
	statusText = truncateString(statusText, maxStatusWidth)
	statusTag := StatusTagStyle.Render(statusText)

	gap := m.width - lipgloss.Width(title) - lipgloss.Width(statusTag) - 2
	if gap < 1 {
		gap = 1
	}

	return lipgloss.JoinHorizontal(lipgloss.Center, title, strings.Repeat(" ", gap), statusTag)
}

func (m Model) renderSidebar(width, height int) string {
	if m.i18n == nil {
		m.i18n = i18n.T()
	}
	var lines []string
	lines = append(lines, SubtitleStyle.Render(m.i18n.LibraryHeader))

	for i, name := range CategoryNames() {
		prefix := "  "
		lineText := name
		if i == m.sidebarIndex && m.activePanel == PanelSidebar {
			prefix = "▶ "
			lines = append(lines, SidebarCategoryActive.Render(prefix+truncateString(lineText, width-6)))
		} else if LibraryCategory(i) == m.activeCategory {
			prefix = "• "
			lines = append(lines, SelectedItemStyle.Render(prefix+truncateString(lineText, width-6)))
		} else if m.mouseState.HoveredType == HitboxSidebarCategory && m.mouseState.HoveredIndex == i {
			lines = append(lines, HoveredItemStyle.Render(prefix+truncateString(lineText, width-6)))
		} else {
			lines = append(lines, SidebarCategoryNormal.Render(prefix+truncateString(lineText, width-6)))
		}
	}

	maxInnerLines := height - 2
	if maxInnerLines < 1 {
		maxInnerLines = 1
	}
	if len(lines) > maxInnerLines {
		lines = lines[:maxInnerLines]
	}

	content := strings.Join(lines, "\n")
	style := InactivePanelStyle
	if m.activePanel == PanelSidebar {
		style = ActivePanelStyle
	}

	return style.
		Width(width).
		Height(height).
		Render(content)
}

func (m Model) renderContent(width, height int) string {
	var sections []string

	// Header breadcrumb
	breadcrumb := displayText(m.buildBreadcrumb())
	sections = append(sections, SubtitleStyle.Render(fmt.Sprintf("── %s ──", breadcrumb)))

	// Check if viewing Album Detail (selectedAlbum != nil)
	if m.selectedAlbum != nil {
		alb := m.selectedAlbum
		var cardBox string
		durationStr := library.FormatDuration(alb.Duration)
		_, _, cellCols, cellRows := m.getCoverLayout()

		availBoxWidth := width - 4
		if availBoxWidth < 24 {
			availBoxWidth = 24
		}

		if IsKittySupported() && alb.CoverArtPath != "" && m.width >= 70 && m.height >= 20 {
			availInfoW := width - cellCols - 6
			if availInfoW < 20 {
				availInfoW = 20
			}
			cardBox = m.coverManager.RenderPlaceholder(cellCols, cellRows, alb.Title, alb.ArtistName, alb.Year, alb.TrackCount, durationStr, availInfoW)
		} else {
			cardBox = TextCoverBox(alb.Title, alb.ArtistName, alb.Year, alb.TrackCount, durationStr, availBoxWidth)
		}

		sections = append(sections, cardBox)
		sections = append(sections, SubtitleStyle.Render(fmt.Sprintf(m.i18n.TracksHeader, len(m.tracks))))

		availableH := contentListHeight(height, lipgloss.Height(cardBox))

		sections = append(sections, m.renderTrackList(m.tracks, width, availableH))
	} else if len(m.searchResults) > 0 {
		sections = append(sections, m.renderSearchResults(width, contentListHeight(height, 0)))
	} else {
		// Category views
		availableH := contentListHeight(height, 0)

		switch m.activeCategory {
		case CategoryArtists:
			if m.selectedArtist != nil {
				sections = append(sections, m.renderAlbumList(m.albums, width, availableH))
			} else {
				sections = append(sections, m.renderArtistList(width, availableH))
			}
		case CategoryAlbums, CategorySingles:
			sections = append(sections, m.renderAlbumList(m.albums, width, availableH))
		case CategoryTracks, CategoryFavorites, CategoryMostPlayed, CategoryQueue:
			sections = append(sections, m.renderTrackList(m.tracks, width, availableH))
		case CategoryPlaylists:
			if m.selectedPlaylist != nil {
				sections = append(sections, m.renderTrackList(m.tracks, width, availableH))
			} else {
				sections = append(sections, m.renderPlaylistList(width, availableH))
			}
		}
	}

	rawContent := strings.Join(sections, "\n")
	contentLines := strings.Split(rawContent, "\n")
	maxInnerLines := height - 2
	if maxInnerLines < 1 {
		maxInnerLines = 1
	}
	if len(contentLines) > maxInnerLines {
		contentLines = contentLines[:maxInnerLines]
	}
	content := strings.Join(contentLines, "\n")

	style := InactivePanelStyle
	if m.activePanel == PanelContent {
		style = ActivePanelStyle
	}

	return style.
		Width(width).
		Height(height).
		Render(content)
}

func (m Model) buildBreadcrumb() string {
	if len(m.searchResults) > 0 {
		return fmt.Sprintf(m.i18n.SearchResults, len(m.searchResults))
	}

	names := CategoryNames()
	cat := ""
	if int(m.activeCategory) >= 0 && int(m.activeCategory) < len(names) {
		cat = names[m.activeCategory]
	}
	if m.selectedArtist != nil {
		if m.selectedAlbum != nil {
			return fmt.Sprintf("%s > %s > %s", cat, m.selectedArtist.Name, m.selectedAlbum.Title)
		}
		return fmt.Sprintf("%s > %s", cat, m.selectedArtist.Name)
	}
	if m.selectedAlbum != nil {
		return fmt.Sprintf("%s > %s", cat, m.selectedAlbum.Title)
	}
	if m.selectedPlaylist != nil {
		return fmt.Sprintf("%s > %s", cat, m.selectedPlaylist.Name)
	}
	return cat
}

func (m Model) renderArtistList(width, height int) string {
	if len(m.artists) == 0 {
		return NormalItemStyle.Render(m.i18n.EmptyArtists)
	}

	maxTextWidth := width - 8
	if maxTextWidth < 10 {
		maxTextWidth = 10
	}

	var lines []string
	start, end := m.contentWindow(len(m.artists), height)
	for i := start; i < end; i++ {
		a := m.artists[i]
		prefix := "  "
		meta := m.i18n.FormatArtistMeta(a.AlbumCount, a.TrackCount)
		nameWidth := width - 35
		if nameWidth < 15 {
			nameWidth = 15
		}
		lineText := fmt.Sprintf("%s %s", padToWidth(truncateToWidth(displayText(a.Name), nameWidth), nameWidth), meta)
		lineText = truncateToWidth(lineText, maxTextWidth)

		if i == m.contentIndex && m.activePanel == PanelContent {
			prefix = "▶ "
			lines = append(lines, SelectedItemStyle.Render(prefix+lineText))
		} else if m.contentItemHovered(i) {
			lines = append(lines, HoveredItemStyle.Render(prefix+lineText))
		} else {
			lines = append(lines, NormalItemStyle.Render(prefix+lineText))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderAlbumList(albums []library.Album, width, height int) string {
	if len(albums) == 0 {
		return NormalItemStyle.Render(m.i18n.EmptyAlbums)
	}

	maxTextWidth := width - 8
	if maxTextWidth < 10 {
		maxTextWidth = 10
	}

	var lines []string
	start, end := m.contentWindow(len(albums), height)
	for i := start; i < end; i++ {
		alb := albums[i]
		prefix := "  "
		yearStr := ""
		if alb.Year > 0 {
			yearStr = fmt.Sprintf(" [%d]", alb.Year)
		}
		titleWidth := width - 45
		if titleWidth < 15 {
			titleWidth = 15
		}
		titleStr := padToWidth(truncateToWidth(displayText(alb.Title)+yearStr, titleWidth), titleWidth)
		artistStr := padToWidth(truncateToWidth(displayText(alb.ArtistName), 20), 20)
		meta := m.i18n.FormatAlbumMeta(artistStr, alb.TrackCount)
		lineText := fmt.Sprintf("%s  %s", titleStr, meta)
		lineText = truncateToWidth(lineText, maxTextWidth)

		if i == m.contentIndex && m.activePanel == PanelContent {
			prefix = "▶ "
			lines = append(lines, SelectedItemStyle.Render(prefix+lineText))
		} else if m.contentItemHovered(i) {
			lines = append(lines, HoveredItemStyle.Render(prefix+lineText))
		} else {
			lines = append(lines, NormalItemStyle.Render(prefix+lineText))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderTrackList(tracks []library.Track, width, height int) string {
	if len(tracks) == 0 {
		if m.activeCategory == CategoryMostPlayed {
			return NormalItemStyle.Render(m.i18n.EmptyMostPlayed)
		}
		return NormalItemStyle.Render(m.i18n.EmptyTracks)
	}

	maxTextWidth := width - 8
	if maxTextWidth < 10 {
		maxTextWidth = 10
	}

	var lines []string
	start, end := m.contentWindow(len(tracks), height)
	for i := start; i < end; i++ {
		t := tracks[i]
		prefix := "  "
		isPlaying := m.playerStatus.CurrentTrack != nil && m.playerStatus.CurrentTrack.ID == t.ID
		isHovered := m.contentItemHovered(i)

		trackNum := fmt.Sprintf("%02d.", t.TrackNumber)
		if t.TrackNumber == 0 || m.activeCategory == CategoryMostPlayed {
			trackNum = fmt.Sprintf("%02d.", i+1)
		}

		durStr := library.FormatDuration(t.Duration)
		titleWidth := width - 44
		if m.activeCategory == CategoryMostPlayed && t.PlayCount > 0 {
			titleWidth -= 7
		}
		if titleWidth < 15 {
			titleWidth = 15
		}

		trackNumStr := padToWidth(trackNum, 4)
		favStr := " "
		if m.isFavorite(t.ID) {
			favStr = lipgloss.NewStyle().Foreground(ColorDanger).Bold(true).Render("♥")
		}
		title := displayText(t.Title)
		if !t.IsAvailable {
			title = fmt.Sprintf("%s %s", title, m.i18n.TagUnavailable)
		}
		titleStr := padToWidth(truncateToWidth(title, titleWidth), titleWidth)
		artistStr := padToWidth(truncateToWidth(displayText(t.ArtistName), 20), 20)

		var row string
		if m.activeCategory == CategoryMostPlayed && t.PlayCount > 0 {
			countTag := lipgloss.NewStyle().Foreground(ColorMuted).Render(fmt.Sprintf("[%dx]", t.PlayCount))
			row = fmt.Sprintf("%s %s %s  %s %s %s", trackNumStr, favStr, titleStr, artistStr, countTag, durStr)
		} else {
			row = fmt.Sprintf("%s %s %s  %s %s", trackNumStr, favStr, titleStr, artistStr, durStr)
		}
		row = truncateToWidth(row, maxTextWidth)

		if !t.IsAvailable {
			if i == m.contentIndex && m.activePanel == PanelContent {
				prefix = "▶ "
				lines = append(lines, SelectedItemStyle.Foreground(ColorMuted).Render(prefix+row))
			} else if isHovered {
				lines = append(lines, HoveredItemStyle.Foreground(ColorMuted).Render(prefix+row))
			} else {
				lines = append(lines, NormalItemStyle.Foreground(ColorMuted).Render(prefix+row))
			}
		} else if isPlaying {
			prefix = "♫ "
			if i == m.contentIndex && m.activePanel == PanelContent {
				lines = append(lines, PlayingItemStyle.Background(ColorHighlight).Render(prefix+row))
			} else if isHovered {
				lines = append(lines, PlayingItemStyle.Background(ColorBorder).Render(prefix+row))
			} else {
				lines = append(lines, PlayingItemStyle.Render(prefix+row))
			}
		} else if i == m.contentIndex && m.activePanel == PanelContent {
			prefix = "▶ "
			lines = append(lines, SelectedItemStyle.Render(prefix+row))
		} else if isHovered {
			lines = append(lines, HoveredItemStyle.Render(prefix+row))
		} else {
			lines = append(lines, NormalItemStyle.Render(prefix+row))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderPlaylistList(width, height int) string {
	if len(m.playlists) == 0 {
		return NormalItemStyle.Render(m.i18n.EmptyPlaylists)
	}

	maxTextWidth := width - 8
	if maxTextWidth < 10 {
		maxTextWidth = 10
	}

	var lines []string
	start, end := m.contentWindow(len(m.playlists), height)
	for i := start; i < end; i++ {
		pl := m.playlists[i]
		prefix := "  "
		nameWidth := width - 25
		if nameWidth < 15 {
			nameWidth = 15
		}
		lineText := fmt.Sprintf("%s %s", padToWidth(truncateToWidth(displayText(pl.Name), nameWidth), nameWidth), m.i18n.FormatPlaylistMeta(pl.TrackCount))
		lineText = truncateToWidth(lineText, maxTextWidth)
		if i == m.contentIndex && m.activePanel == PanelContent {
			prefix = "▶ "
			lines = append(lines, SelectedItemStyle.Render(prefix+lineText))
		} else if m.contentItemHovered(i) {
			lines = append(lines, HoveredItemStyle.Render(prefix+lineText))
		} else {
			lines = append(lines, NormalItemStyle.Render(prefix+lineText))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderSearchResults(width, height int) string {
	var lines []string
	start, end := m.contentWindow(len(m.searchResults), height)
	maxTextWidth := width - 8
	if maxTextWidth < 10 {
		maxTextWidth = 10
	}
	for i := start; i < end; i++ {
		r := m.searchResults[i]
		prefix := "  "
		tagText := fmt.Sprintf("[%s]", strings.ToUpper(r.EntityType))
		switch r.EntityType {
		case "artist":
			tagText = m.i18n.TagArtist
		case "album":
			tagText = m.i18n.TagAlbum
		case "track":
			tagText = m.i18n.TagTrack
		case "playlist":
			tagText = m.i18n.TagPlaylist
		}
		tag := padToWidth(displayText(tagText), 10)
		titleStr := padToWidth(truncateToWidth(displayText(r.Title), 30), 30)

		subtitle := r.Subtitle
		if r.Artist != nil {
			subtitle = fmt.Sprintf("%s • %s", m.i18n.LabelArtist, m.i18n.FormatArtistMeta(r.Artist.AlbumCount, r.Artist.TrackCount))
		} else if r.Album != nil {
			yearStr := ""
			if r.Album.Year > 0 {
				yearStr = fmt.Sprintf(" (%d)", r.Album.Year)
			}
			subtitle = fmt.Sprintf("%s • %s%s", m.i18n.LabelAlbum, r.Album.ArtistName, yearStr)
		} else if r.Track != nil {
			durStr := library.FormatDuration(r.Track.Duration)
			if !r.Track.IsAvailable {
				durStr = m.i18n.TagUnavailable
			}
			subtitle = fmt.Sprintf("%s • %s — %s (%s)", m.i18n.LabelTrack, r.Track.ArtistName, r.Track.AlbumTitle, durStr)
		} else if r.Playlist != nil {
			subtitle = fmt.Sprintf("%s • %s", m.i18n.LabelPlaylist, m.i18n.FormatPlaylistMeta(r.Playlist.TrackCount))
		}

		lineText := fmt.Sprintf("%s %s %s", tag, titleStr, displayText(subtitle))

		if r.Track != nil && !r.Track.IsAvailable {
			if i == m.contentIndex && m.activePanel == PanelContent {
				prefix = "▶ "
				lines = append(lines, SelectedItemStyle.Foreground(ColorMuted).Render(prefix+truncateToWidth(lineText, maxTextWidth)))
			} else if m.contentItemHovered(i) {
				lines = append(lines, HoveredItemStyle.Foreground(ColorMuted).Render(prefix+truncateToWidth(lineText, maxTextWidth)))
			} else {
				lines = append(lines, NormalItemStyle.Foreground(ColorMuted).Render(prefix+truncateToWidth(lineText, maxTextWidth)))
			}
		} else if i == m.contentIndex && m.activePanel == PanelContent {
			prefix = "▶ "
			lines = append(lines, SelectedItemStyle.Render(prefix+truncateToWidth(lineText, maxTextWidth)))
		} else if m.contentItemHovered(i) {
			lines = append(lines, HoveredItemStyle.Render(prefix+truncateToWidth(lineText, maxTextWidth)))
		} else {
			lines = append(lines, NormalItemStyle.Render(prefix+truncateToWidth(lineText, maxTextWidth)))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderPlayer() string {
	st := m.playerStatus

	var stateIcon string
	switch st.State {
	case player.StatePlaying:
		stateIcon = PlayerPlayingTag.Render(m.i18n.PlayingTag)
	case player.StatePaused:
		stateIcon = PlayerPausedTag.Render(m.i18n.PausedTag)
	default:
		stateIcon = PlayerStoppedTag.Render(m.i18n.StoppedTag)
	}

	var trackInfo string
	if st.CurrentTrack != nil {
		t := st.CurrentTrack
		favTag := ""
		if m.isFavorite(t.ID) {
			favTag = lipgloss.NewStyle().Foreground(ColorDanger).Bold(true).Render(" ♥")
		}
		trackInfo = fmt.Sprintf("%s — %s (%s)%s", displayText(t.Title), displayText(t.ArtistName), displayText(t.AlbumTitle), favTag)
	} else {
		trackInfo = m.i18n.NoTrackPlaying
	}

	var volTag string
	if st.Muted {
		volTag = fmt.Sprintf(m.i18n.VolMuted, st.Volume)
	} else {
		volTag = fmt.Sprintf(m.i18n.VolLabel, st.Volume)
	}
	queueTag := fmt.Sprintf(m.i18n.QueueCount, st.CurrentIndex+1, st.QueueLength)
	if st.QueueLength == 0 {
		queueTag = m.i18n.QueueEmpty
	}

	repeatTag := ""
	if st.Repeat == player.RepeatOne {
		repeatTag = " | " + m.i18n.RepeatTrack
	} else if st.Repeat == player.RepeatAll {
		repeatTag = " | " + m.i18n.RepeatAll
	}
	shuffleTag := ""
	if st.Shuffle {
		shuffleTag = " | " + m.i18n.ShuffleTag
	}

	lbTag := ""
	if m.app.ListenBrainz != nil && m.app.ListenBrainz.IsScrobbled() {
		lbTag = " | " + lipgloss.NewStyle().Foreground(ColorPrimary).Render("[LB ✓]")
	}

	metaRight := fmt.Sprintf("%s  │  %s%s%s%s", volTag, queueTag, repeatTag, shuffleTag, lbTag)

	availW := m.width - 6
	if availW < 20 {
		availW = 20
	}
	maxTrackInfoW := availW - lipgloss.Width(metaRight) - lipgloss.Width(stateIcon) - 4
	if maxTrackInfoW < 10 {
		maxTrackInfoW = 10
	}
	line1Left := fmt.Sprintf("%s  %s", stateIcon, truncateString(trackInfo, maxTrackInfoW))
	gap := availW - lipgloss.Width(line1Left) - lipgloss.Width(metaRight)
	if gap < 1 {
		gap = 1
	}
	line1 := lipgloss.JoinHorizontal(lipgloss.Center, line1Left, strings.Repeat(" ", gap), metaRight)

	// Synchronized Lyrics (fixed position above track info and controls)
	maxW := m.width - 4
	if maxW < 10 {
		maxW = 10
	}

	var lyricView string
	var lyricLine string
	if m.currentLyrics != nil && st.State != player.StateStopped {
		lead := m.lyricsLeadOffset
		if lead == 0 {
			lead = 0.30
		}
		lyricLine = m.currentLyrics.CurrentLineWithLead(st.Position, lead)
	}
	if lyricLine == "" && st.SubText != "" && st.State != player.StateStopped {
		lyricLine = st.SubText
	}

	lyricLine = displayText(lyricLine)
	if lyricLine != "" {
		lyricView = LyricStyle.
			Width(maxW).
			Align(lipgloss.Center).
			Render(truncateString(lyricLine, maxW))
	} else {
		lyricView = strings.Repeat(" ", maxW)
	}

	// Progress bar
	currPosStr := library.FormatDuration(st.Position)
	durStr := library.FormatDuration(st.Duration)

	progressWidth := m.width - 24
	if progressWidth < 10 {
		progressWidth = 10
	}

	var filled int
	if st.Duration > 0 {
		filled = int((st.Position / st.Duration) * float64(progressWidth))
		if filled > progressWidth {
			filled = progressWidth
		}
	}

	barFilled := strings.Repeat("━", filled)
	barEmpty := strings.Repeat("─", progressWidth-filled)
	progressBar := fmt.Sprintf("%s %s●%s %s", currPosStr, ProgressBarFilled.Render(barFilled), ProgressBarEmpty.Render(barEmpty), durStr)

	// Bottom hints
	hints := SubtitleStyle.Render(m.i18n.FooterShortcuts)

	var playerLines []string
	playerLines = append(playerLines, lyricView)
	playerLines = append(playerLines, line1)
	playerLines = append(playerLines, progressBar, hints)

	content := lipgloss.JoinVertical(lipgloss.Left, playerLines...)

	return PlayerBarStyle.
		Width(m.width - 2).
		Render(content)
}

func (m Model) renderCommandBar() string {
	prompt := StatusScanningStyle.Render(":")
	cmd := NormalItemStyle.Bold(true).Render(displayText(m.commandBuffer) + "█")
	hint := SubtitleStyle.Render(m.i18n.CommandHints)
	input := lipgloss.JoinHorizontal(lipgloss.Center, prompt, cmd, hint)

	allSuggestions := m.commandSuggestions()
	selected := max(0, min(m.commandSuggestion, len(allSuggestions)-1))
	start := 0
	if selected >= 6 {
		start = selected - 5
	}
	end := min(len(allSuggestions), start+6)
	suggestions := allSuggestions[start:end]
	lines := []string{SubtitleStyle.Bold(true).Render(m.i18n.CommandListTitle)}
	for i, suggestion := range suggestions {
		prefix := "  "
		style := SubtitleStyle
		if start+i == selected {
			prefix = "▶ "
			style = SidebarCategoryActive
		}
		line := fmt.Sprintf("%s:%-24s %s", prefix, displayText(suggestion.value), displayText(suggestion.description))
		line = settingsVisibleValue(line, false, max(20, m.width-8))
		lines = append(lines, style.Render(line))
	}
	if len(suggestions) > 0 {
		lines = append(lines, "")
	}
	lines = append(lines, input)
	return CommandBarStyle.
		Width(m.width - 2).
		Render(strings.Join(lines, "\n"))
}

func (m Model) renderSearchBar() string {
	prompt := SubtitleStyle.Render(m.i18n.SearchPrompt)
	query := NormalItemStyle.Bold(true).Render(displayText(m.searchQuery) + "█")
	hint := SubtitleStyle.Render("  " + m.i18n.SearchHints)

	return SearchBarStyle.
		Width(m.width - 2).
		Render(lipgloss.JoinHorizontal(lipgloss.Center, prompt, query, hint))
}

func (m Model) renderHelpModal(background string) string {
	header := fmt.Sprintf("                       %s\n", m.i18n.HelpTitle)
	helpBody := m.i18n.HelpModalText
	footer := fmt.Sprintf("\n                 %s\n", m.i18n.HelpModalFooter)
	helpText := header + helpBody + footer
	modal := HelpModalStyle.Render(helpText)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, modal, lipgloss.WithWhitespaceChars(" "))
}

func (m Model) mainHeightWithoutInput() int {
	return max(6, m.height-1-6) // Header and player bar.
}

func contentListHeight(mainHeight, albumCardHeight int) int {
	if albumCardHeight > 0 {
		mainHeight -= albumCardHeight + 2
	}
	return max(2, mainHeight-4)
}

// contentWindow preserves the first visible item and only scrolls to keep
// the selection in view or to stay within the list bounds.
func (m Model) contentWindow(total, rows int) (start, end int) {
	if total <= rows {
		return 0, total
	}
	selected := min(max(0, m.contentIndex), total-1)
	start = min(max(0, m.contentOffset), total-rows)
	start = min(start, selected)
	start = max(start, selected-rows+1)
	return start, start + rows
}
