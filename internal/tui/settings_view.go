package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"music/internal/i18n"
)

func (m Model) renderSettings() string {
	if m.settings == nil {
		return ""
	}
	w, h := max(60, m.width), max(20, m.height)
	navWidth := min(25, max(19, w/4))
	contentX := navWidth + 2
	contentWidth := max(28, w-contentX-2)
	s := m.settings
	s.hitboxes = s.hitboxes[:0]
	lines := make([]string, h)
	for i := range lines {
		lines[i] = strings.Repeat(" ", w)
	}
	put := func(y, x int, value string) {
		if y < 0 || y >= h || x >= w {
			return
		}
		value = displayText(value)
		plainWidth := lipgloss.Width(value)
		if plainWidth > w-x {
			value = settingsVisibleValue(value, false, max(1, w-x))
			plainWidth = lipgloss.Width(value)
		}
		prefix := []rune(lines[y])
		left := string(prefix[:min(x, len(prefix))])
		rightStart := min(w, x+plainWidth)
		right := ""
		if rightStart < len(prefix) {
			right = string(prefix[rightStart:])
		}
		lines[y] = left + value + right
	}

	dirty := ""
	if s.dirty {
		dirty = "  " + m.i18n.SettingsUnsaved
	}
	put(0, 2, m.i18n.SettingsTitle+dirty)
	if s.browsing {
		put(1, 2, m.i18n.SettingsBrowseHint)
	} else {
		put(1, 2, m.i18n.SettingsHint)
	}
	put(2, 0, strings.Repeat("─", w))
	if s.browsing {
		put(4, 2, s.browsePath)
		row := 6
		if len(s.browseEntries) == 0 {
			put(row, 4, m.i18n.SettingsBrowseEmpty)
		}
		available := max(0, h-row-3)
		start := max(0, s.browseSelected-available+1)
		for index := start; index < len(s.browseEntries) && row < h-3; index++ {
			prefix := "  "
			if index == s.browseSelected {
				prefix = "▶ "
			}
			put(row, 4, prefix+s.browseEntries[index]+"/")
			s.hitboxes = append(s.hitboxes, settingsHitbox{kind: "browse-entry", dirIndex: index, x1: 2, x2: w - 2, y1: row, y2: row})
			row++
		}
		put(h-3, 0, strings.Repeat("─", w))
		selectLabel := "[ " + strings.TrimSpace(m.i18n.SettingsSelectDirectory) + " ]"
		put(h-2, 4, selectLabel)
		s.hitboxes = append(s.hitboxes, settingsHitbox{kind: "browse-select", x1: 4, x2: 4 + lipgloss.Width(selectLabel) - 1, y1: h - 2, y2: h - 2})
		if s.browseError != "" {
			put(h-1, 2, s.browseError)
		}
		return strings.Join(lines, "\n")
	}
	pageNames := []string{m.i18n.SettingsPageLibrary, "ListenBrainz", m.i18n.SettingsPageAdvanced}
	for page, name := range pageNames {
		y := 4 + page*2
		label := "  " + name
		if page == s.page {
			label = "▶ " + name
		}
		put(y, 1, label)
		s.hitboxes = append(s.hitboxes, settingsHitbox{kind: "page", page: page, x1: 0, x2: navWidth, y1: y, y2: y})
	}
	for y := 3; y < h-3; y++ {
		put(y, navWidth, "│")
	}

	row := 4
	for _, fieldIndex := range settingsPages[s.page] {
		selected := s.action < 0 && s.selected == fieldIndex
		label := settingsLabel(fieldIndex, m.i18n)
		if selected {
			label = "▶ " + label
		} else {
			label = "  " + label
		}
		put(row, contentX, label)
		if fieldIndex == settingsMusicDirs {
			row++
			if len(s.musicDirs) == 0 {
				put(row, contentX+3, m.i18n.SettingsNoDirectories)
			}
			for dirIndex, dir := range s.musicDirs {
				value := dir
				if selected && dirIndex == s.selectedDir && s.editing {
					value = settingsEditableValue(s.fields[settingsMusicDirs].value, s.cursor, s.selectAll, contentWidth-8)
				} else {
					value = settingsVisibleValue(value, false, contentWidth-8)
				}
				prefix := "  ○ "
				if dirIndex == s.selectedDir {
					prefix = "  ● "
				}
				put(row, contentX, prefix+value)
				s.hitboxes = append(s.hitboxes, settingsHitbox{kind: "dir", field: fieldIndex, dirIndex: dirIndex, x1: contentX, x2: w - 2, y1: row, y2: row, valueStart: contentX + 4})
				row++
			}
			actionX := contentX + 2
			put(row, actionX, m.i18n.SettingsDirectoryActions)
			actionWidth := max(3, lipgloss.Width(m.i18n.SettingsDirectoryActions))
			third := max(1, actionWidth/3)
			s.hitboxes = append(s.hitboxes,
				settingsHitbox{kind: "dir-add", x1: actionX, x2: actionX + third - 1, y1: row, y2: row},
				settingsHitbox{kind: "dir-remove", x1: actionX + third, x2: actionX + 2*third - 1, y1: row, y2: row},
				settingsHitbox{kind: "dir-browse", x1: actionX + 2*third, x2: actionX + actionWidth - 1, y1: row, y2: row},
			)
			s.hitboxes = append(s.hitboxes, settingsHitbox{kind: "field", field: fieldIndex, x1: contentX, x2: w - 2, y1: row - max(1, len(s.musicDirs)), y2: row})
		} else {
			value := settingsFieldDisplay(s, fieldIndex, m.i18n, contentWidth-6)
			put(row+1, contentX+3, value)
			s.hitboxes = append(s.hitboxes, settingsHitbox{kind: "field", field: fieldIndex, x1: contentX, x2: w - 2, y1: row, y2: row + 1, valueStart: contentX + 3})
			row += 2
		}
		if note := settingsRestartNote(s, fieldIndex, m.i18n); note != "" {
			put(row, contentX+3, "↳ "+note)
			row++
		}
		if fieldErr := s.fieldErrors[fieldIndex]; fieldErr != "" {
			put(row, contentX+3, "↳ "+fieldErr)
			row++
		}
		row++
	}
	if s.page == 1 && s.testMessage != "" && row < h-4 {
		put(row, contentX, s.testMessage)
	}

	footerY := h - 2
	put(h-3, 0, strings.Repeat("─", w))
	buttons := []struct {
		action int
		label  string
	}{
		{settingsActionSave, m.i18n.SettingsSave},
		{settingsActionDiscard, m.i18n.SettingsDiscard},
	}
	if s.page == 1 {
		buttons = append(buttons, struct {
			action int
			label  string
		}{settingsActionTest, m.i18n.SettingsTestConnection})
	}
	x := contentX
	for _, button := range buttons {
		label := "[ " + strings.TrimSpace(button.label) + " ]"
		if s.action == button.action {
			label = "▶" + label
		}
		put(footerY, x, label)
		buttonWidth := lipgloss.Width(label)
		s.hitboxes = append(s.hitboxes, settingsHitbox{kind: "action", action: button.action, x1: x, x2: x + buttonWidth - 1, y1: footerY, y2: footerY})
		x += buttonWidth + 3
	}
	if s.errorMsg != "" {
		put(h-1, contentX, s.errorMsg)
	} else {
		put(h-1, contentX, "config.toml: "+m.app.ConfigRepo.Path())
	}
	return strings.Join(lines, "\n")
}

