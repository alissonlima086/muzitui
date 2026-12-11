package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbletea/v2"

	"music/internal/i18n"
)

type commandSuggestion struct {
	value       string
	completion  string
	description string
}

func (m Model) commandSuggestions() []commandSuggestion {
	type definition struct {
		name, aliases, usage, completion, description string
	}
	definitions := []definition{
		{"q", "quit", "q", "q", m.i18n.CmdDescQuit},
		{"help", "h", "help", "help", m.i18n.CmdDescHelp},
		{"settings", "config", "settings", "settings", m.i18n.CmdDescSettings},
		{"rescan", "", "rescan", "rescan", m.i18n.CmdDescRescan},
		{"queue", "", "queue", "queue", m.i18n.CmdDescQueue},
		{"top", "mostplayed", "top", "top", m.i18n.CmdDescTop},
		{"mute", "", "mute", "mute", m.i18n.CmdDescMute},
		{"clear", "", "clear", "clear", m.i18n.CmdDescClear},
		{"repeat", "", "repeat", "repeat", m.i18n.CmdDescRepeat},
		{"shuffle", "", "shuffle", "shuffle", m.i18n.CmdDescShuffle},
		{"listenbrainz", "lb", "listenbrainz", "listenbrainz ", m.i18n.CmdDescLB},
		{"unlock", "", "unlock", "unlock", m.i18n.CmdDescUnlock},
		{"offset", "lyrics", "offset <ms>", "offset ", m.i18n.CmdDescOffset},
		{"lang", "language", "lang <en|pt>", "lang ", m.i18n.CmdDescLanguage},
		{"playlist", "pl", "playlist <create|add|rename|remove|delete>", "playlist ", m.i18n.CmdDescPlaylist},
		{"notifications", "notify", "notifications", "notifications", m.i18n.CmdDescNotifications},
	}
	buffer := strings.ToLower(strings.TrimSpace(m.commandBuffer))
	parts := strings.Fields(buffer)
	if len(parts) > 0 && (parts[0] == "listenbrainz" || parts[0] == "lb") && strings.Contains(m.commandBuffer, " ") {
		prefix := ""
		if len(parts) > 1 {
			prefix = parts[1]
		}
		subs := []commandSuggestion{
			{"listenbrainz status", "listenbrainz status", m.i18n.CmdDescLBStatus},
			{"listenbrainz sync", "listenbrainz sync", m.i18n.CmdDescLBSync},
			{"listenbrainz retry", "listenbrainz retry", m.i18n.CmdDescLBRetry},
			{"listenbrainz unlock", "listenbrainz unlock", m.i18n.CmdDescLBUnlock},
		}
		return filterCommandSuggestions(subs, prefix, true)
	}
	if len(parts) > 0 && (parts[0] == "playlist" || parts[0] == "pl") && strings.Contains(m.commandBuffer, " ") {
		prefix := ""
		if len(parts) > 1 {
			prefix = parts[1]
		}
		subs := []commandSuggestion{
			{"playlist create <name>", "playlist create ", m.i18n.CmdDescPlaylist},
			{"playlist add <name>", "playlist add ", m.i18n.CmdDescPlaylist},
			{"playlist rename <name>", "playlist rename ", m.i18n.CmdDescPlaylist},
			{"playlist remove", "playlist remove", m.i18n.CmdDescPlaylist},
			{"playlist delete", "playlist delete", m.i18n.CmdDescPlaylist},
		}
		return filterCommandSuggestions(subs, prefix, true)
	}

	result := make([]commandSuggestion, 0, len(definitions))
	for _, definition := range definitions {
		if buffer != "" && !strings.HasPrefix(definition.name, buffer) && !strings.HasPrefix(definition.aliases, buffer) {
			continue
		}
		result = append(result, commandSuggestion{definition.usage, definition.completion, definition.description})
	}
	return result
}

func filterCommandSuggestions(items []commandSuggestion, prefix string, lastWord bool) []commandSuggestion {
	if prefix == "" {
		return items
	}
	result := make([]commandSuggestion, 0, len(items))
	for _, item := range items {
		candidate := item.value
		if lastWord {
			parts := strings.Fields(candidate)
			candidate = parts[len(parts)-1]
		}
		if strings.HasPrefix(candidate, prefix) {
			result = append(result, item)
		}
	}
	return result
}

func (m *Model) moveCommandSuggestion(delta int) {
	suggestions := m.commandSuggestions()
	if len(suggestions) == 0 {
		m.commandSuggestion = 0
		return
	}
	m.commandSuggestion = (m.commandSuggestion + delta + len(suggestions)) % len(suggestions)
}

func (m *Model) completeCommandSuggestion() {
	suggestions := m.commandSuggestions()
	if len(suggestions) == 0 {
		return
	}
	m.commandSuggestion = max(0, min(m.commandSuggestion, len(suggestions)-1))
	m.commandBuffer = suggestions[m.commandSuggestion].completion
	m.commandSuggestion = 0
}

