package player

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"music/internal/library"
)

func TestPlayerContinuousPlayback_MiddleOfAlbum(t *testing.T) {
	p := New("mpv", 80)
	p.isMock = true

	tracks := []library.Track{
		{ID: "t1", Title: "Track 1", Duration: 100},
		{ID: "t2", Title: "Track 2", Duration: 200},
		{ID: "t3", Title: "Track 3", Duration: 150},
		{ID: "t4", Title: "Track 4", Duration: 180},
		{ID: "t5", Title: "Track 5", Duration: 210},
	}

	// Start playback in the middle of album (index 2 = Track 3)
	p.PlayQueue(tracks, 2)
	st := p.GetStatus()
	if st.CurrentTrack == nil || st.CurrentTrack.ID != "t3" {
		t.Fatalf("expected playing Track 3, got %+v", st.CurrentTrack)
	}
	if st.CurrentIndex != 2 {
		t.Fatalf("expected CurrentIndex 2, got %d", st.CurrentIndex)
	}

	// Advance to next track
	p.Next()
	st = p.GetStatus()
	if st.CurrentTrack == nil || st.CurrentTrack.ID != "t4" {
		t.Fatalf("expected Track 4 after Next, got %+v", st.CurrentTrack)
	}
	if st.CurrentIndex != 3 {
		t.Fatalf("expected CurrentIndex 3, got %d", st.CurrentIndex)
	}

	// Advance to next track
	p.Next()
	st = p.GetStatus()
	if st.CurrentTrack == nil || st.CurrentTrack.ID != "t5" {
		t.Fatalf("expected Track 5 after Next, got %+v", st.CurrentTrack)
	}
	if st.CurrentIndex != 4 {
		t.Fatalf("expected CurrentIndex 4, got %d", st.CurrentIndex)
	}

	// End of album without repeat should stop
	p.Next()
	st = p.GetStatus()
	if st.State != StateStopped {
		t.Fatalf("expected StateStopped at end of album, got %v", st.State)
	}
	if st.CurrentTrack != nil {
		t.Fatalf("expected nil CurrentTrack at end of album, got %+v", st.CurrentTrack)
	}
}

func TestPlayerManualQueue_PriorityAndResumeContext(t *testing.T) {
	p := New("mpv", 80)
	p.isMock = true

	albumTracks := []library.Track{
		{ID: "alb-1", Title: "Album Track 1", Duration: 100},
		{ID: "alb-2", Title: "Album Track 2", Duration: 200},
		{ID: "alb-3", Title: "Album Track 3", Duration: 300},
	}

	manual1 := library.Track{ID: "man-1", Title: "Manual Track 1", Duration: 150}
	manual2 := library.Track{ID: "man-2", Title: "Manual Track 2", Duration: 250}

	// Start playing album at track 1 (index 0)
	p.PlayQueue(albumTracks, 0)
	if p.GetStatus().CurrentTrack.ID != "alb-1" {
		t.Fatalf("expected alb-1 playing")
	}

	// User enqueues two tracks manually
	p.Enqueue(manual1)
	p.Enqueue(manual2)

	st := p.GetStatus()
	if st.ManualQueueLength != 2 {
		t.Fatalf("expected ManualQueueLength 2, got %d", st.ManualQueueLength)
	}
	// alb-1 must still be playing
	if st.CurrentTrack.ID != "alb-1" {
		t.Fatalf("expected alb-1 still playing after Enqueue, got %s", st.CurrentTrack.ID)
	}

	// When alb-1 finishes, manual queue has priority!
	p.Next()
	st = p.GetStatus()
	if st.CurrentTrack == nil || st.CurrentTrack.ID != "man-1" {
		t.Fatalf("expected manual track 1 to play next, got %+v", st.CurrentTrack)
	}
	if st.ManualQueueLength != 1 {
		t.Fatalf("expected ManualQueueLength 1 after first manual track popped, got %d", st.ManualQueueLength)
	}

	// When man-1 finishes, man-2 should play
	p.Next()
	st = p.GetStatus()
	if st.CurrentTrack == nil || st.CurrentTrack.ID != "man-2" {
		t.Fatalf("expected manual track 2 to play, got %+v", st.CurrentTrack)
	}
	if st.ManualQueueLength != 0 {
		t.Fatalf("expected ManualQueueLength 0 after second manual track popped, got %d", st.ManualQueueLength)
	}

	// When manual queue is exhausted, it MUST resume album context at alb-2 (index 1)!
	p.Next()
	st = p.GetStatus()
	if st.CurrentTrack == nil || st.CurrentTrack.ID != "alb-2" {
		t.Fatalf("expected return to context alb-2, got %+v", st.CurrentTrack)
	}
	if st.CurrentIndex != 1 {
		t.Fatalf("expected context index 1 (alb-2), got %d", st.CurrentIndex)
	}

	// Then continue to alb-3
	p.Next()
	st = p.GetStatus()
	if st.CurrentTrack == nil || st.CurrentTrack.ID != "alb-3" {
		t.Fatalf("expected alb-3 to play, got %+v", st.CurrentTrack)
	}
	if st.CurrentIndex != 2 {
		t.Fatalf("expected context index 2 (alb-3), got %d", st.CurrentIndex)
	}
}

