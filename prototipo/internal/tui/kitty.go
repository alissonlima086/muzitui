package tui

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
)

// IsKittySupported checks if current terminal supports Kitty Graphics Protocol.
func IsKittySupported() bool {
	if os.Getenv("KITTY_WINDOW_ID") != "" {
		return true
	}
	term := os.Getenv("TERM")
	if term == "xterm-kitty" {
		return true
	}
	termProg := strings.ToLower(os.Getenv("TERM_PROGRAM"))
	if strings.Contains(termProg, "ghostty") || strings.Contains(termProg, "wezterm") {
		return true
	}
	return false
}

// KittyImageSequence generates the Kitty Graphics escape sequence for an image file.
// Uses t=f (local file path) with base64 encoded path.
func KittyImageSequence(filePath string, cols int, rows int) string {
	if filePath == "" || !IsKittySupported() {
		return ""
	}

	encodedPath := base64.StdEncoding.EncodeToString([]byte(filePath))
	return fmt.Sprintf("\x1b_Ga=T,f=100,t=f,c=%d,r=%d,m=0;%s\x1b\\", cols, rows, encodedPath)
}

// TextCoverBox renders a stylish textual album card fallback.
func TextCoverBox(albumTitle string, artistName string, year int, trackCount int, durationStr string) string {
	if albumTitle == "" {
		albumTitle = "Nenhum álbum selecionado"
	}
	if artistName == "" {
		artistName = "—"
	}

	yearStr := ""
	if year > 0 {
		yearStr = fmt.Sprintf(" (%d)", year)
	}

	meta := ""
	if trackCount > 0 {
		meta = fmt.Sprintf("%d faixas", trackCount)
		if durationStr != "" {
			meta += " • " + durationStr
		}
	}

	box := fmt.Sprintf(
		"┌──────────────────────────────────────────────┐\n"+
			"│  [ ♫ COVER ] %-32s│\n"+
			"│  Álbum:      %-32s│\n"+
			"│  Artista:    %-32s│\n"+
			"│  Info:       %-32s│\n"+
			"└──────────────────────────────────────────────┘",
		truncateString(albumTitle+yearStr, 32),
		truncateString(albumTitle, 32),
		truncateString(artistName, 32),
		truncateString(meta, 32),
	)

	return box
}

func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}