// ExecuteCommand parses and executes a colon `:` command string.
func (m *Model) ExecuteCommand(cmdStr string) tea.Cmd {
	cmdStr = strings.TrimSpace(cmdStr)
	if cmdStr == "" {
		return nil
	}
	// Command feedback must survive the fast player tick long enough to read.
	m.statusExpiry = time.Now().Add(10 * time.Second)

	parts := strings.Fields(cmdStr)
	action := strings.ToLower(parts[0])

	switch action {
	case "q", "quit":
		return tea.Sequence(m.coverManager.ClearCmd(), tea.Quit)

	case "h", "help":
		m.showHelp = true
		return m.coverManager.ClearCmd()

	case "settings", "config":
		m.showSettings = true
		m.settings = newSettingsStateWithVault(m.app.SettingsSnapshot(), m.app.ActiveConfigSnapshot(), m.app.VaultStatus())
		return m.coverManager.ForceClearCmd()

	case "unlock":
		return m.openUnlockModal()

	case "rescan":
		m.statusMsg = m.i18n.ManualScanStarted
		m.app.StartRescan()
		return nil

	case "queue":
		m.activeCategory = CategoryQueue
		m.sidebarIndex = int(CategoryQueue)
		m.selectedAlbum = nil
		m.selectedArtist = nil
		m.selectedPlaylist = nil
		m.savedArtistPosition = contentPosition{}
		m.savedAlbumPosition = contentPosition{}
		m.savedPlaylistPosition = contentPosition{}
		m.contentPosition = contentPosition{}
		m.activePanel = PanelContent
		return tea.Batch(m.loadCategoryDataCmd(), m.coverManager.ClearCmd())

	case "top", "mostplayed":
		m.activeCategory = CategoryMostPlayed
		m.sidebarIndex = int(CategoryMostPlayed)
		m.selectedAlbum = nil
		m.selectedArtist = nil
		m.selectedPlaylist = nil
		m.savedArtistPosition = contentPosition{}
		m.savedAlbumPosition = contentPosition{}
		m.savedPlaylistPosition = contentPosition{}
		m.contentPosition = contentPosition{}
		m.activePanel = PanelContent
		return tea.Batch(m.loadCategoryDataCmd(), m.coverManager.ClearCmd())

	case "mute":
		m.app.Player.ToggleMute()
		m.playerStatus = m.app.Player.GetStatus()
		if m.playerStatus.Muted {
			m.statusMsg = m.i18n.AudioMuted
		} else {
			m.statusMsg = fmt.Sprintf(m.i18n.AudioUnmuted, m.playerStatus.Volume)
		}
		return nil

	case "clear":
		m.app.Player.ClearQueue()
		m.statusMsg = m.i18n.QueueCleared
		return nil

	case "repeat":
		m.app.Player.ToggleRepeat()
		m.statusMsg = m.i18n.RepeatModeChanged
		return nil

	case "shuffle":
		m.app.Player.ToggleShuffle()
		m.statusMsg = m.i18n.ShuffleModeChanged
		return nil

	case "listenbrainz", "lb":
		if len(parts) > 1 {
			sub := strings.ToLower(parts[1])
			switch sub {
			case "status":
				diagnostic, ok := m.app.ListenBrainzDiagnostics()
				if !ok {
					m.notify(m.i18n.ListenBrainzUnavailable)
					return nil
				}
				state := m.i18n.LBStateOffline
				switch diagnostic.State {
				case "disabled":
					state = m.i18n.LBStateDisabled
				case "locked":
					state = m.i18n.LBStateLocked
				case "validating":
					state = m.i18n.LBStateValidating
				case "online":
					state = m.i18n.LBStateOnline
				case "invalid-token":
					state = m.i18n.LBStateInvalid
				}
				if diagnostic.Username != "" {
					state += " (" + diagnostic.Username + ")"
				}
				m.notify(fmt.Sprintf(m.i18n.ListenBrainzStatus, state, diagnostic.Pending))
				return nil
			case "sync":
				if !m.app.SyncListenBrainz() {
					m.notify(m.i18n.ListenBrainzUnavailable)
					return nil
				}
				m.statusMsg = m.i18n.ListenBrainzSync
				return nil
			case "retry":
				count, ok, err := m.app.RetryFailedScrobbles()
				if !ok {
					m.notify(m.i18n.ListenBrainzUnavailable)
					return nil
				}
				if err != nil {
					m.notify(fmt.Sprintf(m.i18n.OperationError, err))
				} else if count == 0 {
					m.statusMsg = m.i18n.ListenBrainzNoFail
				} else {
					m.statusMsg = fmt.Sprintf(m.i18n.ListenBrainzRetry, count)
				}
				return nil
			case "unlock":
				return m.openUnlockModal()
			}
		}
		m.statusMsg = m.i18n.ListenBrainzUsage
		return nil

	case "offset", "lyrics":
		if len(parts) > 1 {
			valStr := parts[1]
			if parts[0] == "lyrics" && len(parts) > 2 && strings.ToLower(parts[1]) == "offset" {
				valStr = parts[2]
			}
			ms, err := strconv.ParseFloat(valStr, 64)
			if err == nil {
				m.lyricsLeadOffset = ms / 1000.0
				m.statusMsg = fmt.Sprintf(m.i18n.OffsetAdjusted, ms)
				return nil
			}
		}
		m.statusMsg = fmt.Sprintf(m.i18n.OffsetCurrent, m.lyricsLeadOffset*1000.0)
		return nil

	case "lang", "language":
		if len(parts) > 1 {
			target := strings.ToLower(parts[1])
			resolved := i18n.SetLocale(target)
			m.i18n = i18n.T()
			m.statusMsg = fmt.Sprintf(m.i18n.LangAdjusted, resolved)
			return nil
		}
		m.statusMsg = fmt.Sprintf(m.i18n.LangCurrent, i18n.CurrentLocale())
		return nil

	case "notifications", "notify":
		m.showNotifications = true
		return m.coverManager.ClearCmd()

	case "playlist", "pl":
		return m.executePlaylistCommand(parts)

	default:
		m.statusMsg = fmt.Sprintf(m.i18n.UnknownCommand, parts[0])
		return nil
	}
}

