package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"music/internal/config"
	"music/internal/library"
	"music/internal/secrets"
)

func waitForCondition(t *testing.T, msg string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition timed out: %s", msg)
}

func TestSessionScrobbleEligibility_StandardAndCapped(t *testing.T) {
	tracker := newPlaybackSessionTracker()

	// Case A: 200s track (50% threshold = 100s)
	trackA := &library.Track{ID: "t-200", Title: "Song 200s", ArtistName: "Artist A", Duration: 200}
	tracker.Start(trackA)

	for pos := 0.5; pos <= 99.5; pos += 0.5 {
		if entry := tracker.OnPosition(pos, true); entry != nil {
			t.Fatalf("track should not be eligible at %.1fs (threshold is 100s)", pos)
		}
	}
	if tracker.IsScrobbled() {
		t.Fatalf("track should not be scrobbled at 99.5s")
	}

	entry := tracker.OnPosition(100.5, true)
	if entry == nil {
		t.Fatalf("track should be eligible at 100.5s")
	}
	tracker.MarkScrobbled(entry.SessionID)
	if !tracker.IsScrobbled() {
		t.Fatalf("track should be marked scrobbled")
	}

	// Case B: Long 600s track (50% would be 300s, capped at 240s)
	trackB := &library.Track{ID: "t-600", Title: "Long Symphony", ArtistName: "Artist B", Duration: 600}
	tracker.Start(trackB)

	for pos := 0.5; pos <= 239.5; pos += 0.5 {
		if entry := tracker.OnPosition(pos, true); entry != nil {
			t.Fatalf("long track should not be eligible at %.1fs before 240s cap", pos)
		}
	}
	if tracker.IsScrobbled() {
		t.Fatalf("long track should not be scrobbled before 240s cap")
	}

	entry = tracker.OnPosition(240.5, true)
	if entry == nil {
		t.Fatalf("long track should be eligible at 240s cap")
	}
	tracker.MarkScrobbled(entry.SessionID)
	if !tracker.IsScrobbled() {
		t.Fatalf("long track should be marked scrobbled at 240s cap")
	}
}

func TestSessionScrobbleEligibility_InterruptedOrShort(t *testing.T) {
	tracker := newPlaybackSessionTracker()

	// Normal 200s track interrupted at 40s
	track1 := &library.Track{ID: "t-1", Title: "Track 1", Duration: 200}
	tracker.Start(track1)
	for pos := 0.5; pos <= 40.0; pos += 0.5 {
		if entry := tracker.OnPosition(pos, true); entry != nil {
			t.Fatalf("track 1 became eligible prematurely at %.1fs", pos)
		}
	}
	sess1, fallback1 := tracker.Finish(track1, 40.0, 200, "skip")
	if sess1 == nil || sess1.DurationListened < 39.0 || sess1.EndReason != "skip" {
		t.Fatalf("expected playback session for interrupted track, got %+v", sess1)
	}
	if fallback1 != nil {
		t.Fatalf("interrupted track 1 must not produce a scrobble")
	}

	// Short track < 30s played to 100%
	shortTrack := &library.Track{ID: "t-short", Title: "Intro", Duration: 25}
	tracker.Start(shortTrack)
	for pos := 0.5; pos <= 25.0; pos += 0.5 {
		if entry := tracker.OnPosition(pos, true); entry != nil {
			t.Fatalf("tracks under 30s must never be eligible for scrobble")
		}
	}
	sessShort, fallbackShort := tracker.Finish(shortTrack, 25.0, 25.0, "eof")
	if sessShort == nil || sessShort.DurationListened < 24.5 {
		t.Fatalf("short track must still record playback history, got %+v", sessShort)
	}
	if fallbackShort != nil {
		t.Fatalf("short track must not produce fallback scrobble")
	}
	// sessionID must have been cleared even when dur < 30s.
	if dupSess, dupFallback := tracker.Finish(shortTrack, 25.0, 25.0, "eof"); dupSess != nil || dupFallback != nil {
		t.Fatalf("expected second Finish on short track to be a no-op, got sess=%+v fallback=%+v", dupSess, dupFallback)
	}
}

