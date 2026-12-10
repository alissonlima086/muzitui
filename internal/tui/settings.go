package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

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
	m.i18n = m.app.I18n.Messages()
	m.lyricsLeadOffset = float64(m.app.Config.LyricsOffsetMs) / 1000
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
	message := settingsErrorMessage(m.app.I18n.Messages(), err)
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
