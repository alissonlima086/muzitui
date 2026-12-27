package tui

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"golang.org/x/image/draw"

	"music/internal/i18n"
	"music/internal/localfile"
)

const (
	CoverImageID          = 10 // Dedicated image ID for album cover in Kitty protocol
	MaxThumbnailCacheSize = 50 // Maximum in-memory cached thumbnail images
	maxCoverSourceBytes   = 20 << 20
	maxThumbnailBytes     = 10 << 20
	maxCoverPixels        = 40_000_000
)

// Messages for asynchronous cover management
type (
	CoverLoadedMsg struct {
		Generation     uint64
		SourcePath     string
		EscapeSequence string
		Row            int
		Col            int
		Cols           int
		Rows           int
	}

	CoverClearMsg struct{}
)

// CoverManager manages the lifecycle, caching, and Kitty graphics escape sequences for album covers.
type CoverManager struct {
	mu               sync.Mutex
	cacheDir         string
	generation       uint64
	activePath       string
	activeRow        int
	activeCol        int
	activeCols       int
	activeRows       int
	isDisplayed      bool
	isLoading        bool
	failedPath       string
	cachedThumbnails map[string][]byte
	thumbnailLRU     []string
}

// NewCoverManager creates a new CoverManager.
func NewCoverManager(cacheDir string) *CoverManager {
	if cacheDir == "" {
		home, _ := os.UserHomeDir()
		cacheDir = filepath.Join(home, ".cache", "music", "covers")
	}
	_ = os.MkdirAll(cacheDir, 0700)
	return &CoverManager{
		cacheDir:         cacheDir,
		cachedThumbnails: make(map[string][]byte),
		thumbnailLRU:     make([]string, 0, MaxThumbnailCacheSize),
	}
}

// Generation returns the current generation counter.
func (cm *CoverManager) Generation() uint64 {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	return cm.generation
}

// IsDisplayed returns whether an image is currently shown.
func (cm *CoverManager) IsDisplayed() bool {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	return cm.isDisplayed
}

// IsLoading returns whether a cover is currently being processed.
func (cm *CoverManager) IsLoading() bool {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	return cm.isLoading
}

// HasFailed returns whether the given path recently failed decoding/loading.
func (cm *CoverManager) HasFailed(path string) bool {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	return cm.failedPath == path && path != ""
}

// InvalidateDisplay marks the cover as not displayed (e.g. during resize or screen invalidation).
func (cm *CoverManager) InvalidateDisplay() {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.isDisplayed = false
}

// IsKittySupported checks if the current terminal supports the Kitty Graphics Protocol.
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

// ClearCmd generates a tea.Cmd that selectively removes the active album cover from the terminal if displayed.
func (cm *CoverManager) ClearCmd() tea.Cmd {
	cm.mu.Lock()
	cm.generation++
	wasDisplayed := cm.isDisplayed
	cm.isDisplayed = false
	cm.isLoading = false
	cm.activePath = ""
	cm.mu.Unlock()

	if !wasDisplayed || !IsKittySupported() {
		return nil
	}

	// \x1b_Ga=d,d=I,i=10\x1b\ deletes image ID 10 and all its placements
	clearSeq := fmt.Sprintf("\x1b_Ga=d,d=I,i=%d\x1b\\", CoverImageID)
	return tea.Raw(clearSeq)
}

// ForceClearCmd generates a tea.Cmd that unconditionally removes any cover image/placements from the terminal.
func (cm *CoverManager) ForceClearCmd() tea.Cmd {
	cm.mu.Lock()
	cm.generation++
	cm.isDisplayed = false
	cm.isLoading = false
	cm.activePath = ""
	cm.mu.Unlock()

	if !IsKittySupported() {
		return nil
	}

	clearSeq := fmt.Sprintf("\x1b_Ga=d,d=I,i=%d\x1b\\", CoverImageID)
	return tea.Raw(clearSeq)
}

// ClearTerminalCover emits the Kitty image removal sequence directly to stdout.
func ClearTerminalCover() {
	if IsKittySupported() {
		fmt.Printf("\x1b_Ga=d,d=I,i=%d\x1b\\", CoverImageID)
	}
}

// LoadCoverCmd generates an asynchronous tea.Cmd to process and transmit the album cover immediately.
func (cm *CoverManager) LoadCoverCmd(coverPath string, row, col, cellCols, cellRows int) tea.Cmd {
	return cm.DebouncedLoadCoverCmd(coverPath, row, col, cellCols, cellRows, 0)
}

