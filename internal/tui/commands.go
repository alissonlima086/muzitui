package tui

import (
	"strings"

	"charm.land/bubbletea/v2"
)

// ExecuteCommand parses and executes a colon `:` command string.
func (m *Model) ExecuteCommand(cmdStr string) tea.Cmd {
	cmdStr = strings.TrimSpace(cmdStr)
	if cmdStr == "" {
		return nil
	}

	parts := strings.Fields(cmdStr)
	action := strings.ToLower(parts[0])

	switch action {
	case "q", "quit":
		return tea.Quit

	case "h", "help":
		m.showHelp = true
		return nil

	case "rescan":
		m.statusMsg = "Iniciando varredura manual..."
		go m.app.TriggerRescan()
		return nil

	case "queue":
		m.activeCategory = CategoryQueue
		m.contentIndex = 0
		return m.loadCategoryDataCmd()

	case "clear":
		m.app.Player.ClearQueue()
		m.statusMsg = "Fila limpa"
		return nil

	case "repeat":
		m.app.Player.ToggleRepeat()
		m.statusMsg = "Modo de repetição alterado"
		return nil

	case "shuffle":
		m.app.Player.ToggleShuffle()
		m.statusMsg = "Modo aleatório alterado"
		return nil

	case "listenbrainz", "lb":
		if len(parts) > 1 {
			sub := strings.ToLower(parts[1])
			switch sub {
			case "status":
				m.statusMsg = "ListenBrainz: " + m.app.ListenBrainz.Status()
				return nil
			case "sync":
				m.statusMsg = "Sincronizando ListenBrainz..."
				go m.app.ListenBrainz.Sync()
				return nil
			}
		}
		m.statusMsg = "Uso: :listenbrainz [status | sync]"
		return nil

	default:
		m.statusMsg = "Comando desconhecido: :" + parts[0] + " (digite :help)"
		return nil
	}
}
