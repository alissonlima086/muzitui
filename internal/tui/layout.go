package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"music/internal/i18n"
	"music/internal/library"
	"music/internal/player"
)

func sidebarWidthFor(totalWidth int) int {
	if totalWidth < 80 {
		return 20
	}
	return 24
}

func contentWidthFor(totalWidth int, sidebarVisible bool) int {
	w := totalWidth - 2
	if sidebarVisible {
		w = totalWidth - sidebarWidthFor(totalWidth) - 2
	}
	if w < 30 {
		return 30
	}
	return w
}

func (m Model) mainHeightWithoutInput() int {
	return max(6, m.height-1-6) // Header and player bar.
}

func contentListHeight(mainHeight, albumCardHeight int, extraHeaderLines ...int) int {
	if albumCardHeight > 0 {
		mainHeight -= albumCardHeight + 2
	}
	extra := 0
	if len(extraHeaderLines) > 0 && extraHeaderLines[0] > 0 {
		extra = extraHeaderLines[0]
	}
	return max(2, mainHeight-4-extra)
}

func (m Model) currentContentListHeight(mainHeight, albumCardHeight int) int {
	return contentListHeight(mainHeight, albumCardHeight)
}

func (m Model) albumArtistDisplay(alb library.Album) string {
	if alb.ArtistID == "" || library.IsVariousArtists(alb.ArtistName) || strings.TrimSpace(alb.ArtistName) == "" {
		if m.i18n != nil && m.i18n.VariousArtists != "" {
			return m.i18n.VariousArtists
		}
		return "Various Artists"
	}
	return alb.ArtistName
}

func playerMetaRight(st player.Status, msg *i18n.Messages, scrobbled bool) (volTag, metaRight string) {
	if msg == nil {
		msg = i18n.T()
	}
	if st.Muted {
		volTag = fmt.Sprintf(msg.VolMuted, st.Volume)
	} else {
		volTag = fmt.Sprintf(msg.VolLabel, st.Volume)
	}
	queueTag := fmt.Sprintf(msg.QueueCount, st.CurrentIndex+1, st.QueueLength)
	if st.QueueLength == 0 {
		queueTag = msg.QueueEmpty
	}

	repeatTag := ""
	if st.Repeat == player.RepeatOne {
		repeatTag = " | " + msg.RepeatTrack
	} else if st.Repeat == player.RepeatAll {
		repeatTag = " | " + msg.RepeatAll
	}
	shuffleTag := ""
	if st.Shuffle {
		shuffleTag = " | " + msg.ShuffleTag
	}

	lbTag := ""
	if scrobbled {
		lbTag = " | " + lipgloss.NewStyle().Foreground(ColorPrimary).Render("[LB ✓]")
	}

	metaRight = fmt.Sprintf("%s  │  %s%s%s%s", volTag, queueTag, repeatTag, shuffleTag, lbTag)
	return volTag, metaRight
}

func (m Model) renderAlbumCardBox(width int) string {
	if m.selectedAlbum == nil {
		return ""
	}
	alb := m.selectedAlbum
	artistDisplay := m.albumArtistDisplay(*alb)
	isFav := m.isFavoriteAlbum(alb.ID)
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
		return m.coverManager.renderPlaceholder(cellCols, cellRows, alb.Title, artistDisplay, alb.Year, alb.TrackCount, durationStr, isFav, availInfoW)
	}
	return textCoverBox(alb.Title, artistDisplay, alb.Year, alb.TrackCount, durationStr, isFav, availBoxWidth)
}

// getAlbumCardHeight calculates the exact line height of the album card box.
func (m Model) getAlbumCardHeight() int {
	if m.selectedAlbum == nil {
		return 0
	}
	contentWidth := contentWidthFor(m.width, m.sidebarVisible)
	return lipgloss.Height(m.renderAlbumCardBox(contentWidth))
}
