package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"music/internal/player"
	"music/internal/subsonic"
)

// View renders the terminal user interface according to Bubble Tea v2 specifications.
func (m Model) View() tea.View {
	if m.width == 0 || m.height == 0 {
		v := tea.NewView("Iniciando interface...")
		v.AltScreen = true
		return v
	}

	headerView := m.renderHeader()
	playerView := m.renderPlayer()

	headerHeight := lipgloss.Height(headerView)
	playerHeight := lipgloss.Height(playerView)

	searchHeight := 0
	var searchView string
	if m.searchMode || m.searchQuery != "" {
		searchView = m.renderSearchBar()
		searchHeight = lipgloss.Height(searchView)
	}

	// Calculate remaining height for main panel
	mainHeight := m.height - headerHeight - playerHeight - searchHeight
	if mainHeight < 6 {
		mainHeight = 6
	}

	// Layout width split: ~32% nav, ~68% content
	navWidth := m.width * 32 / 100
	if navWidth < 28 {
		navWidth = 28
	}
	contentWidth := m.width - navWidth - 2
	if contentWidth < 30 {
		contentWidth = 30
	}

	navPanel := m.renderNavPanel(navWidth, mainHeight)
	contentPanel := m.renderContentPanel(contentWidth, mainHeight)

	mainView := lipgloss.JoinHorizontal(lipgloss.Top, navPanel, contentPanel)

	var fullScreen string
	if searchView != "" {
		fullScreen = lipgloss.JoinVertical(lipgloss.Left, headerView, mainView, searchView, playerView)
	} else {
		fullScreen = lipgloss.JoinVertical(lipgloss.Left, headerView, mainView, playerView)
	}

	// If help modal is active, overlay it centered
	if m.showHelp {
		fullScreen = m.renderHelpOverlay(fullScreen)
	}

	v := tea.NewView(fullScreen)
	v.AltScreen = true
	return v
}

func (m Model) renderHeader() string {
	title := TitleStyle.Render("MUSIC // SUBSONIC")

	var statusTag string
	if m.app.IsServerConnected {
		statusTag = StatusConnectedStyle.Render("● " + m.statusMsg)
	} else {
		statusTag = StatusDisconnectedStyle.Render("○ " + m.statusMsg)
	}

	breadcrumb := SubtitleStyle.Render(" [Navegação Vim: h j k l | /: Busca | ?: Ajuda]")

	left := lipgloss.JoinHorizontal(lipgloss.Center, title, breadcrumb)
	right := statusTag

	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right) - 2
	if gap < 1 {
		gap = 1
	}

	return lipgloss.JoinHorizontal(lipgloss.Center, left, strings.Repeat(" ", gap), right)
}

func (m Model) renderNavPanel(width, height int) string {
	var lines []string

	title := "Artistas"
	if m.navView == NavViewAlbums {
		if m.selectedArtist != nil {
			title = "Álbuns: " + truncateString(m.selectedArtist.Name, width-12)
		} else {
			title = "Álbuns"
		}
	}

	lines = append(lines, SubtitleStyle.Render(fmt.Sprintf("── %s ──", title)))

	bodyHeight := height - 4
	if bodyHeight < 1 {
		bodyHeight = 1
	}

	if m.navView == NavViewArtists {
		artists := m.filteredArtists()
		if len(artists) == 0 {
			lines = append(lines, NormalItemStyle.Render("Nenhum artista encontrado"))
		} else {
			start, end := calculateWindow(len(artists), m.artistIndex, bodyHeight)
			for i := start; i < end; i++ {
				a := artists[i]
				prefix := "  "
				lineText := fmt.Sprintf("%-20s (%d)", truncateString(a.Name, width-12), a.AlbumCount)
				if i == m.artistIndex && m.activePanel == PanelNav {
					prefix = "▶ "
					lines = append(lines, SelectedItemStyle.Render(prefix+lineText))
				} else {
					lines = append(lines, NormalItemStyle.Render(prefix+lineText))
				}
			}
		}
	} else {
		albums := m.filteredAlbums()
		if len(albums) == 0 {
			lines = append(lines, NormalItemStyle.Render("Nenhum álbum encontrado"))
		} else {
			start, end := calculateWindow(len(albums), m.albumIndex, bodyHeight)
			for i := start; i < end; i++ {
				alb := albums[i]
				prefix := "  "
				yearStr := ""
				if alb.Year > 0 {
					yearStr = fmt.Sprintf(" [%d]", alb.Year)
				}
				lineText := fmt.Sprintf("%-18s%s", truncateString(alb.Title, width-14), yearStr)
				if i == m.albumIndex && m.activePanel == PanelNav {
					prefix = "▶ "
					lines = append(lines, SelectedItemStyle.Render(prefix+lineText))
				} else {
					lines = append(lines, NormalItemStyle.Render(prefix+lineText))
				}
			}
		}
	}

	content := strings.Join(lines, "\n")
	style := InactivePanelStyle
	if m.activePanel == PanelNav {
		style = ActivePanelStyle
	}

	return style.
		Width(width).
		Height(height).
		Render(content)
}

