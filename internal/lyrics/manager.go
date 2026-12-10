package lyrics

import (
	"sync"
)

const MaxLyricsCacheSize = 200

// Manager manages in-memory caching and retrieval of lyrics for tracks.
type Manager struct {
	mu    sync.Mutex
	cache map[string]*Lyrics // key: trackPath, value: parsed Lyrics or nil if not found
	lru   []string           // track paths ordered from oldest to newest
}

// NewManager creates a new lyrics Manager.
func NewManager() *Manager {
	return &Manager{
		cache: make(map[string]*Lyrics),
		lru:   make([]string, 0, MaxLyricsCacheSize),
	}
}

// CacheSize returns the number of tracks currently cached.
func (m *Manager) CacheSize() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.cache)
}

func (m *Manager) promoteLRU(key string) {
	for i, k := range m.lru {
		if k == key {
			m.lru = append(m.lru[:i], m.lru[i+1:]...)
			break
		}
	}
	m.lru = append(m.lru, key)
}

// GetLyricsForTrack returns the cached or freshly loaded Lyrics for a given track path.
// It searches for the .lrc file on disk only once per track, caching nil if absent.
func (m *Manager) GetLyricsForTrack(trackPath, trackTitle string) *Lyrics {
	if trackPath == "" {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if lyr, exists := m.cache[trackPath]; exists {
		m.promoteLRU(trackPath)
		return lyr
	}

	lrcPath := FindLyricFile(trackPath, trackTitle)
	var parsed *Lyrics
	if lrcPath != "" {
		if p, err := ParseLRCFile(lrcPath); err == nil {
			parsed = p
		}
	}

	for len(m.cache) >= MaxLyricsCacheSize && len(m.lru) > 0 {
		oldest := m.lru[0]
		m.lru = m.lru[1:]
		delete(m.cache, oldest)
	}

	m.cache[trackPath] = parsed
	m.lru = append(m.lru, trackPath)
	return parsed
}

// Clear flushes the in-memory cache.
func (m *Manager) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cache = make(map[string]*Lyrics)
	m.lru = nil
}
