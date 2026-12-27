package i18n

import (
	"reflect"
	"strings"
	"testing"
)

func TestI18n_LocalesAndSwitching(t *testing.T) {
	// 1. Explicitly switch to English
	resolved := SetLocale("en")
	if resolved != "en" {
		t.Fatalf("expected resolved 'en', got %q", resolved)
	}
	if CurrentLocale() != "en" {
		t.Errorf("expected CurrentLocale 'en', got %q", CurrentLocale())
	}
	if T().CatArtists != "Artists" {
		t.Errorf("expected 'Artists' in en, got %q", T().CatArtists)
	}
	if T().PlayingTag != "▶ PLAYING" {
		t.Errorf("expected '▶ PLAYING' in en, got %q", T().PlayingTag)
	}
	if T().FavSectionTracks != "Tracks" || T().FavSectionAlbums != "Albums" || T().FavSectionArtists != "Artists" {
		t.Errorf("unexpected en FavSection labels: %q / %q / %q", T().FavSectionTracks, T().FavSectionAlbums, T().FavSectionArtists)
	}
	if strings.Contains(T().HelpModalText, "1 / 2 / 3") {
		t.Errorf("HelpModalText (en) should not mention removed 1 / 2 / 3 shortcut")
	}

	// 2. Switch to Portuguese
	resolvedPT := SetLocale("pt_BR")
	if resolvedPT != "pt" {
		t.Fatalf("expected resolved 'pt', got %q", resolvedPT)
	}
	if CurrentLocale() != "pt" {
		t.Errorf("expected CurrentLocale 'pt', got %q", CurrentLocale())
	}
	if T().CatArtists != "Artistas" {
		t.Errorf("expected 'Artistas' in pt, got %q", T().CatArtists)
	}
	if T().PlayingTag != "▶ TOCANDO" {
		t.Errorf("expected '▶ TOCANDO' in pt, got %q", T().PlayingTag)
	}
	if T().FavSectionTracks != "Músicas" || T().FavSectionAlbums != "Álbuns" || T().FavSectionArtists != "Artistas" {
		t.Errorf("unexpected pt FavSection labels: %q / %q / %q", T().FavSectionTracks, T().FavSectionAlbums, T().FavSectionArtists)
	}
	if strings.Contains(T().HelpModalText, "1 / 2 / 3") {
		t.Errorf("HelpModalText (pt) should not mention removed 1 / 2 / 3 shortcut")
	}

	// 3. Fallback for unrecognized locale -> English
	resolvedFallback := SetLocale("fr_FR")
	if resolvedFallback != "en" {
		t.Errorf("expected fallback to 'en', got %q", resolvedFallback)
	}
}

func TestI18n_ParityAndNoEmptyFields(t *testing.T) {
	valEN := reflect.ValueOf(enMessages)
	typeEN := valEN.Type()
	valPT := reflect.ValueOf(ptMessages)

	for i := 0; i < valEN.NumField(); i++ {
		fieldName := typeEN.Field(i).Name

		enStr := valEN.Field(i).String()
		if enStr == "" {
			t.Errorf("enMessages field %s is empty", fieldName)
		}

		ptStr := valPT.Field(i).String()
		if ptStr == "" {
			t.Errorf("ptMessages field %s is empty", fieldName)
		}
	}
}

func TestI18n_CategoryNames(t *testing.T) {
	SetLocale("en")
	catsEN := CategoryNames()
	if len(catsEN) != 8 || catsEN[0] != "Artists" || catsEN[6] != "Most Played" || catsEN[7] != "Queue" {
		t.Errorf("unexpected en CategoryNames: %+v", catsEN)
	}

	SetLocale("pt")
	catsPT := CategoryNames()
	if len(catsPT) != 8 || catsPT[0] != "Artistas" || catsPT[6] != "Mais Tocadas" || catsPT[7] != "Fila de Reprodução" {
		t.Errorf("unexpected pt CategoryNames: %+v", catsPT)
	}

	if CategoryName(0) != "Artistas" {
		t.Errorf("expected 'Artistas' for index 0, got %q", CategoryName(0))
	}
	if CategoryName(6) != "Mais Tocadas" {
		t.Errorf("expected 'Mais Tocadas' for index 6, got %q", CategoryName(6))
	}
	if CategoryName(99) != "" {
		t.Errorf("expected empty string for index 99, got %q", CategoryName(99))
	}
}