func settingsFieldDisplay(s *settingsState, index int, messages *i18n.Messages, limit int) string {
	field := s.fields[index]
	if field.kind == "bool" {
		if field.value == "true" {
			return "[x]"
		}
		return "[ ]"
	}
	if field.kind == "secret" {
		if s.tokenChanged {
			if field.value == "" {
				if s.editing && s.selected == index {
					return "▌"
				}
				return messages.SettingsRemove
			}
			dots := strings.Repeat("•", min(16, len([]rune(field.value))))
			if s.editing && s.selected == index {
				return dots + "▌"
			}
			return dots
		}
		if field.value == "configured" {
			switch s.vaultStatus {
			case "locked":
				return "••••••••  (" + messages.SettingsVaultLocked + ")"
			case "origin_mismatch":
				return "••••••••  (" + messages.SettingsVaultOriginMismatch + ")"
			case "missing":
				return "(" + messages.SettingsVaultMissing + ")"
			default:
				return "••••••••  (" + messages.SettingsEncryptedLocal + ")"
			}
		}
		return messages.SettingsNotConfigured
	}
	if field.kind == "passphrase" {
		if field.value == "" {
			if s.editing && s.selected == index {
				return "▌"
			}
			if s.vaultStatus == "unlocked" && !s.tokenChanged {
				return messages.SettingsPassphraseOptional
			}
			return messages.SettingsPassphraseHint
		}
		dots := strings.Repeat("•", min(16, len([]rune(field.value))))
		if s.editing && s.selected == index {
			return dots + "▌"
		}
		return dots
	}
	if s.editing && s.selected == index {
		return settingsEditableValue(field.value, s.cursor, s.selectAll, limit)
	}
	return settingsVisibleValue(field.value, false, limit)
}

