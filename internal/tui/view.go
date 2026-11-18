package tui

import (
	"fmt"
	"strings"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"music/internal/library"
	"music/internal/player"
)

// View renders the terminal user interface according to Bubble Tea v2 specifications.
func (m Model) View() tea.View {
	if m.width == 0 || m.height == 0 {
		v := tea.NewView("Iniciando player de música...")
		v.AltScreen = true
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
	} else if m.searchMode || m.searchQuery != "" {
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

	if m.showHelp {
		fullScreen = m.renderHelpModal(fullScreen)
	}

	v := tea.NewView(fullScreen)
	v.AltScreen = true
	return v
}

func (m Model) renderHeader() string {
	title := AppTitleStyle.Render("MUSIC // LOCAL PLAYER")

	var statusTag string
	if m.app.IsScanning {
		statusTag = StatusScanningStyle.Render("● " + m.statusMsg)
	} else {
		statusTag = StatusTagStyle.Render("● " + m.statusMsg)
	}

	gap := m.width - lipgloss.Width(title) - lipgloss.Width(statusTag) - 2
	if gap < 1 {
		gap = 1
	}

	return lipgloss.JoinHorizontal(lipgloss.Center, title, strings.Repeat(" ", gap), statusTag)
}

func (m Model) renderSidebar(width, height int) string {
	var lines []string
	lines = append(lines, SubtitleStyle.Render("── BIBLIOTECA ──"))

	for i, name := range CategoryNames {
		prefix := "  "
		lineText := name
		if i == m.sidebarIndex && m.activePanel == PanelSidebar {
			prefix = "▶ "
			lines = append(lines, SidebarCategoryActive.Render(prefix+truncateString(lineText, width-6)))
		} else if LibraryCategory(i) == m.activeCategory {
			prefix = "• "
			lines = append(lines, SelectedItemStyle.Render(prefix+truncateString(lineText, width-6)))
		} else {
			lines = append(lines, SidebarCategoryNormal.Render(prefix+truncateString(lineText, width-6)))
		}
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
	breadcrumb := m.buildBreadcrumb()
	sections = append(sections, SubtitleStyle.Render(fmt.Sprintf("── %s ──", breadcrumb)))

	// Check if viewing Album Detail (selectedAlbum != nil)
	if m.selectedAlbum != nil {
		alb := m.selectedAlbum
		cardBox := TextCoverBox(alb.Title, alb.ArtistName, alb.Year, alb.TrackCount, library.FormatDuration(alb.Duration))
		sections = append(sections, cardBox)
		sections = append(sections, SubtitleStyle.Render(fmt.Sprintf("\n── Faixas (%d) ──────────────────────────", len(m.tracks))))

		cardH := lipgloss.Height(cardBox) + 4
		availableH := height - cardH - 2
		if availableH < 2 {
			availableH = 2
		}

		sections = append(sections, m.renderTrackList(m.tracks, width, availableH))
	} else if len(m.searchResults) > 0 {
		sections = append(sections, m.renderSearchResults(width, height-4))
	} else {
		// Category views
		availableH := height - 4
		if availableH < 2 {
			availableH = 2
		}

		switch m.activeCategory {
		case CategoryArtists:
			if m.selectedArtist != nil {
				sections = append(sections, m.renderAlbumList(m.albums, width, availableH))
			} else {
				sections = append(sections, m.renderArtistList(width, availableH))
			}
		case CategoryAlbums, CategorySingles:
			sections = append(sections, m.renderAlbumList(m.albums, width, availableH))
		case CategoryTracks, CategoryFavorites, CategoryQueue:
			sections = append(sections, m.renderTrackList(m.tracks, width, availableH))
		case CategoryPlaylists:
			if m.selectedPlaylist != nil {
				sections = append(sections, m.renderTrackList(m.tracks, width, availableH))
			} else {
				sections = append(sections, m.renderPlaylistList(width, availableH))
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

func (m Model) buildBreadcrumb() string {
	if len(m.searchResults) > 0 {
		return fmt.Sprintf("Resultados da Busca (%d)", len(m.searchResults))
	}

	cat := CategoryNames[m.activeCategory]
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
		return NormalItemStyle.Render("Nenhum artista na biblioteca. Pressione :rescan para indexar.")
	}

	var lines []string
	start, end := calculateWindow(len(m.artists), m.contentIndex, height)
	for i := start; i < end; i++ {
		a := m.artists[i]
		prefix := "  "
		meta := fmt.Sprintf("(%d álbuns, %d faixas)", a.AlbumCount, a.TrackCount)
		lineText := fmt.Sprintf("%-30s %s", truncateString(a.Name, width-35), meta)

		if i == m.contentIndex && m.activePanel == PanelContent {
			prefix = "▶ "
			lines = append(lines, SelectedItemStyle.Render(prefix+lineText))
		} else {
			lines = append(lines, NormalItemStyle.Render(prefix+lineText))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderAlbumList(albums []library.Album, width, height int) string {
	if len(albums) == 0 {
		return NormalItemStyle.Render("Nenhum álbum encontrado.")
	}

	var lines []string
	start, end := calculateWindow(len(albums), m.contentIndex, height)
	for i := start; i < end; i++ {
		alb := albums[i]
		prefix := "  "
		yearStr := ""
		if alb.Year > 0 {
			yearStr = fmt.Sprintf(" [%d]", alb.Year)
		}
		meta := fmt.Sprintf("%-20s (%d faixas)", truncateString(alb.ArtistName, 20), alb.TrackCount)
		lineText := fmt.Sprintf("%-32s%s  %s", truncateString(alb.Title, width-45), yearStr, meta)

		if i == m.contentIndex && m.activePanel == PanelContent {
			prefix = "▶ "
			lines = append(lines, SelectedItemStyle.Render(prefix+lineText))
		} else {
			lines = append(lines, NormalItemStyle.Render(prefix+lineText))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderTrackList(tracks []library.Track, width, height int) string {
	if len(tracks) == 0 {
		return NormalItemStyle.Render("Nenhuma faixa encontrada.")
	}

	var lines []string
	start, end := calculateWindow(len(tracks), m.contentIndex, height)
	for i := start; i < end; i++ {
		t := tracks[i]
		prefix := "  "
		isPlaying := m.playerStatus.CurrentTrack != nil && m.playerStatus.CurrentTrack.ID == t.ID

		trackNum := fmt.Sprintf("%02d.", t.TrackNumber)
		if t.TrackNumber == 0 {
			trackNum = fmt.Sprintf("%02d.", i+1)
		}

		durStr := library.FormatDuration(t.Duration)
		titleWidth := width - 42
		if titleWidth < 15 {
			titleWidth = 15
		}

		row := fmt.Sprintf("%-4s %-*s  %-20s %s", trackNum, titleWidth, truncateString(t.Title, titleWidth), truncateString(t.ArtistName, 20), durStr)

		if isPlaying {
			prefix = "♫ "
			if i == m.contentIndex && m.activePanel == PanelContent {
				lines = append(lines, PlayingItemStyle.Background(ColorHighlight).Render(prefix+row))
			} else {
				lines = append(lines, PlayingItemStyle.Render(prefix+row))
			}
		} else if i == m.contentIndex && m.activePanel == PanelContent {
			prefix = "▶ "
			lines = append(lines, SelectedItemStyle.Render(prefix+row))
		} else {
			lines = append(lines, NormalItemStyle.Render(prefix+row))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderPlaylistList(width, height int) string {
	if len(m.playlists) == 0 {
		return NormalItemStyle.Render("Nenhuma playlist criada.")
	}

	var lines []string
	start, end := calculateWindow(len(m.playlists), m.contentIndex, height)
	for i := start; i < end; i++ {
		pl := m.playlists[i]
		prefix := "  "
		lineText := fmt.Sprintf("%-30s (%d faixas)", truncateString(pl.Name, width-25), pl.TrackCount)
		if i == m.contentIndex && m.activePanel == PanelContent {
			prefix = "▶ "
			lines = append(lines, SelectedItemStyle.Render(prefix+lineText))
		} else {
			lines = append(lines, NormalItemStyle.Render(prefix+lineText))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderSearchResults(width, height int) string {
	var lines []string
	start, end := calculateWindow(len(m.searchResults), m.contentIndex, height)
	for i := start; i < end; i++ {
		r := m.searchResults[i]
		prefix := "  "
		tag := fmt.Sprintf("[%s]", strings.ToUpper(r.EntityType))
		lineText := fmt.Sprintf("%-10s %-30s %s", tag, truncateString(r.Title, 30), r.Subtitle)

		if i == m.contentIndex && m.activePanel == PanelContent {
			prefix = "▶ "
			lines = append(lines, SelectedItemStyle.Render(prefix+truncateString(lineText, width-6)))
		} else {
			lines = append(lines, NormalItemStyle.Render(prefix+truncateString(lineText, width-6)))
		}
	}
	return strings.Join(lines, "\n")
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
	if st.CurrentTrack != nil {
		t := st.CurrentTrack
		trackInfo = fmt.Sprintf("%s — %s (%s)", t.Title, t.ArtistName, t.AlbumTitle)
	} else {
		trackInfo = "Nenhuma música em reprodução"
	}

	volTag := fmt.Sprintf("Vol: %d%%", st.Volume)
	queueTag := fmt.Sprintf("Fila: %d/%d", st.CurrentIndex+1, st.QueueLength)
	if st.QueueLength == 0 {
		queueTag = "Fila: vazia"
	}

	repeatTag := ""
	if st.Repeat != player.RepeatOff {
		repeatTag = fmt.Sprintf(" | Rep: %s", st.Repeat)
	}
	shuffleTag := ""
	if st.Shuffle {
		shuffleTag = " | Aleatório"
	}

	metaRight := fmt.Sprintf("%s  │  %s%s%s", volTag, queueTag, repeatTag, shuffleTag)

	line1Left := fmt.Sprintf("%s  %s", stateIcon, truncateString(trackInfo, m.width-lipgloss.Width(metaRight)-20))
	gap := m.width - lipgloss.Width(line1Left) - lipgloss.Width(metaRight) - 4
	if gap < 1 {
		gap = 1
	}
	line1 := lipgloss.JoinHorizontal(lipgloss.Center, line1Left, strings.Repeat(" ", gap), metaRight)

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
	hints := SubtitleStyle.Render("Atalhos: [Space] Play/Pause  [j/k] Seleção  [Enter] Tocar  [a] Fila  [f] Favoritar  [Ctrl+B] Sidebar  [:] Comandos  [/] Busca  [?] Ajuda  [q] Sair")

	content := lipgloss.JoinVertical(lipgloss.Left, line1, progressBar, hints)

	return PlayerBarStyle.
		Width(m.width - 2).
		Render(content)
}

func (m Model) renderCommandBar() string {
	prompt := StatusScanningStyle.Render(":")
	cmd := NormalItemStyle.Bold(true).Render(m.commandBuffer + "█")
	hint := SubtitleStyle.Render("  [Enter: executar | Esc: cancelar | :help para ajuda]")

	return CommandBarStyle.
		Width(m.width - 2).
		Render(lipgloss.JoinHorizontal(lipgloss.Center, prompt, cmd, hint))
}

func (m Model) renderSearchBar() string {
	prompt := SubtitleStyle.Render("🔍 Pesquisar: ")
	query := NormalItemStyle.Bold(true).Render(m.searchQuery + "█")
	hint := SubtitleStyle.Render("  [Enter: fixar | Esc: limpar]")

	return SearchBarStyle.
		Width(m.width - 2).
		Render(lipgloss.JoinHorizontal(lipgloss.Center, prompt, query, hint))
}

func (m Model) renderHelpModal(background string) string {
	helpText := `
                       AJUDA & GUIA DE ATALHOS

   Navegação
   ─────────
   j / ↓            Mover seleção para baixo
   k / ↑            Mover seleção para cima
   h / ←            Voltar de nível / focar sidebar
   l / →            Entrar no item selecionado / focar conteúdo
   gg / G           Ir para o primeiro / último item da lista
   Tab              Alternar foco entre Sidebar e Conteúdo Principal
   Ctrl+B           Ocultar ou exibir Sidebar lateral

   Reprodução & Controles
   ──────────────────────
   Enter            Tocar faixa / abrir álbum / selecionar
   Space            Pausar ou retomar reprodução
   a                Adicionar faixa selecionada (ou álbum) à fila
   f                Favoritar / desfavoritar faixa selecionada
   n / p            Próxima / anterior faixa da fila
   → / ←            Avançar / retroceder 5 segundos
   + / =            Aumentar volume (+5%)
   -                Diminuir volume (-5%)

   Modos & Comandos
   ────────────────
   /                Busca global em tempo real (Artistas, Álbuns, Faixas)
   :                Linha de comandos (:rescan, :queue, :help, :quit,
                                     :listenbrainz status, :listenbrainz sync)
   ?                Exibir ou fechar esta janela de ajuda
   q                Voltar nível ou sair da aplicação

                [ Pressione ?, q ou Enter para fechar ]
`
	modal := HelpModalStyle.Render(helpText)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, modal, lipgloss.WithWhitespaceChars(" "))
}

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
