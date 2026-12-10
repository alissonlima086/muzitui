package mpris

import (
	"testing"

	"github.com/godbus/dbus/v5"

	"music/internal/library"
	"music/internal/player"
)

type mockController struct {
	playPauseCalled bool
	pauseCalled     bool
	resumeCalled    bool
	stopCalled      bool
	nextCalled      bool
	prevCalled      bool
	seekDelta       float64
	seekAbsolutePos float64
	volume          int
	repeatMode      player.RepeatMode
	shuffle         bool
	muted           bool
}

func (m *mockController) PlayPause()                       { m.playPauseCalled = true }
func (m *mockController) Pause()                           { m.pauseCalled = true }
func (m *mockController) Resume()                          { m.resumeCalled = true }
func (m *mockController) Stop()                            { m.stopCalled = true }
func (m *mockController) Next()                            { m.nextCalled = true }
func (m *mockController) Prev()                            { m.prevCalled = true }
func (m *mockController) Seek(delta float64)               { m.seekDelta = delta }
func (m *mockController) SeekAbsolute(pos float64)         { m.seekAbsolutePos = pos }
func (m *mockController) SetVolume(v int)                  { m.volume = v }
func (m *mockController) ToggleMute()                      { m.muted = !m.muted }
func (m *mockController) SetMute(muted bool)               { m.muted = muted }
func (m *mockController) SetRepeat(mode player.RepeatMode) { m.repeatMode = mode }
func (m *mockController) SetShuffle(enabled bool)          { m.shuffle = enabled }

func TestFormatTrackPath(t *testing.T) {
	tests := []struct {
		input    string
		expected dbus.ObjectPath
	}{
		{"", "/org/mpris/MediaPlayer2/track/0"},
		{"track-123-abc", "/org/mpris/MediaPlayer2/track/track_123_abc"},
		{"special:chars/here!", "/org/mpris/MediaPlayer2/track/special_chars_here_"},
		{"valid_123", "/org/mpris/MediaPlayer2/track/valid_123"},
	}

	for _, tc := range tests {
		got := formatTrackPath(tc.input)
		if got != tc.expected {
			t.Errorf("formatTrackPath(%q) = %q, expected %q", tc.input, got, tc.expected)
		}
	}
}

func TestMprisAdapters(t *testing.T) {
	mock := &mockController{}
	svc := &Service{ctrl: mock}
	root := &rootAdapter{svc: svc}
	p := &playerAdapter{svc: svc}

	// Root adapter
	_ = root.Raise()
	_ = root.Quit()
	if !mock.stopCalled {
		t.Errorf("expected Stop on Quit")
	}

	// Player adapter methods
	_ = p.PlayPause()
	if !mock.playPauseCalled {
		t.Errorf("expected PlayPause")
	}

	_ = p.Pause()
	if !mock.pauseCalled {
		t.Errorf("expected Pause")
	}

	_ = p.Play()
	if !mock.resumeCalled {
		t.Errorf("expected Resume")
	}

	_ = p.Next()
	if !mock.nextCalled {
		t.Errorf("expected Next")
	}

	_ = p.Previous()
	if !mock.prevCalled {
		t.Errorf("expected Prev")
	}

	_ = p.Stop()
	if !mock.stopCalled {
		t.Errorf("expected Stop")
	}

	_ = p.MprisSeek(5 * 1e6)
	if mock.seekDelta != 5.0 {
		t.Errorf("expected seekDelta 5.0, got %f", mock.seekDelta)
	}

	_ = p.SetPosition("/org/mpris/MediaPlayer2/track/0", 12*1e6)
	if mock.seekAbsolutePos != 12.0 {
		t.Errorf("expected seekAbsolutePos 12.0, got %f", mock.seekAbsolutePos)
	}

	_ = p.OpenUri("file:///path/to/song.mp3")
}

func TestServiceLifecycleAndState(t *testing.T) {
	mock := &mockController{}
	svc := NewService(mock)
	defer svc.Close()

	// UpdateTrack when nil
	svc.UpdateTrack(nil)

	// UpdateTrack with track
	track := &library.Track{
		ID:           "test-id-1",
		Title:        "Amaranth",
		ArtistName:   "Nightwish",
		AlbumTitle:   "Dark Passion Play",
		AlbumArtist:  "Nightwish",
		TrackNumber:  3,
		Duration:     231.5,
		Path:         "/music/Amaranth.flac",
		CoverArtPath: "/covers/dpp.jpg",
	}
	svc.UpdateTrack(track)

	// UpdateState with different states
	svc.UpdateState(player.Status{
		State:    player.StatePlaying,
		Position: 45.2,
		Volume:   75,
		Repeat:   player.RepeatOne,
		Shuffle:  true,
	})

	svc.UpdateState(player.Status{
		State:    player.StatePaused,
		Position: 50.0,
		Volume:   80,
		Repeat:   player.RepeatAll,
		Shuffle:  false,
	})

	svc.UpdateState(player.Status{
		State:    player.StateStopped,
		Position: 0,
		Volume:   80,
		Repeat:   player.RepeatOff,
		Shuffle:  false,
	})
}
