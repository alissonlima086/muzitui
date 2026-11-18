package tui

import (
	"charm.land/lipgloss/v2"
)

var (
	// Color palette
	ColorPrimary   = lipgloss.Color("#7aa2f7") // soft blue
	ColorSecondary = lipgloss.Color("#bb9af7") // purple / mauve
	ColorSuccess   = lipgloss.Color("#9ece6a") // green
	ColorWarning   = lipgloss.Color("#e0af68") // amber / orange
	ColorDanger    = lipgloss.Color("#f7768e") // red / coral
	ColorMuted     = lipgloss.Color("#565f89") // slate gray
	ColorText      = lipgloss.Color("#c0caf5") // light foreground
	ColorHighlight = lipgloss.Color("#24283b") // selection background
	ColorBorder    = lipgloss.Color("#3b4261") // panel border

	// Header & Titles
	TitleStyle = lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorPrimary).
			Padding(0, 1)

	SubtitleStyle = lipgloss.NewStyle().
			Foreground(ColorMuted)

	StatusConnectedStyle = lipgloss.NewStyle().
				Foreground(ColorSuccess).
				Bold(true)

	StatusDisconnectedStyle = lipgloss.NewStyle().
				Foreground(ColorWarning).
				Bold(true)

	// Panel borders
	ActivePanelStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(ColorPrimary).
				Padding(0, 1)

	InactivePanelStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(ColorBorder).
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

	PlayingItemStyle = lipgloss.NewStyle().
				Bold(true).
				Foreground(ColorSuccess).
				Padding(0, 1)

	// Player bar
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

	// Modal & Overlays
	HelpModalStyle = lipgloss.NewStyle().
			Border(lipgloss.DoubleBorder()).
			BorderForeground(ColorSecondary).
			Background(lipgloss.Color("#1a1b26")).
			Padding(1, 2)

	SearchBoxStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(ColorPrimary).
			Padding(0, 1)
)