func TestSessionScrobbleEligibility_PauseAndResume(t *testing.T) {
	tracker := newPlaybackSessionTracker()
	track := &library.Track{ID: "t-pause", Title: "Pause Test", Duration: 200} // threshold = 100s
	tracker.Start(track)

	for pos := 0.5; pos <= 40.0; pos += 0.5 {
		_ = tracker.OnPosition(pos, true)
	}
	if eff := tracker.EffectiveListeningTime(); eff < 39.0 || eff > 41.0 {
		t.Fatalf("expected ~40s effective listening, got %f", eff)
	}

	// Paused for 100 ticks must not advance listening time.
	for range 100 {
		_ = tracker.OnPosition(40.0, false)
	}
	if eff := tracker.EffectiveListeningTime(); eff > 41.0 {
		t.Fatalf("pause should not advance effective listening time, got %f", eff)
	}

	// Resume from 40.5s to 99s
	for pos := 40.5; pos <= 99.0; pos += 0.5 {
		if entry := tracker.OnPosition(pos, true); entry != nil {
			t.Fatalf("track should not be eligible at %.1fs", pos)
		}
	}

	_ = tracker.OnPosition(100.0, true)
	entry := tracker.OnPosition(100.5, true)
	if entry == nil {
		t.Fatalf("track should be eligible after reaching 100s effective listening time")
	}
	tracker.MarkScrobbled(entry.SessionID)
	if !tracker.IsScrobbled() {
		t.Fatalf("expected scrobbled state after MarkScrobbled")
	}
}

func TestSessionScrobbleEligibility_Seek(t *testing.T) {
	tracker := newPlaybackSessionTracker()
	track := &library.Track{ID: "t-seek", Title: "Seek Test", Duration: 200} // threshold = 100s
	tracker.Start(track)

	for pos := 0.5; pos <= 10.0; pos += 0.5 {
		_ = tracker.OnPosition(pos, true)
	}
	if eff := tracker.EffectiveListeningTime(); eff > 10.5 {
		t.Fatalf("effective listening after 10s should be ~10s, got %f", eff)
	}

	// Forward jump from 10s to 150s must not count.
	if entry := tracker.OnPosition(150.0, true); entry != nil {
		t.Fatalf("jumping past threshold via seek must not trigger scrobble")
	}
	if eff := tracker.EffectiveListeningTime(); eff > 10.5 {
		t.Fatalf("seek jump must not be counted in effective listening time, got %f", eff)
	}

	// Backward jump from 150s to 20s must not count.
	if entry := tracker.OnPosition(20.0, true); entry != nil {
		t.Fatalf("backward seek must not trigger scrobble")
	}
	if eff := tracker.EffectiveListeningTime(); eff > 10.5 {
		t.Fatalf("backward seek must not add effective time, got %f", eff)
	}

	// Listen normally from 20.5s to 111.0s (10 + 90.5 = 100.5s effective).
	var eligible *library.ScrobbleEntry
	for pos := 20.5; pos <= 111.0; pos += 0.5 {
		if entry := tracker.OnPosition(pos, true); entry != nil {
			eligible = entry
			tracker.MarkScrobbled(entry.SessionID)
			break
		}
	}
	if eligible == nil || !tracker.IsScrobbled() {
		t.Fatalf("track should be scrobbled after accumulating 100s of actual listening")
	}
}