func TestPlayerLoop_SingleTrackRepeat(t *testing.T) {
	p := New("mpv", 80)
	p.isMock = true

	var startCount atomic.Int32
	var finishCount atomic.Int32

	p.SetOnTrackStartCallback(func(track *library.Track) {
		startCount.Add(1)
	})
	p.SetOnFinishCallback(func(track *library.Track, position float64, duration float64) {
		finishCount.Add(1)
	})

	t1 := library.Track{ID: "t1", Title: "Loop Track", Duration: 100}
	t2 := library.Track{ID: "t2", Title: "Next Track", Duration: 150}

	p.PlayQueue([]library.Track{t1, t2}, 0)
	if p.GetStatus().Repeat != RepeatOff {
		t.Fatalf("expected initial RepeatOff")
	}

	// Toggle loop on
	p.ToggleLoop()
	if p.GetStatus().Repeat != RepeatOne {
		t.Fatalf("expected RepeatOne after ToggleLoop, got %v", p.GetStatus().Repeat)
	}

	// Advance with TickMock until track completes
	p.TickMock(105)

	// In loop mode, track t1 should have repeated!
	st := p.GetStatus()
	if st.CurrentTrack == nil || st.CurrentTrack.ID != "t1" {
		t.Fatalf("expected t1 to loop and replay, got %+v", st.CurrentTrack)
	}
	if st.State != StatePlaying {
		t.Fatalf("expected StatePlaying after loop restart, got %v", st.State)
	}
	if st.Position != 0 {
		t.Fatalf("expected position reset to 0 after loop restart, got %.2f", st.Position)
	}

	// Now toggle loop off
	p.ToggleLoop()
	if p.GetStatus().Repeat != RepeatOff {
		t.Fatalf("expected RepeatOff after second ToggleLoop, got %v", p.GetStatus().Repeat)
	}

	// Now next completion should move to t2
	p.Next()
	st = p.GetStatus()
	if st.CurrentTrack == nil || st.CurrentTrack.ID != "t2" {
		t.Fatalf("expected t2 to play after loop disabled, got %+v", st.CurrentTrack)
	}
}

func TestPlayerLoop_InteractionWithManualQueue(t *testing.T) {
	p := New("mpv", 80)
	p.isMock = true

	t1 := library.Track{ID: "t1", Title: "Track 1", Duration: 100}
	m1 := library.Track{ID: "m1", Title: "Manual 1", Duration: 150}

	p.Play(t1)
	p.ToggleLoop() // Loop is ON for t1
	p.Enqueue(m1)  // User enqueues m1

	// Track finishes while Loop is active -> should repeat t1
	p.Next()
	if p.GetStatus().CurrentTrack.ID != "t1" {
		t.Fatalf("expected t1 to repeat while loop is active")
	}

	// When user turns loop off and advances -> manual track m1 plays!
	p.ToggleLoop() // Loop OFF
	p.Next()
	if p.GetStatus().CurrentTrack.ID != "m1" {
		t.Fatalf("expected m1 to play once loop is toggled off, got %s", p.GetStatus().CurrentTrack.ID)
	}
}

func TestPlayerPrev_SeekOrStepBack(t *testing.T) {
	p := New("mpv", 80)
	p.isMock = true

	tracks := []library.Track{
		{ID: "t1", Title: "Track 1", Duration: 100},
		{ID: "t2", Title: "Track 2", Duration: 200},
	}
	p.PlayQueue(tracks, 1) // Start at t2

	// Position > 3.0 seconds -> Prev() should restart current track at 0
	p.position = 10.0
	p.Prev()
	if p.GetStatus().Position != 0 {
		t.Fatalf("expected position reset to 0 on Prev when > 3s, got %.2f", p.GetStatus().Position)
	}
	if p.GetStatus().CurrentTrack.ID != "t2" {
		t.Fatalf("expected still on t2 after restart")
	}

	// Position <= 3.0 seconds -> Prev() should step back to t1
	p.position = 1.0
	p.Prev()
	if p.GetStatus().CurrentTrack.ID != "t1" {
		t.Fatalf("expected step back to t1, got %s", p.GetStatus().CurrentTrack.ID)
	}
	if p.GetStatus().CurrentIndex != 0 {
		t.Fatalf("expected context index 0, got %d", p.GetStatus().CurrentIndex)
	}
}

