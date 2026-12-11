package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"charm.land/bubbletea/v2"

	"music/internal/i18n"
)

func (s *settingsState) openDirectoryBrowser(messages *i18n.Messages) {
	start := ""
	if len(s.musicDirs) > 0 {
		start = strings.TrimSpace(s.musicDirs[s.selectedDir])
	}
	if info, err := os.Stat(start); err != nil || !info.IsDir() {
		start, _ = os.UserHomeDir()
	}
	s.browsing = true
	s.loadBrowsePath(start, messages)
}

func (s *settingsState) loadBrowsePath(path string, messages *i18n.Messages) {
	path = filepath.Clean(path)
	entries, err := os.ReadDir(path)
	s.browseError = ""
	if err != nil {
		s.browseError = fmt.Sprintf(messages.SettingsBrowseError, err)
		return
	}
	s.browsePath = path
	s.browseEntries = s.browseEntries[:0]
	for _, entry := range entries {
		if entry.IsDir() {
			s.browseEntries = append(s.browseEntries, entry.Name())
		}
	}
	s.browseSelected = min(s.browseSelected, max(0, len(s.browseEntries)-1))
}

func (m Model) handleDirectoryBrowserKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s := m.settings
	switch msg.String() {
	case "esc", "q":
		s.browsing = false
	case "up", "k":
		s.browseSelected = max(0, s.browseSelected-1)
	case "down", "j":
		s.browseSelected = min(max(0, len(s.browseEntries)-1), s.browseSelected+1)
	case "backspace", "left", "h":
		s.loadBrowsePath(filepath.Dir(s.browsePath), m.i18n)
	case "enter", "right", "l":
		if len(s.browseEntries) > 0 {
			s.loadBrowsePath(filepath.Join(s.browsePath, s.browseEntries[s.browseSelected]), m.i18n)
		}
	case "s", "space":
		if len(s.musicDirs) == 0 {
			s.musicDirs = append(s.musicDirs, s.browsePath)
			s.selectedDir = 0
		} else {
			s.musicDirs[s.selectedDir] = s.browsePath
		}
		s.fields[settingsMusicDirs].value = s.browsePath
		s.browsing = false
		s.refreshDirty()
	}
	return m, nil
}

func (m Model) handleSettingsMouseClick(msg tea.MouseClickMsg) (tea.Model, tea.Cmd) {
	if msg.Button != tea.MouseLeft || m.settings == nil {
		return m, nil
	}
	_ = m.renderSettings() // refresh hitboxes for the current terminal geometry
	for _, box := range m.settings.hitboxes {
		if msg.X < box.x1 || msg.X > box.x2 || msg.Y < box.y1 || msg.Y > box.y2 {
			continue
		}
		switch box.kind {
		case "browse-entry":
			m.settings.browseSelected = box.dirIndex
			m.settings.loadBrowsePath(filepath.Join(m.settings.browsePath, m.settings.browseEntries[box.dirIndex]), m.i18n)
			return m, nil
		case "browse-select":
			return m.handleDirectoryBrowserKey(tea.KeyPressMsg{Code: 's', Text: "s"})
		case "dir-add":
			m.settings.addDirectory()
			return m, nil
		case "dir-remove":
			m.settings.removeDirectory()
			return m, nil
		case "dir-browse":
			m.settings.openDirectoryBrowser(m.i18n)
			return m, nil
		case "page":
			m.settings.selectPage(box.page)
			return m, nil
		case "dir":
			m.settings.commitEdit()
			m.settings.selectedDir = box.dirIndex
			m.settings.fields[settingsMusicDirs].value = m.settings.musicDirs[box.dirIndex]
			cursor := len([]rune(m.settings.fields[settingsMusicDirs].value))
			if msg.X >= box.valueStart {
				cursor = min(cursor, msg.X-box.valueStart)
			}
			m.settings.beginEdit(settingsMusicDirs, cursor, false)
			return m, nil
		case "field":
			m.settings.commitEdit()
			m.settings.selected = box.field
			m.settings.action = settingsActionFields
			field := m.settings.fields[box.field]
			if field.kind == "bool" || field.kind == "language" {
				return m.handleSettingsKey(tea.KeyPressMsg{Code: tea.KeyEnter})
			}
			cursor := len([]rune(field.value))
			if msg.X >= box.valueStart {
				cursor = min(cursor, msg.X-box.valueStart)
			}
			m.settings.beginEdit(box.field, cursor, false)
			return m, nil
		case "action":
			m.settings.action = box.action
			switch box.action {
			case settingsActionSave:
				return m.finishSettingsSave()
			case settingsActionDiscard:
				return m.closeSettings()
			case settingsActionTest:
				return m.startSettingsConnectionTest()
			}
		}
	}
	return m, nil
}
