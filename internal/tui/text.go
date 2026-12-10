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