func createSilenceWav(path string, durationSec float64) error {
	sampleRate := uint32(44100)
	numChannels := uint16(1)
	bitsPerSample := uint16(16)
	numSamples := uint32(float64(sampleRate) * durationSec)
	dataSize := numSamples * uint32(numChannels) * uint32(bitsPerSample/8)
	fileSize := 36 + dataSize

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	f.Write([]byte("RIFF"))
	_ = binary.Write(f, binary.LittleEndian, fileSize)
	f.Write([]byte("WAVE"))

	f.Write([]byte("fmt "))
	_ = binary.Write(f, binary.LittleEndian, uint32(16))
	_ = binary.Write(f, binary.LittleEndian, uint16(1))
	_ = binary.Write(f, binary.LittleEndian, numChannels)
	_ = binary.Write(f, binary.LittleEndian, sampleRate)
	byteRate := sampleRate * uint32(numChannels) * uint32(bitsPerSample/8)
	_ = binary.Write(f, binary.LittleEndian, byteRate)
	blockAlign := numChannels * (bitsPerSample / 8)
	_ = binary.Write(f, binary.LittleEndian, blockAlign)
	_ = binary.Write(f, binary.LittleEndian, bitsPerSample)

	f.Write([]byte("data"))
	_ = binary.Write(f, binary.LittleEndian, dataSize)
	silence := make([]byte, dataSize)
	_, err = f.Write(silence)
	return err
}

func TestPlayerAutoAdvance_RealMpv(t *testing.T) {
	mpvPath, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv binary not found, skipping real mpv test")
	}

	tempDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tempDir, "mpv.conf"), []byte("ao=null\n"), 0600); err != nil {
		t.Fatalf("failed to configure mpv audio output: %v", err)
	}
	t.Setenv("MPV_HOME", tempDir)

	f1 := filepath.Join(tempDir, "track1.wav")
	f2 := filepath.Join(tempDir, "track2.wav")
	if err := createSilenceWav(f1, 0.3); err != nil {
		t.Fatalf("failed to create wav 1: %v", err)
	}
	if err := createSilenceWav(f2, 0.3); err != nil {
		t.Fatalf("failed to create wav 2: %v", err)
	}

	p := New(mpvPath, 80)
	if err := p.Start(); err != nil {
		t.Fatalf("failed to start player: %v", err)
	}
	defer p.Close()

	if p.isMock {
		t.Skip("player fell back to mock mode")
	}

	tracks := []library.Track{
		{ID: "t1", Title: "Track 1", Path: f1, Duration: 0.3},
		{ID: "t2", Title: "Track 2", Path: f2, Duration: 0.3},
	}

	p.PlayQueue(tracks, 0)

	// Wait up to 3 seconds for auto-advance to track 2
	advanced := false
	start := time.Now()
	for time.Since(start) < 3*time.Second {
		time.Sleep(100 * time.Millisecond)
		st := p.GetStatus()
		if st.CurrentTrack != nil && st.CurrentTrack.ID == "t2" {
			advanced = true
			break
		}
	}

	if !advanced {
		st := p.GetStatus()
		title := "nil"
		if st.CurrentTrack != nil {
			title = st.CurrentTrack.Title
		}
		t.Fatalf("expected auto-advance to track 2, got %s (State: %s, Pos: %.2f)", title, st.State, st.Position)
	}
}

func TestPlayerMute(t *testing.T) {
	p := New("mpv", 80)
	p.isMock = true

	if p.IsMuted() {
		t.Errorf("expected initial IsMuted false")
	}

	p.ToggleMute()
	if !p.IsMuted() {
		t.Errorf("expected IsMuted true after ToggleMute")
	}
	if !p.GetStatus().Muted {
		t.Errorf("expected GetStatus().Muted true")
	}

	p.ToggleMute()
	if p.IsMuted() {
		t.Errorf("expected IsMuted false after second ToggleMute")
	}

	p.SetMute(true)
	if !p.IsMuted() {
		t.Errorf("expected IsMuted true after SetMute(true)")
	}

	// Adjusting volume un-mutes automatically
	p.SetVolume(85)
	if p.IsMuted() {
		t.Errorf("expected un-mute after SetVolume")
	}
	if p.volume != 85 {
		t.Errorf("expected volume 85, got %d", p.volume)
	}
}