func settingsRestartNote(s *settingsState, index int, messages *i18n.Messages) string {
	pending := false
	switch index {
	case settingsMPRIS:
		pending = (s.fields[index].value == "true") != s.active.MprisEnabled
	case settingsMPVPath:
		pending = strings.TrimSpace(s.fields[index].value) != s.active.MpvPath
	case settingsDatabasePath:
		pending = strings.TrimSpace(s.fields[index].value) != s.active.DatabasePath
	}
	if pending {
		return messages.SettingsPendingRestart
	}
	return ""
}

func settingsEditableValue(value string, cursor int, selectAll bool, limit int) string {
	runes := []rune(value)
	cursor = max(0, min(cursor, len(runes)))
	if selectAll {
		return "⟦" + settingsVisibleValue(value, false, max(1, limit-2)) + "⟧"
	}
	withCursor := append(append([]rune{}, runes[:cursor]...), append([]rune{'▌'}, runes[cursor:]...)...)
	if len(withCursor) <= limit {
		return string(withCursor)
	}
	start := max(0, cursor-limit/2)
	end := min(len(withCursor), start+limit)
	start = max(0, end-limit)
	visible := string(withCursor[start:end])
	if start > 0 {
		visible = "…" + string([]rune(visible)[1:])
	}
	if end < len(withCursor) {
		visibleRunes := []rune(visible)
		visible = string(visibleRunes[:len(visibleRunes)-1]) + "…"
	}
	return visible
}

func settingsVisibleValue(value string, _ bool, limit int) string {
	runes := []rune(value)
	if limit <= 0 {
		return ""
	}
	if len(runes) <= limit {
		return value
	}
	return string(runes[:max(0, limit-1)]) + "…"
}

func settingsLabel(index int, messages *i18n.Messages) string {
	labels := []string{
		messages.SettingsMusicDirs, messages.SettingsScanStartup, messages.SettingsDefaultVolume,
		messages.SettingsLanguage, messages.SettingsLyricsOffset, messages.SettingsMPRIS,
		messages.SettingsLBEnabled, messages.SettingsLBAPI, messages.SettingsLBKeyringCache, messages.SettingsLBToken,
		messages.SettingsLBPassphrase, messages.SettingsLBPassphraseConfirm,
		messages.SettingsMPVPath, messages.SettingsDatabasePath,
	}
	return labels[index]
}
