package tui

import (
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// displayText converts input data to a single line of terminal-safe text.
func displayText(value string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\r', r == '\t', r == '\u2028', r == '\u2029':
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		default:
			return r
		}
	}, ansi.Strip(value))
}

func padToWidth(s string, targetWidth int) string {
	w := ansi.StringWidth(s)
	if w >= targetWidth {
		return truncateToWidth(s, targetWidth)
	}
	return s + strings.Repeat(" ", targetWidth-w)
}

func truncateToWidth(s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= maxWidth {
		return s
	}
	if maxWidth <= 3 {
		return ansi.Truncate(s, maxWidth, "")
	}
	return ansi.Truncate(s, maxWidth, "...")
}

func truncateString(s string, maxLen int) string {
	return truncateToWidth(s, maxLen)
}
