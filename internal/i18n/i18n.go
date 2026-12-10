package i18n

import (
	"os"
	"strings"
	"sync"
)

var (
	mu              sync.RWMutex
	currentLocale   = "en"
	currentMessages = &enMessages
)

func init() {
	// Auto-detect system language as default if LANGUAGE is not set
	lang := os.Getenv("LANGUAGE")
	if lang == "" {
		lang = os.Getenv("APP_LANG")
	}
	if lang == "" {
		lang = os.Getenv("LANG")
	}
	SetLocale(lang)
}

// Bundle represents an injectable i18n translation instance.
type Bundle struct {
	locale   string
	messages *Messages
}

// New creates an injectable Bundle for the specified locale.
func New(loc string) *Bundle {
	resolved, msg := ResolveLocale(loc)
	return &Bundle{
		locale:   resolved,
		messages: msg,
	}
}

// Locale returns the resolved locale of the bundle.
func (b *Bundle) Locale() string {
	if b == nil || b.locale == "" {
		return CurrentLocale()
	}
	return b.locale
}

// Messages returns the messages bundle.
func (b *Bundle) Messages() *Messages {
	if b == nil || b.messages == nil {
		return T()
	}
	return b.messages
}

// CategoryNames returns localized category display names for this bundle.
func (b *Bundle) CategoryNames() []string {
	msg := b.Messages()
	return []string{
		msg.CatArtists,
		msg.CatAlbums,
		msg.CatTracks,
		msg.CatSingles,
		msg.CatPlaylists,
		msg.CatFavorites,
		msg.CatMostPlayed,
		msg.CatQueue,
	}
}

// ResolveLocale resolves a locale string ("pt", "en", etc.) into the canonical locale and its Messages.
func ResolveLocale(loc string) (string, *Messages) {
	loc = strings.ToLower(strings.TrimSpace(loc))
	if strings.HasPrefix(loc, "pt") {
		return "pt", &ptMessages
	}
	return "en", &enMessages
}

// SetLocale sets the active locale ("en", "pt", etc.) and returns the resolved locale.
// Defaults to "en" if the locale is unrecognized or empty.
func SetLocale(loc string) string {
	mu.Lock()
	defer mu.Unlock()

	currentLocale, currentMessages = ResolveLocale(loc)
	return currentLocale
}

// CurrentLocale returns the currently active locale string ("en" or "pt").
func CurrentLocale() string {
	mu.RLock()
	defer mu.RUnlock()
	return currentLocale
}

// T returns the active Messages bundle for the current locale.
func T() *Messages {
	mu.RLock()
	defer mu.RUnlock()
	return currentMessages
}

// CategoryNames returns the ordered list of category display names for the current locale.
func CategoryNames() []string {
	msg := T()
	return []string{
		msg.CatArtists,
		msg.CatAlbums,
		msg.CatTracks,
		msg.CatSingles,
		msg.CatPlaylists,
		msg.CatFavorites,
		msg.CatMostPlayed,
		msg.CatQueue,
	}
}

// CategoryName returns the category display name for a given index.
func CategoryName(idx int) string {
	names := CategoryNames()
	if idx >= 0 && idx < len(names) {
		return names[idx]
	}
	return ""
}