// DebouncedLoadCoverCmd generates an asynchronous tea.Cmd with debouncing to avoid redundant image processing and premature placement during rapid window resizes.
func (cm *CoverManager) DebouncedLoadCoverCmd(coverPath string, row, col, cellCols, cellRows int, debounce time.Duration) tea.Cmd {
	if !IsKittySupported() || coverPath == "" {
		return cm.ClearCmd()
	}

	cm.mu.Lock()
	cm.generation++
	gen := cm.generation
	cm.isLoading = true
	cm.mu.Unlock()

	return func() tea.Msg {
		defer func() {
			cm.mu.Lock()
			if cm.generation == gen {
				cm.isLoading = false
			}
			cm.mu.Unlock()
		}()

		if debounce > 0 {
			time.Sleep(debounce)
		}

		if cm.Generation() > gen {
			return nil // Obsoleted by newer resize or clear event
		}

		pngData, err := cm.getOrGenerateThumbnail(coverPath, 320)
		if err != nil {
			cm.mu.Lock()
			cm.failedPath = coverPath
			cm.mu.Unlock()
			return nil
		}

		seq := cm.buildKittySequence(pngData, row, col, cellCols, cellRows)
		return CoverLoadedMsg{
			Generation:     gen,
			SourcePath:     coverPath,
			EscapeSequence: seq,
			Row:            row,
			Col:            col,
			Cols:           cellCols,
			Rows:           cellRows,
		}
	}
}

// SetDisplayed marks the image as currently displayed.
func (cm *CoverManager) SetDisplayed(path string, row, col, cols, rows int) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.isDisplayed = true
	cm.isLoading = false
	cm.failedPath = ""
	cm.activePath = path
	cm.activeRow = row
	cm.activeCol = col
	cm.activeCols = cols
	cm.activeRows = rows
}

// ThumbnailCacheSize returns current number of in-memory thumbnails.
func (cm *CoverManager) ThumbnailCacheSize() int {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	return len(cm.cachedThumbnails)
}

func (cm *CoverManager) getThumbnail(key string) ([]byte, bool) {
	data, ok := cm.cachedThumbnails[key]
	if !ok {
		return nil, false
	}
	cm.promoteThumbnailLRU(key)
	return data, true
}

func (cm *CoverManager) putThumbnail(key string, data []byte) {
	if _, ok := cm.cachedThumbnails[key]; ok {
		cm.cachedThumbnails[key] = data
		cm.promoteThumbnailLRU(key)
		return
	}
	for len(cm.cachedThumbnails) >= MaxThumbnailCacheSize && len(cm.thumbnailLRU) > 0 {
		oldest := cm.thumbnailLRU[0]
		cm.thumbnailLRU = cm.thumbnailLRU[1:]
		delete(cm.cachedThumbnails, oldest)
	}
	cm.cachedThumbnails[key] = data
	cm.thumbnailLRU = append(cm.thumbnailLRU, key)
}

func (cm *CoverManager) promoteThumbnailLRU(key string) {
	for i, k := range cm.thumbnailLRU {
		if k == key {
			cm.thumbnailLRU = append(cm.thumbnailLRU[:i], cm.thumbnailLRU[i+1:]...)
			break
		}
	}
	cm.thumbnailLRU = append(cm.thumbnailLRU, key)
}