func TestSessionScrobbleRepeatSameTrack(t *testing.T) {
	tracker := newPlaybackSessionTracker()
	currentTime := time.Unix(1700000000, 0)
	tracker.now = func() time.Time { return currentTime }

	track := &library.Track{ID: "t-repeat", Title: "Repeat Song", Duration: 100} // threshold = 50s

	// First play
	tracker.Start(track)
	var firstEntry *library.ScrobbleEntry
	for pos := 0.5; pos <= 51.0; pos += 0.5 {
		if entry := tracker.OnPosition(pos, true); entry != nil {
			firstEntry = entry
			tracker.MarkScrobbled(entry.SessionID)
			break
		}
	}
	if firstEntry == nil || !tracker.IsScrobbled() {
		t.Fatalf("first play should be scrobbled")
	}

	// Second play (loop) at a later timestamp
	currentTime = time.Unix(1700000100, 0)
	tracker.Start(track)
	if tracker.IsScrobbled() {
		t.Fatalf("repeat play must reset scrobbled state")
	}

	var secondEntry *library.ScrobbleEntry
	for pos := 0.5; pos <= 51.0; pos += 0.5 {
		if entry := tracker.OnPosition(pos, true); entry != nil {
			secondEntry = entry
			tracker.MarkScrobbled(entry.SessionID)
			break
		}
	}
	if secondEntry == nil || !tracker.IsScrobbled() {
		t.Fatalf("second play should also be scrobbled")
	}
	if firstEntry.SessionID == secondEntry.SessionID || firstEntry.ListenedAt == secondEntry.ListenedAt {
		t.Fatalf("repeated plays must generate distinct session IDs and timestamps: first=%+v second=%+v", firstEntry, secondEntry)
	}
}

func TestSessionUpdateDuration_Fallback(t *testing.T) {
	tracker := newPlaybackSessionTracker()
	zeroDurTrack := &library.Track{
		ID:         "track-zero-dur",
		Title:      "Zero Duration Song",
		ArtistName: "Unknown Artist",
		Duration:   0.0,
	}

	tracker.Start(zeroDurTrack)
	for pos := 0.5; pos <= 20.0; pos += 0.5 {
		if entry := tracker.OnPosition(pos, true); entry != nil {
			t.Fatalf("track with duration <= 0 must not be eligible")
		}
	}

	// Player discovers actual duration dynamically (100s -> threshold 50s).
	tracker.UpdateDuration(100.0)

	var eligible *library.ScrobbleEntry
	for pos := 20.5; pos <= 51.0; pos += 0.5 {
		if entry := tracker.OnPosition(pos, true); entry != nil {
			eligible = entry
			tracker.MarkScrobbled(entry.SessionID)
			break
		}
	}
	if eligible == nil || !tracker.IsScrobbled() {
		t.Fatalf("track should be scrobbled after dynamic duration update and threshold reached")
	}
	if eligible.Duration != 100.0 {
		t.Fatalf("expected scrobble duration 100.0, got %f", eligible.Duration)
	}
}

func TestSessionFinish_FallbackAndNoDuplicate(t *testing.T) {
	tracker := newPlaybackSessionTracker()
	track := &library.Track{
		ID:         "finish-trk-1",
		Title:      "Finish Song",
		ArtistName: "Finisher",
		Duration:   120.0,
	}

	tracker.Start(track)
	for pos := 0.5; pos <= 40.0; pos += 0.5 {
		if entry := tracker.OnPosition(pos, true); entry != nil {
			t.Fatalf("track should not be eligible at %.1fs", pos)
		}
	}

	sess, fallback := tracker.Finish(track, 120.0, 120.0, "eof")
	if sess == nil {
		t.Fatal("expected PlaybackSession on Finish")
	}
	if fallback == nil || fallback.TrackTitle != "Finish Song" {
		t.Fatalf("expected fallback scrobble for Finish Song, got %+v", fallback)
	}
	tracker.MarkScrobbled(fallback.SessionID)
	if !tracker.IsScrobbled() {
		t.Fatal("expected IsScrobbled == true after MarkScrobbled on fallback")
	}

	// Calling Finish a second time must not duplicate history or scrobble.
	sess2, fallback2 := tracker.Finish(track, 120.0, 120.0, "eof")
	if sess2 != nil || fallback2 != nil {
		t.Fatalf("duplicate session/scrobble produced on second Finish: sess=%+v fallback=%+v", sess2, fallback2)
	}
}

