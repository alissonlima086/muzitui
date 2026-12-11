package tui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbletea/v2"

	"music/internal/app"
	"music/internal/config"
	"music/internal/i18n"
)

const maxSettingsPasteRunes = 64 * 1024

var (
	errSettingsInvalidVolume = errors.New("invalid_volume")
	errSettingsInvalidLyrics = errors.New("invalid_lyrics_offset")
)

const (
	settingsActionFields  = -1
	settingsActionSave    = 0
	settingsActionDiscard = 1
	settingsActionTest    = 2
)

const (
	settingsMusicDirs = iota
	settingsScanStartup
	settingsDefaultVolume
	settingsLanguage
	settingsLyricsOffset
	settingsMPRIS
	settingsLBEnabled
	settingsLBAPI
	settingsLBKeyringCache
	settingsLBToken
	settingsLBPassphrase
	settingsLBPassphraseConfirm
	settingsMPVPath
	settingsDatabasePath
)

var settingsPages = [][]int{
	{settingsMusicDirs, settingsScanStartup, settingsDefaultVolume, settingsLanguage, settingsLyricsOffset},
	{settingsLBEnabled, settingsLBAPI, settingsLBKeyringCache, settingsLBToken, settingsLBPassphrase, settingsLBPassphraseConfirm},
	{settingsMPRIS, settingsMPVPath, settingsDatabasePath},
}

type settingsField struct {
	value string
	kind  string
}

type settingsHitbox struct {
	kind       string
	page       int
	field      int
	dirIndex   int
	action     int
	x1, x2     int
	y1, y2     int
	valueStart int
}

type settingsState struct {
	fields           []settingsField
	musicDirs        []string
	selectedDir      int
	selected         int
	page             int
	action           int
	editing          bool
	editOriginal     string
	editTokenChanged bool
	cursor           int
	selectAll        bool
	tokenChanged     bool
	vaultStatus      string
	dirty            bool
	confirmDiscard   bool
	errorMsg         string
	fieldErrors      map[int]string
	testing          bool
	testMessage      string
	testOK           bool
	testGeneration   uint64
	originalSnapshot string
	active           *config.Config
	hitboxes         []settingsHitbox
	browsing         bool
	browsePath       string
	browseEntries    []string
	browseSelected   int
	browseError      string
}

type settingsConnectionTestMsg struct {
	generation uint64
	username   string
	err        error
}

func newSettingsState(cfg *config.Config) *settingsState {
	return newSettingsStateWithActive(cfg, cfg)
}

func newSettingsStateWithActive(cfg, active *config.Config) *settingsState {
	vaultStatus := "unconfigured"
	if cfg != nil && cfg.ListenBrainzTokenConfigured {
		vaultStatus = "unlocked"
	}
	return newSettingsStateWithVault(cfg, active, vaultStatus)
}

func newSettingsStateWithVault(cfg, active *config.Config, vaultStatus string) *settingsState {
	configured := ""
	if cfg.ListenBrainzTokenConfigured {
		configured = "configured"
	}
	dirs := append([]string(nil), cfg.MusicDirs...)
	dirValue := ""
	if len(dirs) > 0 {
		dirValue = dirs[0]
	}
	s := &settingsState{
		action:      settingsActionFields,
		musicDirs:   dirs,
		active:      cloneSettingsConfig(active),
		vaultStatus: vaultStatus,
		fieldErrors: make(map[int]string),
		fields: []settingsField{
			{value: dirValue, kind: "dirs"},
			{value: strconv.FormatBool(cfg.ScanOnStartup), kind: "bool"},
			{value: strconv.Itoa(cfg.DefaultVolume), kind: "number"},
			{value: cfg.Language, kind: "language"},
			{value: strconv.Itoa(cfg.LyricsOffsetMs), kind: "number"},
			{value: strconv.FormatBool(cfg.MprisEnabled), kind: "bool"},
			{value: strconv.FormatBool(cfg.ListenBrainzEnabled), kind: "bool"},
			{value: cfg.ListenBrainzAPIURL, kind: "text"},
			{value: strconv.FormatBool(cfg.ListenBrainzKeyringCache), kind: "bool"},
			{value: configured, kind: "secret"},
			{value: "", kind: "passphrase"},
			{value: "", kind: "passphrase"},
			{value: cfg.MpvPath, kind: "text"},
			{value: cfg.DatabasePath, kind: "text"},
		},
	}
	s.originalSnapshot = s.snapshot()
	s.refreshDirty()
	return s
}