func (m *Model) executePlaylistCommand(parts []string) tea.Cmd {
	if len(parts) < 2 {
		m.notify(m.i18n.PlaylistUsage)
		return nil
	}
	sub := strings.ToLower(parts[1])
	name := strings.TrimSpace(strings.Join(parts[2:], " "))
	fail := func(err error) tea.Cmd {
		m.notify(fmt.Sprintf(m.i18n.OperationError, err))
		return nil
	}
	switch sub {
	case "create":
		if name == "" {
			m.notify(m.i18n.PlaylistUsage)
			return nil
		}
		playlist, err := m.app.Storage.CreatePlaylist(name, "")
		if err != nil {
			return fail(err)
		}
		m.notify(fmt.Sprintf(m.i18n.PlaylistCreated, playlist.Name))
		if m.activeCategory == CategoryPlaylists {
			return m.loadCategoryDataCmd()
		}
	case "add":
		track := m.selectedTrackForAction()
		if track == nil {
			m.notify(m.i18n.PlaylistNeedTrack)
			return nil
		}
		if name == "" {
			m.notify(m.i18n.PlaylistUsage)
			return nil
		}
		playlist, err := m.app.Storage.FindPlaylistByName(name)
		if err != nil {
			return fail(err)
		}
		if err := m.app.Storage.AddTrackToPlaylist(playlist.ID, track.ID); err != nil {
			return fail(err)
		}
		m.notify(fmt.Sprintf(m.i18n.PlaylistTrackAdded, track.Title, playlist.Name))
	case "rename":
		if m.selectedPlaylist == nil {
			m.notify(m.i18n.PlaylistNeedOpen)
			return nil
		}
		if name == "" {
			m.notify(m.i18n.PlaylistUsage)
			return nil
		}
		if err := m.app.Storage.RenamePlaylist(m.selectedPlaylist.ID, name); err != nil {
			return fail(err)
		}
		m.selectedPlaylist.Name = name
		m.notify(fmt.Sprintf(m.i18n.PlaylistRenamed, name))
	case "remove":
		if m.selectedPlaylist == nil {
			m.notify(m.i18n.PlaylistNeedOpen)
			return nil
		}
		track := m.selectedTrackForAction()
		if track == nil {
			m.notify(m.i18n.PlaylistNeedTrack)
			return nil
		}
		if err := m.app.Storage.RemoveTrackFromPlaylist(m.selectedPlaylist.ID, track.ID); err != nil {
			return fail(err)
		}
		m.notify(fmt.Sprintf(m.i18n.PlaylistTrackRemoved, track.Title, m.selectedPlaylist.Name))
		m.tracks = append(m.tracks[:m.contentIndex], m.tracks[m.contentIndex+1:]...)
		if m.contentIndex >= len(m.tracks) && m.contentIndex > 0 {
			m.contentIndex--
		}
		if m.selectedPlaylist.TrackCount > 0 {
			m.selectedPlaylist.TrackCount--
		}
		return nil
	case "delete":
		if m.selectedPlaylist == nil {
			m.notify(m.i18n.PlaylistNeedOpen)
			return nil
		}
		deleted := m.selectedPlaylist.Name
		if err := m.app.Storage.DeletePlaylist(m.selectedPlaylist.ID); err != nil {
			return fail(err)
		}
		m.selectedPlaylist = nil
		m.contentPosition = contentPosition{}
		m.notify(fmt.Sprintf(m.i18n.PlaylistDeleted, deleted))
		return m.loadCategoryDataCmd()
	default:
		m.notify(m.i18n.PlaylistUsage)
	}
	return nil
}
