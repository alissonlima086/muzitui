package subsonic

import "fmt"

// Artist represents a musical artist.
type Artist struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	AlbumCount int    `json:"albumCount"`
	CoverArt   string `json:"coverArt"`
}

// Album represents a music album.
type Album struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	ArtistID  string `json:"artistId"`
	Artist    string `json:"artist"`
	Year      int    `json:"year"`
	CoverArt  string `json:"coverArt"`
	SongCount int    `json:"songCount"`
	Duration  int    `json:"duration"` // duration in seconds
}

// Song represents an individual audio track.
type Song struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album"`
	AlbumID     string `json:"albumId"`
	Duration    int    `json:"duration"` // duration in seconds
	Track       int    `json:"track"`
	Year        int    `json:"year"`
	CoverArt    string `json:"coverArt"`
	ContentType string `json:"contentType"`
	Suffix      string `json:"suffix"`
}

// FormatDuration formats seconds as MM:SS or HH:MM:SS.
func FormatDuration(seconds int) string {
	if seconds <= 0 {
		return "00:00"
	}
	m := seconds / 60
	s := seconds % 60
	if m >= 60 {
		h := m / 60
		m = m % 60
		return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}