func cloneSettingsConfig(cfg *config.Config) *config.Config {
	if cfg == nil {
		return &config.Config{}
	}
	copy := *cfg
	copy.MusicDirs = append([]string(nil), cfg.MusicDirs...)
	return &copy
}

func (s *settingsState) snapshot() string {
	values := make([]string, 0, len(s.fields)+len(s.musicDirs)+1)
	for i, field := range s.fields {
		if i != settingsMusicDirs {
			values = append(values, field.value)
		}
	}
	values = append(values, s.musicDirs...)
	values = append(values, strconv.FormatBool(s.tokenChanged))
	return strings.Join(values, "\x00")
}

func (s *settingsState) refreshDirty() {
	s.dirty = s.snapshot() != s.originalSnapshot
	if s.dirty {
		s.confirmDiscard = false
	}
}

func (s *settingsState) visibleActions() []int {
	if s.page == 1 {
		return []int{settingsActionSave, settingsActionDiscard, settingsActionTest}
	}
	return []int{settingsActionSave, settingsActionDiscard}
}

func (s *settingsState) selectPage(page int) {
	if page < 0 || page >= len(settingsPages) {
		return
	}
	s.commitEdit()
	s.page = page
	s.selected = settingsPages[page][0]
	s.action = settingsActionFields
	s.selectAll = false
	s.errorMsg = ""
}

func (s *settingsState) moveFocus(delta int) {
	s.commitEdit()
	visible := settingsPages[s.page]
	actions := s.visibleActions()
	position := 0
	if s.action >= 0 {
		position = len(visible)
		for i, action := range actions {
			if action == s.action {
				position += i
				break
			}
		}
	} else {
		for i, field := range visible {
			if field == s.selected {
				position = i
				break
			}
		}
	}
	total := len(visible) + len(actions)
	position = (position + delta + total) % total
	if position < len(visible) {
		s.selected = visible[position]
		s.action = settingsActionFields
	} else {
		s.action = actions[position-len(visible)]
	}
	s.errorMsg = ""
}

func (s *settingsState) beginEdit(field int, cursor int, selectAll bool) {
	s.selected = field
	s.action = settingsActionFields
	if field == settingsMusicDirs {
		if len(s.musicDirs) == 0 {
			s.musicDirs = append(s.musicDirs, "")
			s.selectedDir = 0
		}
		s.selectedDir = max(0, min(s.selectedDir, len(s.musicDirs)-1))
		s.fields[field].value = s.musicDirs[s.selectedDir]
	}
	s.editOriginal = s.fields[field].value
	s.editTokenChanged = s.tokenChanged
	s.editing = true
	s.cursor = max(0, min(cursor, len([]rune(s.fields[field].value))))
	s.selectAll = selectAll
	if s.fields[field].kind == "secret" && !s.tokenChanged {
		s.fields[field].value = ""
		s.cursor = 0
		s.selectAll = false
		s.tokenChanged = true
		s.refreshDirty()
	}
}

func (s *settingsState) commitEdit() {
	if !s.editing {
		return
	}
	if s.selected == settingsMusicDirs && len(s.musicDirs) > 0 {
		s.musicDirs[s.selectedDir] = strings.TrimSpace(s.fields[settingsMusicDirs].value)
	}
	s.editing = false
	s.selectAll = false
	s.refreshDirty()
}

func (s *settingsState) cancelEdit() {
	if !s.editing {
		return
	}
	s.fields[s.selected].value = s.editOriginal
	if s.selected == settingsLBToken {
		s.tokenChanged = s.editTokenChanged
	}
	if s.selected == settingsMusicDirs && len(s.musicDirs) > 0 {
		s.musicDirs[s.selectedDir] = s.editOriginal
	}
	s.editing = false
	s.selectAll = false
	s.refreshDirty()
}

