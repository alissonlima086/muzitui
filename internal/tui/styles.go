package tui

import (
	"charm.land/lipgloss/v2"
)

var (
	// Modern palette
	ColorPrimary   = lipgloss.Color("#7aa2f7") // soft blue
	ColorSecondary = lipgloss.Color("#bb9af7") // purple / mauve
	ColorSuccess   = lipgloss.Color("#9ece6a") // green
	ColorWarning   = lipgloss.Color("#e0af68") // amber
	ColorDanger    = lipgloss.Color("#f7768e") // coral red
	ColorMuted     = lipgloss.Color("#565f89") // slate gray
	ColorText      = lipgloss.Color("#c0caf5") // foreground text
	ColorHighlight = lipgloss.Color("#24283b") // selection bg
	ColorBorder    = lipgloss.Color("#3b4261") // panel border

	// Title & Subtitles
	AppTitleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorPrimary).
			Padding(0, 1)

	SubtitleStyle = lipgloss.NewStyle().
			Foreground(ColorMuted)

	StatusTagStyle = lipgloss.NewStyle().
			Foreground(ColorSuccess).
			Bold(true)

	StatusScanningStyle = lipgloss.NewStyle().
				Foreground(ColorWarning).
				Bold(true)

	// Borders
	ActivePanelStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(ColorPrimary).
				Padding(0, 1)

	InactivePanelStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(ColorBorder).
				Padding(0, 1)

	// Sidebar
	SidebarCategoryActive = lipgloss.NewStyle().
				Bold(true).
				Foreground(ColorPrimary).
				Background(ColorHighlight).
				Padding(0, 1)

	SidebarCategoryNormal = lipgloss.NewStyle().
				Foreground(ColorText).
				Padding(0, 1)

	// List items
	SelectedItemStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(ColorPrimary).
				Background(ColorHighlight).
				Padding(0, 1)

	NormalItemStyle = lipgloss.NewStyle().
			Foreground(ColorText).
			Padding(0, 1)

	HoveredItemStyle = lipgloss.NewStyle().
				Foreground(ColorText).
				Background(ColorBorder).
				Padding(0, 1)

	PlayingItemStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(ColorSuccess).
				Padding(0, 1)

	// Player
	PlayerBarStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorSecondary).
			Padding(0, 1)

	PlayerPlayingTag = lipgloss.NewStyle().
				Bold(true).
				Foreground(ColorSuccess)

	PlayerPausedTag = lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorWarning)

	PlayerStoppedTag = lipgloss.NewStyle().
				Foreground(ColorMuted)

	ProgressBarFilled = lipgloss.NewStyle().
				Foreground(ColorPrimary)

	ProgressBarEmpty = lipgloss.NewStyle().
				Foreground(ColorMuted)

	LyricStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorSecondary)

	// Modals & Floating Bars
	CommandBarStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorWarning).
			Padding(0, 1)

	SearchBarStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorPrimary).
			Padding(0, 1)

	HelpModalStyle = lipgloss.NewStyle().
			Border(lipgloss.DoubleBorder()).
			BorderForeground(ColorSecondary).
			Background(lipgloss.Color("#1a1b26")).
			Padding(1, 2)

	// UnlockModalStyle uses the terminal's own foreground and background so
	// passphrase prompts remain neutral and transparent across themes.
	UnlockModalStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				Padding(1, 2)
)
