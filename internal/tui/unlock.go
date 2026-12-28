package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"music/internal/app"
)

const maxUnlockPassphraseRunes = 1024

type unlockState struct {
	passphrase []rune
	unlocking  bool
	errorMsg   string
	generation uint64
}

func (u *unlockState) clearPassphrase() {
	if u == nil {
		return
	}
	clear(u.passphrase)
	u.passphrase = nil
}

type vaultUnlockResultMsg struct {
	generation uint64
	err        error
}

func (m *Model) openUnlockModal() tea.Cmd {
	if m.app == nil || !m.app.IsVaultLocked() {
		m.notify(m.i18n.LBVaultNotLocked)
		return nil
	}
	m.showUnlock = true
	m.unlock = &unlockState{}
	return m.coverManager.ForceClearCmd()
}

func (m Model) closeUnlockModal(skipped bool) (tea.Model, tea.Cmd) {
	if m.unlock != nil {
		m.unlock.clearPassphrase()
	}
	m.showUnlock = false
	m.unlock = nil
	if skipped {
		m.notify(m.i18n.UnlockSkipped)
	}
	if m.selectedAlbum != nil {
		return m, m.loadAlbumCoverCmd(m.selectedAlbum)
	}
	return m, nil
}

func (m Model) handleUnlockKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.unlock == nil {
		m.unlock = &unlockState{}
	}
	u := m.unlock
	key := msg.String()
	if key == "esc" {
		return m.closeUnlockModal(true)
	}
	if u.unlocking {
		return m, nil
	}
	switch key {
	case "enter":
		if len(u.passphrase) == 0 {
			u.errorMsg = m.i18n.UnlockInvalidPass
			return m, nil
		}
		passBytes := make([]byte, 0, len(u.passphrase)*4)
		for _, r := range u.passphrase {
			passBytes = utf8.AppendRune(passBytes, r)
		}
		u.clearPassphrase()
		u.unlocking = true
		u.errorMsg = ""
		u.generation++
		generation := u.generation
		application := m.app
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			err := application.UnlockVault(ctx, passBytes)
			return vaultUnlockResultMsg{generation: generation, err: err}
		}
	case "backspace":
		if len(u.passphrase) > 0 {
			u.passphrase[len(u.passphrase)-1] = 0
			u.passphrase = u.passphrase[:len(u.passphrase)-1]
			u.errorMsg = ""
		}
	case "ctrl+u":
		u.clearPassphrase()
		u.errorMsg = ""
	default:
		if ch := getPrintableChar(msg); ch != "" {
			for _, r := range ch {
				if len(u.passphrase) >= maxUnlockPassphraseRunes {
					break
				}
				u.passphrase = append(u.passphrase, r)
			}
			u.errorMsg = ""
		}
	}
	return m, nil
}

func (m Model) handleUnlockPaste(content string) (tea.Model, tea.Cmd) {
	if m.unlock == nil || m.unlock.unlocking {
		return m, nil
	}
	content = strings.TrimRight(content, "\r\n")
	for _, r := range content {
		if len(m.unlock.passphrase) >= maxUnlockPassphraseRunes {
			break
		}
		if r == '\r' || r == '\n' || unicode.IsControl(r) {
			continue
		}
		m.unlock.passphrase = append(m.unlock.passphrase, r)
	}
	m.unlock.errorMsg = ""
	return m, nil
}

func (m Model) handleVaultUnlockResult(msg vaultUnlockResultMsg) (tea.Model, tea.Cmd) {
	if !m.showUnlock || m.unlock == nil || msg.generation != m.unlock.generation {
		return m, nil
	}
	m.unlock.unlocking = false
	if msg.err != nil {
		var settingsErr *app.SettingsError
		if errors.As(msg.err, &settingsErr) && settingsErr.Code == app.SettingsErrVaultInvalidPass {
			m.unlock.errorMsg = m.i18n.UnlockInvalidPass
		} else if errors.As(msg.err, &settingsErr) && settingsErr.Code == app.SettingsErrLBOriginMismatch {
			m.notify(m.i18n.LBVaultOriginMismatch)
			return m.closeUnlockModal(false)
		} else {
			m.unlock.errorMsg = fmt.Sprintf(m.i18n.OperationError, msg.err)
		}
		return m, nil
	}
	m.notify(m.i18n.LBVaultUnlocked)
	return m.closeUnlockModal(false)
}

func (m Model) renderUnlockModal() string {
	u := m.unlock
	if u == nil {
		u = &unlockState{}
	}
	masked := strings.Repeat("•", min(24, len(u.passphrase))) + "▌"
	if u.unlocking {
		masked = m.i18n.Unlocking
	}
	title := lipgloss.NewStyle().Bold(true).Render(m.i18n.UnlockTitle)
	hint := lipgloss.NewStyle().Faint(true).Render(m.i18n.UnlockHint)
	lines := []string{
		title,
		"",
		m.i18n.UnlockPrompt,
		"",
		m.i18n.UnlockPassLabel + " " + masked,
	}
	if u.errorMsg != "" {
		lines = append(lines, "", lipgloss.NewStyle().Bold(true).Render(u.errorMsg))
	}
	lines = append(lines, "", hint)
	modal := UnlockModalStyle.Render(strings.Join(lines, "\n"))
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, modal, lipgloss.WithWhitespaceChars(" "))
}