func (s *settingsState) insertText(text string) {
	field := &s.fields[s.selected]
	runes := []rune(field.value)
	if s.selectAll {
		runes = nil
		s.cursor = 0
		s.selectAll = false
	}
	insert := []rune(text)
	s.cursor = max(0, min(s.cursor, len(runes)))
	runes = append(runes[:s.cursor], append(insert, runes[s.cursor:]...)...)
	s.cursor += len(insert)
	field.value = string(runes)
	if s.selected == settingsMusicDirs && len(s.musicDirs) > 0 {
		s.musicDirs[s.selectedDir] = field.value
	}
	if s.selected == settingsLBToken {
		s.tokenChanged = true
	}
	delete(s.fieldErrors, s.selected)
	s.refreshDirty()
}

func (s *settingsState) deleteSelectionOrRune(backward bool) {
	field := &s.fields[s.selected]
	runes := []rune(field.value)
	s.cursor = max(0, min(s.cursor, len(runes)))
	if s.selectAll {
		field.value = ""
		s.cursor = 0
		s.selectAll = false
	} else if backward && s.cursor > 0 {
		runes = append(runes[:s.cursor-1], runes[s.cursor:]...)
		s.cursor--
		field.value = string(runes)
	} else if !backward && s.cursor < len(runes) {
		runes = append(runes[:s.cursor], runes[s.cursor+1:]...)
		field.value = string(runes)
	}
	if s.selected == settingsMusicDirs && len(s.musicDirs) > 0 {
		s.musicDirs[s.selectedDir] = field.value
	}
	if s.selected == settingsLBToken {
		s.tokenChanged = true
	}
	delete(s.fieldErrors, s.selected)
	s.refreshDirty()
}

func (s *settingsState) addDirectory() {
	s.commitEdit()
	s.musicDirs = append(s.musicDirs, "")
	s.selectedDir = len(s.musicDirs) - 1
	s.fields[settingsMusicDirs].value = ""
	s.beginEdit(settingsMusicDirs, 0, false)
	s.refreshDirty()
}

func (s *settingsState) removeDirectory() {
	if len(s.musicDirs) == 0 {
		return
	}
	s.commitEdit()
	s.musicDirs = append(s.musicDirs[:s.selectedDir], s.musicDirs[s.selectedDir+1:]...)
	if len(s.musicDirs) == 0 {
		s.selectedDir = 0
		s.fields[settingsMusicDirs].value = ""
	} else {
		s.selectedDir = min(s.selectedDir, len(s.musicDirs)-1)
		s.fields[settingsMusicDirs].value = s.musicDirs[s.selectedDir]
	}
	s.refreshDirty()
}

