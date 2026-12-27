package library

import "fmt"

// Artist represents a musical artist or group.
type Artist struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	AlbumCount int    `json:"albumCount"`
	TrackCount int    `json:"trackCount"`
}

// Album represents a collection of audio tracks.
type Album struct {
	ID           string  `json:"id"`
	Title        string  `json:"title"`
	ArtistID     string  `json:"artistId"`
	ArtistName   string  `json:"artistName"`
	Year         int     `json:"year"`
	CoverArtPath string  `json:"coverArtPath"`
	TrackCount   int     `json:"trackCount"`
	Duration     float64 `json:"duration"` // in seconds
	DiscCount    int     `json:"discCount"`
	IsSingle     bool    `json:"isSingle"`
}

// Track represents an individual audio file.
type Track struct {
	ID                        string  `json:"id"`
	Fingerprint               string  `json:"fingerprint,omitempty"`
	Path                      string  `json:"path"`
	Title                     string  `json:"title"`
	ArtistID                  string  `json:"artistId"`
	ArtistName                string  `json:"artistName"`
	AlbumID                   string  `json:"albumId"`
	AlbumTitle                string  `json:"albumTitle"`
	AlbumArtist               string  `json:"albumArtist"`
	TrackNumber               int     `json:"trackNumber"`
	DiscNumber                int     `json:"discNumber"`
	Year                      int     `json:"year"`
	Duration                  float64 `json:"duration"` // in seconds
	Format                    string  `json:"format"`
	Size                      int64   `json:"size"`
	ModTime                   int64   `json:"modTime"`
	CoverArtPath              string  `json:"coverArtPath"`
	MusicBrainzTrackID        string  `json:"musicBrainzTrackId"`
	MusicBrainzArtistID       string  `json:"musicBrainzArtistId"`
	MusicBrainzAlbumID        string  `json:"musicBrainzAlbumId"`
	MusicBrainzReleaseGroupID string  `json:"musicBrainzReleaseGroupId"`
	IsCompilation             bool    `json:"isCompilation,omitempty"`
	IsSingle                  bool    `json:"isSingle"`
	IsAvailable               bool    `json:"isAvailable"`
	PlayCount                 int     `json:"playCount,omitempty"`
}

// TrackFileInfo stores file metadata for incremental scanning.
type TrackFileInfo struct {
	ID                 string `json:"id"`
	Fingerprint        string `json:"fingerprint"`
	MusicBrainzTrackID string `json:"musicBrainzTrackId"`
	ModTime            int64  `json:"modTime"`
	Size               int64  `json:"size"`
}

// Playlist represents a user-curated playlist.
type Playlist struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	TrackCount  int    `json:"trackCount"`
}

// ScrobbleStatus represents the state of an entry in the scrobble queue.
type ScrobbleStatus string

const (
	ScrobbleStatusPending    ScrobbleStatus = "pending"
	ScrobbleStatusSubmitting ScrobbleStatus = "submitting"
	ScrobbleStatusSent       ScrobbleStatus = "sent"
	ScrobbleStatusFailed     ScrobbleStatus = "failed"
	ScrobbleStatusPermanent  ScrobbleStatus = "permanent"
)

// ScrobbleEntry represents a listen to be submitted to ListenBrainz.
type ScrobbleEntry struct {
	ID                  string         `json:"id"`
	TrackID             string         `json:"trackId"`
	TrackTitle          string         `json:"trackTitle"`
	ArtistName          string         `json:"artistName"`
	AlbumTitle          string         `json:"albumTitle"`
	Duration            float64        `json:"duration"`
	MusicBrainzTrackID  string         `json:"musicBrainzTrackId"`
	MusicBrainzArtistID string         `json:"musicBrainzArtistId"`
	MusicBrainzAlbumID  string         `json:"musicBrainzAlbumId"`
	ListenedAt          int64          `json:"listenedAt"` // Unix timestamp in seconds
	Status              ScrobbleStatus `json:"status"`
	RetryCount          int            `json:"retryCount"`
	LastError           string         `json:"lastError"`
	SessionID           string         `json:"sessionId"`
}

// PlaybackSession is the shared local record behind history and scrobbling.
type PlaybackSession struct {
	ID               string
	Track            Track
	StartedAt        int64
	EndedAt          int64
	DurationListened float64
	EndReason        string
}

// SearchResult represents a hit in global search.
type SearchResult struct {
	EntityType string // "artist", "album", "track", "playlist"
	EntityID   string
	Title      string
	Subtitle   string
	Track      *Track
	Album      *Album
	Artist     *Artist
	Playlist   *Playlist
}

// FormatDuration formats seconds as MM:SS or HH:MM:SS.
func FormatDuration(seconds float64) string {
	s := int(seconds)
	if s <= 0 {
		return "00:00"
	}
	m := s / 60
	sec := s % 60
	if m >= 60 {
		h := m / 60
		m = m % 60
		return fmt.Sprintf("%02d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%02d:%02d", m, sec)
}