func TestSessionContinuesAccumulatingDurationAfterScrobble(t *testing.T) {
	tracker := newPlaybackSessionTracker()
	track := &library.Track{ID: "t-full", Title: "Full Play", Duration: 180.0}
	tracker.Start(track)

	scrobbleCount := 0
	for pos := 0.5; pos <= 180.0; pos += 0.5 {
		if entry := tracker.OnPosition(pos, true); entry != nil {
			scrobbleCount++
			tracker.MarkScrobbled(entry.SessionID)
		}
	}
	if scrobbleCount != 1 {
		t.Fatalf("expected exactly 1 scrobble entry, got %d", scrobbleCount)
	}

	sess, fallback := tracker.Finish(track, 180.0, 180.0, "eof")
	if fallback != nil {
		t.Fatalf("expected nil fallback after already scrobbled")
	}
	if sess == nil || sess.DurationListened < 179.0 {
		t.Fatalf("expected full ~180s duration_listened (not truncated at 50%%), got %+v", sess)
	}
}

func TestSaveSettingsMidTrackPreservesSessionAndPreventsDuplicateScrobble(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	var singleSubmissions atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/1/validate-token":
			_, _ = w.Write([]byte(`{"valid":true,"user_name":"listener"}`))
		case "/1/submit-listens":
			var payload struct {
				ListenType string `json:"listen_type"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err == nil && payload.ListenType == "single" {
				singleSubmissions.Add(1)
			}
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		default:
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}
	}))
	defer server.Close()

	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "music.db")
	configPath := filepath.Join(tmp, "config.toml")
	vaultPath := filepath.Join(tmp, "secrets.v2")
	cfgFile := &config.FileConfig{
		Library:      config.LibrarySettings{MusicDirs: []string{tmp}, DatabasePath: dbPath},
		Player:       config.PlayerSettings{MpvPath: "missing-mpv", DefaultVolume: 80},
		ListenBrainz: config.ListenSettings{Enabled: true, APIURL: server.URL, TokenConfigured: true},
	}
	if err := config.NewRepository(configPath).Save(cfgFile); err != nil {
		t.Fatal(err)
	}
	payload, err := secrets.EncodeListenBrainzCredential("midtrack-token", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	cache := &testDEKCache{}
	if err := secrets.NewVault(vaultPath, cache).SetWithPassphrase(context.Background(), secrets.ListenBrainzTokenName, payload, []byte("midtrack-passphrase")); err != nil {
		t.Fatal(err)
	}

	application, err := NewApp(configPath)
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	application.Player.EnableMockForTests()
	application.Secrets = secrets.NewVault(vaultPath, cache)
	if err := application.UnlockVault(context.Background(), []byte("midtrack-passphrase")); err != nil {
		t.Fatalf("UnlockVault failed: %v", err)
	}

	art, err := application.Storage.UpsertArtist("MidTrack Artist")
	if err != nil {
		t.Fatal(err)
	}
	alb, err := application.Storage.UpsertAlbum("MidTrack Album", art.ID, art.Name, 2026, "", false)
	if err != nil {
		t.Fatal(err)
	}
	track := library.Track{
		ID:          "track-mid-save",
		Path:        filepath.Join(tmp, "mid.flac"),
		Title:       "Mid Track",
		ArtistID:    art.ID,
		ArtistName:  art.Name,
		AlbumID:     alb.ID,
		AlbumTitle:  alb.Title,
		Duration:    100,
		IsAvailable: true,
	}
	if err := application.Storage.UpsertTrack(&track); err != nil {
		t.Fatal(err)
	}

	application.PlayTrack(track)
	waitForCondition(t, "session started", func() bool {
		cur := application.session.CurrentTrack()
		return cur != nil && cur.ID == track.ID
	})

	// Advance past 50% (60s) -> scrobbles once.
	for range 120 {
		application.Player.TickMock(0.5)
		application.UpdatePlayerTick()
	}
	if !application.IsCurrentTrackScrobbled() {
		t.Fatal("expected track to be scrobbled at 60s/100s")
	}
	waitForCondition(t, "initial scrobble submitted before SaveSettings", func() bool {
		svc := application.listenBrainzService()
		return singleSubmissions.Load() == 1 && svc != nil && !svc.Diagnostics().LastListen.IsZero()
	})

	// Save unrelated settings mid-track.
	next := *application.SettingsSnapshot()
	next.DefaultVolume = 65
	if err := application.SaveSettings(&next, nil, nil); err != nil {
		t.Fatalf("SaveSettings mid-track failed: %v", err)
	}
	if !application.IsCurrentTrackScrobbled() {
		t.Fatal("SaveSettings mid-track must preserve scrobbled state")
	}
	if eff := application.session.EffectiveListeningTime(); eff < 59.0 {
		t.Fatalf("SaveSettings mid-track lost accumulated listening time: %v", eff)
	}

	// Continue playing to 95s and stop.
	for range 70 {
		application.Player.TickMock(0.5)
		application.UpdatePlayerTick()
	}
	application.Player.Stop()

	waitForCondition(t, "history recorded", func() bool {
		top, err := application.Storage.GetMostPlayedTracks(5)
		return err == nil && len(top) == 1
	})

	// Verify listening time was accumulated past 50%, exactly 1 scrobble row exists in SQLite,
	// and exactly 1 "single" submission was delivered to ListenBrainz.
	if eff := application.session.EffectiveListeningTime(); eff < 94.0 {
		t.Fatalf("expected ~95s accumulated listening time, got %v", eff)
	}
	application.SyncListenBrainz()
	waitForCondition(t, "single scrobble submitted", func() bool {
		return singleSubmissions.Load() >= 1
	})
	application.Close()

	if got := singleSubmissions.Load(); got != 1 {
		t.Fatalf("expected exactly 1 single scrobble submission to ListenBrainz, got %d", got)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer db.Close()

	var scrobbleCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM scrobble_queue`).Scan(&scrobbleCount); err != nil {
		t.Fatalf("query scrobble_queue count: %v", err)
	}
	if scrobbleCount != 1 {
		t.Fatalf("expected exactly 1 row in scrobble_queue, got %d", scrobbleCount)
	}
}