func (m Model) handleSettingsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s := m.settings
	if s.browsing {
		return m.handleDirectoryBrowserKey(msg)
	}
	key := msg.String()
	if s.editing {
		switch key {
		case "esc":
			s.cancelEdit()
		case "enter":
			s.commitEdit()
		case "tab":
			s.commitEdit()
			s.moveFocus(1)
		case "shift+tab":
			s.commitEdit()
			s.moveFocus(-1)
		case "left":
			if s.selectAll {
				s.cursor, s.selectAll = 0, false
			} else if s.cursor > 0 {
				s.cursor--
			}
		case "right":
			if s.selectAll {
				s.cursor, s.selectAll = len([]rune(s.fields[s.selected].value)), false
			} else if s.cursor < len([]rune(s.fields[s.selected].value)) {
				s.cursor++
			}
		case "home":
			s.cursor, s.selectAll = 0, false
		case "end":
			s.cursor, s.selectAll = len([]rune(s.fields[s.selected].value)), false
		case "ctrl+a":
			s.selectAll = true
		case "ctrl+u":
			s.fields[s.selected].value = ""
			s.cursor, s.selectAll = 0, false
			s.deleteSelectionOrRune(false)
		case "backspace":
			s.deleteSelectionOrRune(true)
		case "delete":
			s.deleteSelectionOrRune(false)
		default:
			if text := getPrintableChar(msg); text != "" {
				s.insertText(text)
			}
		}
		return m, nil
	}

	switch key {
	case "esc", "q":
		if s.dirty && !s.confirmDiscard {
			s.confirmDiscard = true
			s.errorMsg = m.i18n.SettingsDiscardConfirm
			return m, nil
		}
		return m.closeSettings()
	case "ctrl+s", "f2", "s", "S":
		return m.finishSettingsSave()
	case "j", "down", "tab":
		s.moveFocus(1)
	case "k", "up", "shift+tab":
		s.moveFocus(-1)
	case "left":
		s.selectPage((s.page - 1 + len(settingsPages)) % len(settingsPages))
	case "right":
		s.selectPage((s.page + 1) % len(settingsPages))
	case "1", "2", "3":
		s.selectPage(int(key[0] - '1'))
	case "a":
		if s.selected == settingsMusicDirs && s.action < 0 {
			s.addDirectory()
		}
	case "d":
		if s.selected == settingsMusicDirs && s.action < 0 {
			s.removeDirectory()
		}
	case "b":
		if s.selected == settingsMusicDirs && s.action < 0 {
			s.openDirectoryBrowser(m.i18n)
		}
	case "space", "enter", "e":
		if s.action == settingsActionSave {
			return m.finishSettingsSave()
		}
		if s.action == settingsActionDiscard {
			return m.closeSettings()
		}
		if s.action == settingsActionTest {
			return m.startSettingsConnectionTest()
		}
		field := &s.fields[s.selected]
		switch field.kind {
		case "bool":
			field.value = strconv.FormatBool(field.value != "true")
			s.refreshDirty()
		case "language":
			if field.value == "pt" {
				field.value = "en"
			} else {
				field.value = "pt"
			}
			s.refreshDirty()
		default:
			s.beginEdit(s.selected, len([]rune(field.value)), true)
		}
	}
	return m, nil
}

func (m Model) closeSettings() (tea.Model, tea.Cmd) {
	if m.settings != nil {
		for _, idx := range []int{settingsLBToken, settingsLBPassphrase, settingsLBPassphraseConfirm} {
			if idx < len(m.settings.fields) {
				m.settings.fields[idx].value = ""
			}
		}
		m.settings.editOriginal = ""
	}
	m.showSettings = false
	m.settings = nil
	if m.selectedAlbum != nil {
		return m, m.loadAlbumCoverCmd(m.selectedAlbum)
	}
	return m, nil
}

func (m Model) finishSettingsSave() (tea.Model, tea.Cmd) {
	m.settings.commitEdit()
	m.settings.fieldErrors = make(map[int]string)
	if err := m.saveSettings(); err != nil {
		m.applySettingsError(err)
		m.settings.action = settingsActionSave
		return m, nil
	}
	m.i18n = m.app.Messages()
	m.lyricsLeadOffset = float64(m.app.LyricsOffsetMs()) / 1000
	if m.app.TakeCacheWarning() {
		m.notify(m.i18n.LBCacheCleanupPending)
	} else if m.app.HasPendingRestart() {
		m.statusMsg = m.i18n.SettingsSavedRestart
	} else {
		m.statusMsg = m.i18n.SettingsSaved
	}
	return m.closeSettings()
}

func (m *Model) applySettingsError(err error) {
	message := settingsErrorMessage(m.app.Messages(), err)
	m.settings.errorMsg = message
	field := -1
	if errors.Is(err, errSettingsInvalidVolume) {
		field = settingsDefaultVolume
	} else if errors.Is(err, errSettingsInvalidLyrics) {
		field = settingsLyricsOffset
	} else {
		var settingsErr *app.SettingsError
		if errors.As(err, &settingsErr) {
			switch settingsErr.Code {
			case app.SettingsErrRequiredDir, app.SettingsErrInvalidDir:
				field = settingsMusicDirs
			case app.SettingsErrVolumeRange:
				field = settingsDefaultVolume
			case app.SettingsErrLBURL, app.SettingsErrLBHTTPS, app.SettingsErrLBOriginMismatch:
				field = settingsLBAPI
			case app.SettingsErrLBToken, app.SettingsErrLBInvalid, app.SettingsErrVaultLocked, app.SettingsErrInsecureVaultDir:
				field = settingsLBToken
			case app.SettingsErrPassphraseRequired, app.SettingsErrPassphraseWeak:
				field = settingsLBPassphrase
			case app.SettingsErrPassphraseMismatch:
				field = settingsLBPassphraseConfirm
			}
		}
	}
	if field >= 0 {
		m.settings.fieldErrors[field] = message
		for page, fields := range settingsPages {
			for _, candidate := range fields {
				if candidate == field {
					m.settings.selectPage(page)
					m.settings.selected = field
					m.settings.errorMsg = message
				}
			}
		}
	}
}