func (m Model) renderContentPanel(width, height int) string {
	var sections []string

	albumTitle := "Nenhum álbum selecionado"
	artistName := "—"
	year := 0
	trackCount := 0
	durationStr := ""

	if m.currentAlbum != nil {
		albumTitle = m.currentAlbum.Title
		artistName = m.currentAlbum.Artist
		year = m.currentAlbum.Year
		trackCount = m.currentAlbum.SongCount
		if m.currentAlbum.Duration > 0 {
			durationStr = subsonic.FormatDuration(m.currentAlbum.Duration)
		}
	}

	// Render cover card / info box
	cardBox := TextCoverBox(albumTitle, artistName, year, trackCount, durationStr)
	sections = append(sections, cardBox)

	// Songs list header
	sections = append(sections, SubtitleStyle.Render(fmt.Sprintf("\n── Faixas (%d) ──────────────────────────────────", len(m.songs))))

	songs := m.filteredSongs()
	cardHeight := lipgloss.Height(cardBox) + 3
	songsHeight := height - cardHeight - 2
	if songsHeight < 2 {
		songsHeight = 2
	}

	if len(songs) == 0 {
		sections = append(sections, NormalItemStyle.Render("Selecione um álbum no painel de navegação"))
	} else {
		start, end := calculateWindow(len(songs), m.songIndex, songsHeight)
		for i := start; i < end; i++ {
			s := songs[i]
			prefix := "  "
			isPlaying := m.playerStatus.CurrentItem != nil && m.playerStatus.CurrentItem.Song.ID == s.ID

			trackNum := fmt.Sprintf("%02d.", s.Track)
			if s.Track == 0 {
				trackNum = fmt.Sprintf("%02d.", i+1)
			}
			durStr := subsonic.FormatDuration(s.Duration)

			availableTitleWidth := width - 26
			if availableTitleWidth < 15 {
				availableTitleWidth = 15
			}
			titleText := truncateString(s.Title, availableTitleWidth)

			row := fmt.Sprintf("%-4s %-*s  %s", trackNum, availableTitleWidth, titleText, durStr)

			if isPlaying {
				prefix = "♫ "
				if i == m.songIndex && m.activePanel == PanelContent {
					sections = append(sections, PlayingItemStyle.Background(ColorHighlight).Render(prefix+row))
				} else {
					sections = append(sections, PlayingItemStyle.Render(prefix+row))
				}
			} else if i == m.songIndex && m.activePanel == PanelContent {
				prefix = "▶ "
				sections = append(sections, SelectedItemStyle.Render(prefix+row))
			} else {
				sections = append(sections, NormalItemStyle.Render(prefix+row))
			}
		}
	}

	content := strings.Join(sections, "\n")
	style := InactivePanelStyle
	if m.activePanel == PanelContent {
		style = ActivePanelStyle
	}

	return style.
		Width(width).
		Height(height).
		Render(content)
}