func TestUnlockVaultMidTrackPreservesSessionAndRecordsHistory(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/1/validate-token":
			_, _ = w.Write([]byte(`{"valid":true,"user_name":"listener"}`))
		default:
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}
	}))
	defer server.Close()

	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.toml")
	vaultPath := filepath.Join(tmp, "secrets.v2")
	cfgFile := &config.FileConfig{
		Library:      config.LibrarySettings{MusicDirs: []string{tmp}, DatabasePath: filepath.Join(tmp, "music.db")},
		Player:       config.PlayerSettings{MpvPath: "missing-mpv", DefaultVolume: 80},
		ListenBrainz: config.ListenSettings{Enabled: true, APIURL: server.URL, TokenConfigured: true},
	}
	if err := config.NewRepository(configPath).Save(cfgFile); err != nil {
		t.Fatal(err)
	}
	payload, err := secrets.EncodeListenBrainzCredential("unlock-midtrack-token", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.NewVault(vaultPath, nil).SetWithPassphrase(context.Background(), secrets.ListenBrainzTokenName, payload, []byte("unlock-mid-pass")); err != nil {
		t.Fatal(err)
	}

	application, err := NewApp(configPath)
	if err != nil {
		t.Fatal(err)
	}
	defer application.Close()
	application.Player.EnableMockForTests()
	if !application.IsVaultLocked() {
		t.Fatal("expected vault to start locked")
	}

	art, _ := application.Storage.UpsertArtist("Unlock Artist")
	alb, _ := application.Storage.UpsertAlbum("Unlock Album", art.ID, art.Name, 2026, "", false)
	track := library.Track{
		ID:          "track-mid-unlock",
		Path:        filepath.Join(tmp, "unlock.flac"),
		Title:       "Unlock Track",
		ArtistID:    art.ID,
		ArtistName:  art.Name,
		AlbumID:     alb.ID,
		AlbumTitle:  alb.Title,
		Duration:    100,
		IsAvailable: true,
	}
	if err := application.Storage.UpsertTrack(&track); err != nil {
		t.Fatal(err)
	}

	application.PlayTrack(track)
	waitForCondition(t, "session started while locked", func() bool {
		cur := application.session.CurrentTrack()
		return cur != nil && cur.ID == track.ID
	})

	// Play 60s while vault is locked -> effective time accumulates, scrobble stays deferred.
	for range 120 {
		application.Player.TickMock(0.5)
		application.UpdatePlayerTick()
	}
	if application.IsCurrentTrackScrobbled() {
		t.Fatal("must not scrobble while vault is locked")
	}

	// Unlock vault mid-track without losing accumulated session time.
	if err := application.UnlockVault(context.Background(), []byte("unlock-mid-pass")); err != nil {
		t.Fatalf("UnlockVault failed: %v", err)
	}
	if eff := application.session.EffectiveListeningTime(); eff < 59.0 {
		t.Fatalf("UnlockVault reset effective listening time: %v", eff)
	}

	// Next tick immediately satisfies eligibility and scrobbles.
	application.Player.TickMock(0.5)
	application.UpdatePlayerTick()
	if !application.IsCurrentTrackScrobbled() {
		t.Fatal("expected track to scrobble immediately on next tick after UnlockVault")
	}

	application.Player.Stop()
	waitForCondition(t, "history recorded after unlock", func() bool {
		top, err := application.Storage.GetMostPlayedTracks(5)
		return err == nil && len(top) == 1
	})
}