func (m Model) handleSettingsPaste(content string) (tea.Model, tea.Cmd) {
	if m.settings == nil || m.settings.action >= 0 {
		return m, nil
	}
	field := &m.settings.fields[m.settings.selected]
	if field.kind == "bool" || field.kind == "language" {
		m.settings.errorMsg = m.i18n.SettingsTextRejected
		return m, nil
	}
	value := sanitizeSettingsPaste(content, m.settings.selected == settingsMusicDirs)
	if value == "" {
		return m, nil
	}
	if m.settings.selected == settingsMusicDirs {
		paths := splitSettingsPaths(value)
		if len(paths) == 0 {
			return m, nil
		}
		m.settings.musicDirs = paths
		m.settings.selectedDir = 0
		value = paths[0]
	}
	if !m.settings.editing {
		m.settings.editOriginal = field.value
		m.settings.editTokenChanged = m.settings.tokenChanged
	}
	field.value = value
	m.settings.editing = true
	m.settings.cursor = len([]rune(value))
	m.settings.selectAll = false
	m.settings.errorMsg = ""
	if m.settings.selected == settingsLBToken {
		m.settings.tokenChanged = true
	}
	m.settings.refreshDirty()
	return m, nil
}

func sanitizeSettingsPaste(content string, multiplePaths bool) string {
	content = strings.TrimRight(content, "\r\n")
	var builder strings.Builder
	runeCount := 0
	for _, r := range content {
		if runeCount >= maxSettingsPasteRunes {
			break
		}
		switch r {
		case '\r':
			continue
		case '\n':
			if multiplePaths {
				builder.WriteString("; ")
			} else {
				builder.WriteRune(' ')
			}
		case '\t':
			builder.WriteRune(' ')
		default:
			if !unicode.IsControl(r) {
				builder.WriteRune(r)
			}
		}
		runeCount++
	}
	return builder.String()
}

func (m *Model) saveSettings() error {
	s := m.settings
	current := m.app.SettingsSnapshot()
	next := &config.Config{
		ConfigPath:                  current.ConfigPath,
		CoverCacheDir:               current.CoverCacheDir,
		ListenBrainzTokenConfigured: current.ListenBrainzTokenConfigured,
		MusicDirs:                   cleanSettingsDirs(s.musicDirs),
		ScanOnStartup:               s.fields[settingsScanStartup].value == "true",
		MpvPath:                     strings.TrimSpace(s.fields[settingsMPVPath].value),
		ListenBrainzEnabled:         s.fields[settingsLBEnabled].value == "true",
		ListenBrainzAPIURL:          strings.TrimSpace(s.fields[settingsLBAPI].value),
		ListenBrainzKeyringCache:    s.fields[settingsLBKeyringCache].value == "true",
		Language:                    strings.TrimSpace(s.fields[settingsLanguage].value),
		MprisEnabled:                s.fields[settingsMPRIS].value == "true",
		DatabasePath:                strings.TrimSpace(s.fields[settingsDatabasePath].value),
	}
	var err error
	next.DefaultVolume, err = strconv.Atoi(strings.TrimSpace(s.fields[settingsDefaultVolume].value))
	if err != nil {
		return errSettingsInvalidVolume
	}
	next.LyricsOffsetMs, err = strconv.Atoi(strings.TrimSpace(s.fields[settingsLyricsOffset].value))
	if err != nil {
		return errSettingsInvalidLyrics
	}
	var changedToken *string
	if s.tokenChanged {
		value := s.fields[settingsLBToken].value
		changedToken = &value
	}
	passphrase := s.fields[settingsLBPassphrase].value
	confirm := s.fields[settingsLBPassphraseConfirm].value
	if passphrase != "" || confirm != "" {
		if passphrase != confirm {
			return &app.SettingsError{Code: app.SettingsErrPassphraseMismatch}
		}
	}
	var newPassphrase *string
	if passphrase != "" {
		newPassphrase = &passphrase
	}
	return m.app.SaveSettings(next, changedToken, newPassphrase)
}