func (m Model) renderPlayer() string {
	st := m.playerStatus

	var stateIcon string
	switch st.State {
	case player.StatePlaying:
		stateIcon = PlayerPlayingTag.Render("▶ TOCANDO")
	case player.StatePaused:
		stateIcon = PlayerPausedTag.Render("⏸ PAUSADO")
	default:
		stateIcon = PlayerStoppedTag.Render("■ PARADO")
	}

	var trackInfo string
	if st.CurrentItem != nil {
		s := st.CurrentItem.Song
		trackInfo = fmt.Sprintf("%s — %s (%s)", s.Title, s.Artist, s.Album)
	} else {
		trackInfo = "Nenhuma música em reprodução"
	}

	// Volume and Queue tags
	volTag := fmt.Sprintf("Vol: %d%%", st.Volume)
	queueTag := fmt.Sprintf("Fila: %d/%d", st.CurrentIndex+1, st.QueueLength)
	if st.QueueLength == 0 {
		queueTag = "Fila: vazia"
	}

	metaRight := fmt.Sprintf("%s  │  %s", volTag, queueTag)

	line1Left := fmt.Sprintf("%s  %s", stateIcon, truncateString(trackInfo, m.width-lipgloss.Width(metaRight)-20))
	gap := m.width - lipgloss.Width(line1Left) - lipgloss.Width(metaRight) - 4
	if gap < 1 {
		gap = 1
	}
	line1 := lipgloss.JoinHorizontal(lipgloss.Center, line1Left, strings.Repeat(" ", gap), metaRight)

	// Progress bar calculation
	currPosStr := subsonic.FormatDuration(int(st.Position))
	durStr := subsonic.FormatDuration(int(st.Duration))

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

	// Shortcuts footer
	hints := SubtitleStyle.Render("Atalhos: [Space] Play/Pause  [h/l] Voltar/Entrar  [j/k] Selecionar  [Enter] Tocar  [a] Fila  [n/p] Faixa  [+/-] Vol  [?] Ajuda  [q] Sair")

	content := lipgloss.JoinVertical(lipgloss.Left, line1, progressBar, hints)

	return PlayerBarStyle.
		Width(m.width - 2).
		Render(content)
}

func (m Model) renderSearchBar() string {
	prompt := SubtitleStyle.Render("🔍 Pesquisar: ")
	query := NormalItemStyle.Bold(true).Render(m.searchQuery + "█")
	hint := SubtitleStyle.Render("  [Enter: aplicar | Esc: limpar]")

	return SearchBoxStyle.
		Width(m.width - 2).
		Render(lipgloss.JoinHorizontal(lipgloss.Center, prompt, query, hint))
}

func (m Model) renderHelpOverlay(background string) string {
	helpText := `
                      GUIA DE ATALHOS (VIM STYLE)

   Navegação
   ─────────
   j / ↓       Mover seleção para baixo
   k / ↑       Mover seleção para cima
   h / ←       Voltar (painel de navegação / artistas)
   l / →       Entrar (abrir álbuns do artista / entrar no conteúdo)
   gg          Ir para o primeiro item
   G           Ir para o último item
   Tab         Alternar foco entre Navegação e Conteúdo

   Reprodução & Player
   ───────────────────
   Enter       Tocar música selecionada / abrir item
   Space       Pausar / continuar reprodução
   a           Adicionar à fila de reprodução
   n           Próxima música da fila
   p           Música anterior
   → / ←       Avançar / retroceder 5 segundos
   + / =       Aumentar volume
   -           Diminuir volume

   Geral
   ─────
   /           Pesquisar / filtrar itens em tempo real
   ?           Exibir / fechar esta ajuda
   q           Voltar de nível ou sair do programa

             [ Pressione ?, q ou Enter para fechar ]
`
	modal := HelpModalStyle.Render(helpText)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, modal, lipgloss.WithWhitespaceChars(" "))
}

// calculateWindow returns slice bounds for scrolling viewport
func calculateWindow(total, selected, maxVisible int) (int, int) {
	if total <= maxVisible {
		return 0, total
	}

	half := maxVisible / 2
	start := selected - half
	if start < 0 {
		start = 0
	}
	end := start + maxVisible
	if end > total {
		end = total
		start = end - maxVisible
	}
	return start, end
}