func TestLockedAndOriginMismatchStillRecordPlaybackHistory(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")

	cases := []struct {
		name           string
		boundOrigin    string
		configAPIURL   string
		unlockAfterNew bool
	}{
		{
			name:         "locked",
			boundOrigin:  "https://api.listenbrainz.org",
			configAPIURL: "https://api.listenbrainz.org",
		},
		{
			name:           "origin_mismatch",
			boundOrigin:    "https://api.listenbrainz.org",
			configAPIURL:   "https://other.example.com",
			unlockAfterNew: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			configPath := filepath.Join(tmp, "config.toml")
			vaultPath := filepath.Join(tmp, "secrets.v2")
			cfgFile := &config.FileConfig{
				Library:      config.LibrarySettings{MusicDirs: []string{tmp}, DatabasePath: filepath.Join(tmp, "music.db")},
				Player:       config.PlayerSettings{MpvPath: "missing-mpv", DefaultVolume: 80},
				ListenBrainz: config.ListenSettings{Enabled: true, APIURL: tc.configAPIURL, TokenConfigured: true},
			}
			if err := config.NewRepository(configPath).Save(cfgFile); err != nil {
				t.Fatal(err)
			}
			payload, err := secrets.EncodeListenBrainzCredential("secret-token", tc.boundOrigin)
			if err != nil {
				t.Fatal(err)
			}
			if err := secrets.NewVault(vaultPath, nil).SetWithPassphrase(context.Background(), secrets.ListenBrainzTokenName, payload, []byte("history-passphrase")); err != nil {
				t.Fatal(err)
			}

			application, err := NewApp(configPath)
			if err != nil {
				t.Fatal(err)
			}
			defer application.Close()
			application.Player.EnableMockForTests()

			if tc.unlockAfterNew {
				_ = application.UnlockVault(context.Background(), []byte("history-passphrase"))
				if application.VaultStatus() != "origin_mismatch" {
					t.Fatalf("expected origin_mismatch, got %s", application.VaultStatus())
				}
			}

			art, _ := application.Storage.UpsertArtist("Local History Artist")
			alb, _ := application.Storage.UpsertAlbum("Local History Album", art.ID, art.Name, 2026, "", false)
			track := library.Track{
				ID:          "track-history-" + tc.name,
				Path:        filepath.Join(tmp, "song.flac"),
				Title:       "Local Song",
				ArtistID:    art.ID,
				ArtistName:  art.Name,
				AlbumID:     alb.ID,
				AlbumTitle:  alb.Title,
				Duration:    80,
				IsAvailable: true,
			}
			if err := application.Storage.UpsertTrack(&track); err != nil {
				t.Fatal(err)
			}

			application.PlayTrack(track)
			waitForCondition(t, "session started", func() bool {
				cur := application.session.CurrentTrack()
				return cur != nil && cur.ID == track.ID
			})
			for range 100 {
				application.Player.TickMock(0.5)
				application.UpdatePlayerTick()
			}
			application.Player.Stop()

			waitForCondition(t, "local playback history recorded", func() bool {
				top, err := application.Storage.GetMostPlayedTracks(5)
				return err == nil && len(top) == 1 && top[0].ID == track.ID
			})

			pending, err := application.Storage.GetPendingScrobblesCount()
			if err != nil {
				t.Fatal(err)
			}
			if pending != 0 {
				t.Fatalf("expected 0 queued scrobbles in %s state, got %d", tc.name, pending)
			}
		})
	}
}