func cleanSettingsDirs(dirs []string) []string {
	result := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		if trimmed := strings.TrimSpace(dir); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func (m Model) startSettingsConnectionTest() (tea.Model, tea.Cmd) {
	s := m.settings
	if s.testing {
		return m, nil
	}
	s.commitEdit()
	s.testing = true
	s.testMessage = m.i18n.SettingsTesting
	s.testOK = false
	s.testGeneration++
	generation := s.testGeneration
	apiURL := strings.TrimSpace(s.fields[settingsLBAPI].value)
	var token *string
	if s.tokenChanged {
		value := s.fields[settingsLBToken].value
		token = &value
	}
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		username, err := m.app.TestListenBrainzConnection(ctx, apiURL, token)
		return settingsConnectionTestMsg{generation: generation, username: username, err: err}
	}
}

func (m Model) handleSettingsConnectionResult(msg settingsConnectionTestMsg) (tea.Model, tea.Cmd) {
	if m.settings == nil || msg.generation != m.settings.testGeneration {
		return m, nil
	}
	m.settings.testing = false
	if msg.err != nil {
		m.settings.testOK = false
		var settingsErr *app.SettingsError
		if errors.As(msg.err, &settingsErr) {
			m.settings.testMessage = fmt.Sprintf(m.i18n.SettingsTestFailure, settingsErrorMessage(m.i18n, msg.err))
		} else {
			m.settings.testMessage = fmt.Sprintf(m.i18n.SettingsTestFailure, msg.err)
		}
		return m, nil
	}
	m.settings.testOK = true
	m.settings.testMessage = fmt.Sprintf(m.i18n.SettingsTestSuccess, msg.username)
	return m, nil
}

func settingsErrorMessage(messages *i18n.Messages, err error) string {
	if errors.Is(err, errSettingsInvalidVolume) {
		return messages.SettingsErrVolume
	}
	if errors.Is(err, errSettingsInvalidLyrics) {
		return messages.SettingsErrLyrics
	}
	var settingsErr *app.SettingsError
	if !errors.As(err, &settingsErr) {
		return messages.SettingsErrGeneric
	}
	switch settingsErr.Code {
	case app.SettingsErrRequiredDir:
		return messages.SettingsErrRequiredDir
	case app.SettingsErrInvalidDir:
		return fmt.Sprintf(messages.SettingsErrInvalidDir, settingsErr.Detail)
	case app.SettingsErrVolumeRange:
		return messages.SettingsErrVolumeRange
	case app.SettingsErrLBURL:
		return messages.SettingsErrLBURL
	case app.SettingsErrLBHTTPS:
		return messages.SettingsErrLBHTTPS
	case app.SettingsErrLBToken:
		return messages.SettingsErrLBToken
	case app.SettingsErrLBInvalid:
		return messages.SettingsErrLBInvalid
	case app.SettingsErrLBOriginMismatch:
		return messages.SettingsErrLBOriginMismatch
	case app.SettingsErrPassphraseRequired:
		return messages.SettingsErrPassRequired
	case app.SettingsErrPassphraseWeak:
		return messages.SettingsErrPassWeak
	case app.SettingsErrPassphraseMismatch:
		return messages.SettingsErrPassMismatch
	case app.SettingsErrVaultLocked:
		return messages.SettingsErrVaultLocked
	case app.SettingsErrInsecureVaultDir:
		return messages.SettingsErrInsecureVaultDir
	case app.SettingsErrEncrypt:
		return messages.SettingsErrEncrypt
	default:
		return messages.SettingsErrGeneric
	}
}

func splitSettingsPaths(value string) []string {
	parts := strings.FieldsFunc(value, func(r rune) bool { return r == ';' || r == '\n' })
	return cleanSettingsDirs(parts)
}