// getOrGenerateThumbnail checks memory and disk cache for a scaled PNG, or generates it preserving aspect ratio.
func (cm *CoverManager) getOrGenerateThumbnail(srcPath string, maxDim int) ([]byte, error) {
	if maxDim < 100 {
		maxDim = 320
	}

	f, err := localfile.OpenRegular(srcPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sourceInfo, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if sourceInfo.Size() <= 0 || sourceInfo.Size() > maxCoverSourceBytes {
		return nil, fmt.Errorf("cover source size exceeds limit")
	}
	cacheIdentity := fmt.Sprintf("%s:%d:%d:%d", srcPath, sourceInfo.Size(), sourceInfo.ModTime().UnixNano(), maxDim)

	cm.mu.Lock()
	if data, ok := cm.getThumbnail(cacheIdentity); ok && len(data) > 0 {
		cm.mu.Unlock()
		return data, nil
	}
	cm.mu.Unlock()

	h := sha256.New()
	h.Write([]byte(cacheIdentity))
	cacheKey := hex.EncodeToString(h.Sum(nil))[:16]
	cacheFile := filepath.Join(cm.cacheDir, fmt.Sprintf("%s_thumb.png", cacheKey))

	if cached, err := localfile.OpenRegular(cacheFile); err == nil {
		data, readErr := io.ReadAll(io.LimitReader(cached, maxThumbnailBytes+1))
		_ = cached.Close()
		if readErr == nil && len(data) <= maxThumbnailBytes {
			config, configErr := png.DecodeConfig(bytes.NewReader(data))
			if configErr == nil && config.Width <= maxDim && config.Height <= maxDim {
				cm.mu.Lock()
				cm.putThumbnail(cacheIdentity, data)
				cm.mu.Unlock()
				return data, nil
			}
		}
	}

	// Check dimensions and decode the same bounded snapshot of the source.
	source, err := io.ReadAll(io.LimitReader(f, maxCoverSourceBytes+1))
	if err != nil {
		return nil, err
	}
	if len(source) > maxCoverSourceBytes {
		return nil, fmt.Errorf("cover source size exceeds limit")
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(source))
	if err != nil {
		return nil, err
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > maxCoverPixels/config.Height {
		return nil, fmt.Errorf("cover dimensions exceed limit")
	}
	srcImg, _, err := image.Decode(bytes.NewReader(source))
	if err != nil {
		return nil, err
	}

	bounds := srcImg.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil, fmt.Errorf("invalid image bounds")
	}

	// Maintain original aspect ratio without distortion
	targetW := maxDim
	targetH := maxDim
	if srcW > srcH {
		targetH = int(float64(maxDim) * float64(srcH) / float64(srcW))
	} else if srcH > srcW {
		targetW = int(float64(maxDim) * float64(srcW) / float64(srcH))
	}
	if targetW < 1 {
		targetW = 1
	}
	if targetH < 1 {
		targetH = 1
	}

	// High quality downsampling using CatmullRom bicubic filter
	dst := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
	draw.CatmullRom.Scale(dst, dst.Bounds(), srcImg, bounds, draw.Over, nil)

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, dst); err != nil {
		return nil, err
	}

	outBytes := buf.Bytes()
	_ = os.MkdirAll(cm.cacheDir, 0700)
	_ = localfile.ReplacePrivate(cacheFile, outBytes)

	cm.mu.Lock()
	cm.putThumbnail(cacheIdentity, outBytes)
	cm.mu.Unlock()

	return outBytes, nil
}

// buildKittySequence creates chunked Kitty Graphics escape sequence with cursor save/restore.
func (cm *CoverManager) buildKittySequence(pngData []byte, row, col, cellCols, cellRows int) string {
	b64 := base64.StdEncoding.EncodeToString(pngData)
	var sb bytes.Buffer

	// Save cursor position and jump to target row, col
	sb.WriteString("\x1b[s")
	sb.WriteString(fmt.Sprintf("\x1b[%d;%dH", row, col))

	chunkSize := 4096
	totalLen := len(b64)

	for i := 0; i < totalLen; i += chunkSize {
		end := i + chunkSize
		m := 1
		if end >= totalLen {
			end = totalLen
			m = 0
		}
		chunk := b64[i:end]

		if i == 0 {
			// a=T: transmit and display immediately
			// f=100: PNG format
			// c=cellCols, r=cellRows: fit within reserved cell grid
			// i=CoverImageID: image ID 10
			// p=1: placement ID 1 (enables atomic placement updates)
			// z=1: render above character cells so space characters don't occlude image
			// q=2: suppress response
			// C=1: do not move cursor
			sb.WriteString(fmt.Sprintf("\x1b_Ga=T,f=100,c=%d,r=%d,i=%d,p=1,z=1,q=2,C=1,m=%d;%s\x1b\\", cellCols, cellRows, CoverImageID, m, chunk))
		} else {
			// Subsequent chunks only specify continuation flag m
			sb.WriteString(fmt.Sprintf("\x1b_Gm=%d;%s\x1b\\", m, chunk))
		}
	}

	// Restore cursor position
	sb.WriteString("\x1b[u")
	return sb.String()
}

// RenderPlaceholder reserves grid space in the layout for the Kitty image, with album info next to it.
func (cm *CoverManager) RenderPlaceholder(cellCols, cellRows int, albumTitle, artistName string, year, trackCount int, durationStr string, maxInfoWidth ...int) string {
	return cm.renderPlaceholder(cellCols, cellRows, albumTitle, artistName, year, trackCount, durationStr, false, maxInfoWidth...)
}