func TestHistoryAndScrobbleSharePlaybackSession(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/1/validate-token":
			_, _ = w.Write([]byte(`{"valid":true,"user_name":"listener"}`))
		default:
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		}
	}))
	defer server.Close()

	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "music.db")
	configPath := filepath.Join(tmp, "config.toml")
	vaultPath := filepath.Join(tmp, "secrets.v2")
	cfgFile := &config.FileConfig{
		Library:      config.LibrarySettings{MusicDirs: []string{tmp}, DatabasePath: dbPath},
		Player:       config.PlayerSettings{MpvPath: "missing-mpv", DefaultVolume: 80},
		ListenBrainz: config.ListenSettings{Enabled: true, APIURL: server.URL, TokenConfigured: true},
	}
	if err := config.NewRepository(configPath).Save(cfgFile); err != nil {
		t.Fatal(err)
	}
	payload, err := secrets.EncodeListenBrainzCredential("shared-session-token", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := secrets.NewVault(vaultPath, nil).SetWithPassphrase(context.Background(), secrets.ListenBrainzTokenName, payload, []byte("shared-session-pass")); err != nil {
		t.Fatal(err)
	}

	application, err := NewApp(configPath)
	if err != nil {
		t.Fatal(err)
	}
	application.Player.EnableMockForTests()
	if err := application.UnlockVault(context.Background(), []byte("shared-session-pass")); err != nil {
		application.Close()
		t.Fatalf("UnlockVault failed: %v", err)
	}

	art, err := application.Storage.UpsertArtist("Session Artist")
	if err != nil {
		application.Close()
		t.Fatal(err)
	}
	alb, err := application.Storage.UpsertAlbum("Session Album", art.ID, art.Name, 2026, "", false)
	if err != nil {
		application.Close()
		t.Fatal(err)
	}
	track := library.Track{
		ID:          "track-shared-session",
		Path:        filepath.Join(tmp, "shared.flac"),
		Title:       "Shared Session Song",
		ArtistID:    art.ID,
		ArtistName:  art.Name,
		AlbumID:     alb.ID,
		AlbumTitle:  alb.Title,
		Duration:    60,
		IsAvailable: true,
	}
	if err := application.Storage.UpsertTrack(&track); err != nil {
		application.Close()
		t.Fatal(err)
	}

	application.PlayTrack(track)
	waitForCondition(t, "session started", func() bool {
		cur := application.session.CurrentTrack()
		return cur != nil && cur.ID == track.ID
	})

	for range 62 {
		application.Player.TickMock(0.5)
		application.UpdatePlayerTick()
	}
	if !application.IsCurrentTrackScrobbled() {
		application.Close()
		t.Fatal("expected track to be scrobbled at 31s/60s")
	}

	application.Player.Stop()
	waitForCondition(t, "playback history recorded", func() bool {
		top, err := application.Storage.GetMostPlayedTracks(5)
		return err == nil && len(top) == 1
	})
	application.Close()

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	defer db.Close()

	var historySessionID, scrobbleSessionID string
	var historyCount, scrobbleCount int
	if err := db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(session_id), '') FROM playback_history`).Scan(&historyCount, &historySessionID); err != nil {
		t.Fatalf("query playback_history: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(session_id), '') FROM scrobble_queue`).Scan(&scrobbleCount, &scrobbleSessionID); err != nil {
		t.Fatalf("query scrobble_queue: %v", err)
	}
	if historyCount != 1 || scrobbleCount != 1 {
		t.Fatalf("expected 1 history row and 1 scrobble row, got history=%d scrobble=%d", historyCount, scrobbleCount)
	}
	if historySessionID == "" || scrobbleSessionID == "" || historySessionID != scrobbleSessionID {
		t.Fatalf("expected matching non-empty session_id, got history=%q scrobble=%q", historySessionID, scrobbleSessionID)
	}
}
