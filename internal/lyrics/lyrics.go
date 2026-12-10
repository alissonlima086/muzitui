package lyrics

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"music/internal/localfile"
)

// LyricLine represents a single synchronized line of lyrics.
type LyricLine struct {
	Time float64 // Timestamp in seconds
	Text string  // Text of the lyric line
}

// Lyrics represents parsed synchronized lyrics from an LRC file.
type Lyrics struct {
	Lines  []LyricLine
	Offset float64 // Overall offset in seconds (+ means earlier, - means later)
	Title  string
	Artist string
	Album  string
}

const (
	maxLyricBytes = 1 << 20
	maxLyricLines = 16_384
)

var (
	// Matches [mm:ss.xx], [mm:ss.xxx], [mm:ss], [m:s.x]
	reTimestamp = regexp.MustCompile(`\[(\d+):(\d+(?:[.,]\d+)?)\]`)
	// Matches metadata tags like [offset:+500], [ti:Title], [ar:Artist], etc.
	reTag = regexp.MustCompile(`^\[([a-zA-Z]+)\s*:\s*(.*)\]\s*$`)
)

// ParseLRCFile reads and parses an LRC file from disk.
func ParseLRCFile(path string) (*Lyrics, error) {
	f, err := localfile.OpenRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	return ParseLRC(f)
}

// ParseLRCString parses LRC content from a string.
func ParseLRCString(content string) (*Lyrics, error) {
	return ParseLRC(strings.NewReader(content))
}

// ParseLRC parses synchronized lyrics from an io.Reader.
func ParseLRC(r io.Reader) (*Lyrics, error) {
	l := &Lyrics{
		Lines: make([]LyricLine, 0),
	}

	limit := &io.LimitedReader{R: r, N: maxLyricBytes + 1}
	scanner := bufio.NewScanner(limit)
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r\n")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		// Check for timestamps first
		matches := reTimestamp.FindAllStringSubmatchIndex(line, -1)
		if len(matches) > 0 {
			// Extract text after the last timestamp in this line
			lastMatch := matches[len(matches)-1]
			text := strings.TrimSpace(line[lastMatch[1]:])

			for _, match := range matches {
				minStr := line[match[2]:match[3]]
				secStr := strings.ReplaceAll(line[match[4]:match[5]], ",", ".")

				min, err1 := strconv.ParseFloat(minStr, 64)
				sec, err2 := strconv.ParseFloat(secStr, 64)
				if err1 == nil && err2 == nil {
					if len(l.Lines) >= maxLyricLines {
						return nil, errors.New("too many synchronized lyric lines")
					}
					t := min*60.0 + sec
					l.Lines = append(l.Lines, LyricLine{
						Time: t,
						Text: text,
					})
				}
			}
			continue
		}

		// Check for metadata tags (e.g. [offset:...], [ti:...], [ar:...])
		if tagMatch := reTag.FindStringSubmatch(trimmed); len(tagMatch) == 3 {
			tagName := strings.ToLower(tagMatch[1])
			tagVal := strings.TrimSpace(tagMatch[2])

			switch tagName {
			case "offset":
				// [offset:+/- ms]
				cleanVal := strings.TrimPrefix(tagVal, "+")
				if offsetMs, err := strconv.ParseInt(cleanVal, 10, 64); err == nil {
					l.Offset = float64(offsetMs) / 1000.0
				}
			case "ti":
				l.Title = tagVal
			case "ar":
				l.Artist = tagVal
			case "al":
				l.Album = tagVal
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, err
	}

	if limit.N == 0 {
		return nil, errors.New("lyrics exceed maximum size")
	}

	// Apply offset if defined (+ shifts lyrics earlier, - shifts lyrics later)
	if l.Offset != 0 {
		for i := range l.Lines {
			l.Lines[i].Time -= l.Offset
			if l.Lines[i].Time < 0 {
				l.Lines[i].Time = 0
			}
		}
	}

	// Sort lines strictly in chronological order
	sort.SliceStable(l.Lines, func(i, j int) bool {
		return l.Lines[i].Time < l.Lines[j].Time
	})

	return l, nil
}

// CurrentLine returns the active lyric line for the given position in seconds.
// If position is before the first timestamp or if the current timestamp has no text, returns "".
func (l *Lyrics) CurrentLine(position float64) string {
	if l == nil || len(l.Lines) == 0 {
		return ""
	}

	// Before the first lyric line begins
	if position < l.Lines[0].Time {
		return ""
	}

	// Binary search for the first line with Time > position
	idx := sort.Search(len(l.Lines), func(i int) bool {
		return l.Lines[i].Time > position
	})

	activeIdx := idx - 1
	if activeIdx < 0 || activeIdx >= len(l.Lines) {
		return ""
	}

	return l.Lines[activeIdx].Text
}

// CurrentLineWithLead returns the active lyric line for the given position,
// adding a lead time in seconds (e.g. 0.12 for 120ms) to compensate for audio hardware latency
// and human visual reaction time.
func (l *Lyrics) CurrentLineWithLead(position float64, lead float64) string {
	target := position + lead
	if target < 0 {
		target = 0
	}
	return l.CurrentLine(target)
}

// FindLyricFile searches for an associated .lrc file for the given audio track.
func FindLyricFile(trackPath, trackTitle string) string {
	if trackPath == "" {
		return ""
	}

	dir := filepath.Dir(trackPath)
	base := filepath.Base(trackPath)
	ext := filepath.Ext(base)
	nameWithoutExt := strings.TrimSuffix(base, ext)

	// 1. Exact match by track file name: <dir>/<nameWithoutExt>.lrc
	exactPath := filepath.Join(dir, nameWithoutExt+".lrc")
	if info, err := os.Lstat(exactPath); err == nil && info.Mode().IsRegular() {
		return exactPath
	}

	// Read directory for case-insensitive or title-based checks
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}

	targetFileName := strings.ToLower(nameWithoutExt + ".lrc")
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.ToLower(entry.Name()) == targetFileName {
			return filepath.Join(dir, entry.Name())
		}
	}

	// 2. Match by track title if available: <dir>/<trackTitle>.lrc
	if trackTitle != "" {
		targetTitle := strings.ToLower(trackTitle + ".lrc")
		for _, entry := range entries {
			if entry.Type().IsRegular() && strings.ToLower(entry.Name()) == targetTitle {
				return filepath.Join(dir, entry.Name())
			}
		}
	}

	return ""
}