func (cm *CoverManager) renderPlaceholder(cellCols, cellRows int, albumTitle, artistName string, year, trackCount int, durationStr string, isFavorite bool, maxInfoWidth ...int) string {
	albumTitle = displayText(albumTitle)
	artistName = displayText(artistName)
	// Create an empty cell box with border
	placeholderLines := make([]string, cellRows)
	for i := range placeholderLines {
		placeholderLines[i] = strings.Repeat(" ", cellCols)
	}

	coverBox := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(ColorBorder).
		Render(strings.Join(placeholderLines, "\n"))

	infoW := 40
	if len(maxInfoWidth) > 0 && maxInfoWidth[0] > 0 {
		infoW = maxInfoWidth[0]
	}

	msg := i18n.T()
	titleAvailW := infoW
	favPrefix := ""
	if isFavorite {
		titleAvailW = max(1, infoW-2)
		favPrefix = lipgloss.NewStyle().Foreground(ColorDanger).Bold(true).Render("♥ ")
	}
	titleText := truncateToWidth(albumTitle, titleAvailW)
	artistText := truncateToWidth(msg.CardArtistLabel+" "+artistName, infoW)
	yearStrText := fmt.Sprintf(msg.CardYearLabel, year)
	metaText := truncateToWidth(fmt.Sprintf(msg.CardMetaText, trackCount, durationStr), infoW)

	hintsText := msg.CardHintsFull
	if infoW < 50 {
		hintsText = msg.CardHintsShort
	}
	hintsText = truncateToWidth(hintsText, infoW)

	title := AppTitleStyle.Render(favPrefix + titleText)
	artist := SelectedItemStyle.Render(artistText)
	yearStr := SubtitleStyle.Render(yearStrText)
	meta := SubtitleStyle.Render(metaText)
	hints := SubtitleStyle.Render(hintsText)

	infoBox := lipgloss.NewStyle().
		PaddingLeft(2).
		MaxWidth(infoW).
		Render(lipgloss.JoinVertical(lipgloss.Left, title, artist, yearStr, meta, "", hints))

	// Pin coverBox to top so its first inner row is always guaranteed at row 5
	return lipgloss.JoinHorizontal(lipgloss.Top, coverBox, infoBox)
}

// TextCoverBox renders an aesthetic ASCII/Unicode album card fallback for incompatible terminals or small screens.
func TextCoverBox(albumTitle, artistName string, year, trackCount int, durationStr string, maxWidth ...int) string {
	return textCoverBox(albumTitle, artistName, year, trackCount, durationStr, false, maxWidth...)
}

func textCoverBox(albumTitle, artistName string, year, trackCount int, durationStr string, isFavorite bool, maxWidth ...int) string {
	albumTitle = displayText(albumTitle)
	artistName = displayText(artistName)
	msg := i18n.T()
	if albumTitle == "" {
		albumTitle = "—"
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
		meta = msg.FormatPlaylistMeta(trackCount)
		if durationStr != "" {
			meta += " • " + durationStr
		}
	}

	boxW := 48
	if len(maxWidth) > 0 && maxWidth[0] > 0 {
		boxW = maxWidth[0]
	}
	if boxW > 48 {
		boxW = 48
	}
	if boxW < 24 {
		boxW = 24
	}

	innerW := boxW - 2
	borderHoriz := strings.Repeat("─", innerW)
	topBorder := fmt.Sprintf("┌%s┐", borderHoriz)
	botBorder := fmt.Sprintf("└%s┘", borderHoriz)

	favTitle := albumTitle
	coverCompactTag := "[♫ COVER] "
	if isFavorite {
		favTitle = "♥ " + albumTitle
		coverCompactTag = "[♥ COVER] "
	}

	// Ultra-compact 3-line format for very small screens
	if boxW < 36 {
		line1 := fmt.Sprintf("│ %s │", padToWidth(coverCompactTag+albumTitle, innerW-2))
		line2 := fmt.Sprintf("│ %s │", padToWidth(artistName+yearStr, innerW-2))
		line3 := fmt.Sprintf("│ %s │", padToWidth(meta, innerW-2))
		return strings.Join([]string{topBorder, line1, line2, line3, botBorder}, "\n")
	}

	valW := innerW - 14
	if valW < 6 {
		valW = 6
	}

	line1 := fmt.Sprintf("│  [ ♫ COVER ] %s│", padToWidth(albumTitle+yearStr, valW))
	line2 := fmt.Sprintf("│  %-10s  %s│", msg.CardAlbumLabel, padToWidth(favTitle, valW))
	line3 := fmt.Sprintf("│  %-10s  %s│", msg.CardArtistLabel, padToWidth(artistName, valW))
	line4 := fmt.Sprintf("│  %-10s  %s│", msg.CardInfoLabel, padToWidth(meta, valW))

	return strings.Join([]string{topBorder, line1, line2, line3, line4, botBorder}, "\n")
}
