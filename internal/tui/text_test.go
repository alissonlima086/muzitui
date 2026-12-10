package tui

import "testing"

func TestDisplayTextPreservesUnicodeAndRemovesTerminalFormatting(t *testing.T) {
	input := "\x1b[31mMúsica\x1b[0m\n東京\t🎵"
	if got, want := displayText(input), "Música 東京 🎵"; got != want {
		t.Fatalf("displayText(%q) = %q, want %q", input, got, want)
	}
}
