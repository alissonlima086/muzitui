package player

import (
	"testing"

	"music/internal/library"
)

func TestPlayerQueueControlsAndShuffle(t *testing.T) {
	p := New("mpv", "/tmp/non-existent.sock", 80)
	p.isMock = true

	t1 := library.Track{ID: "1", Title: "Track 1", Duration: 100}
	t2 := library.Track{ID: "2", Title: "Track 2", Duration: 200}
	t3 := library.Track{ID: "3", Title: "Track 3", Duration: 300}

	p.Play(t1)
	st := p.GetStatus()
	if st.State != StatePlaying || st.CurrentTrack.ID != "1" {
		t.Fatalf("expected playing track 1, got %+v", st)
	}

	p.Enqueue(t2)
	p.Enqueue(t3)
	st = p.GetStatus()
	if st.QueueLength != 3 {
		t.Errorf("expected queue length 3, got %d", st.QueueLength)
	}

	p.Next()
	st = p.GetStatus()
	if st.CurrentIndex != 1 || st.CurrentTrack.ID != "2" {
		t.Errorf("expected track 2 after next, got index %d, track %+v", st.CurrentIndex, st.CurrentTrack)
	}

	p.TogglePause()
	st = p.GetStatus()
	if st.State != StatePaused {
		t.Errorf("expected paused, got %v", st.State)
	}

	p.TogglePause()
	st = p.GetStatus()
	if st.State != StatePlaying {
		t.Errorf("expected playing after resume, got %v", st.State)
	}

	p.VolumeUp()
	if p.GetStatus().Volume != 85 {
		t.Errorf("expected volume 85, got %d", p.GetStatus().Volume)
	}

	p.ToggleRepeat()
	if p.GetStatus().Repeat != RepeatAll {
		t.Errorf("expected RepeatAll, got %v", p.GetStatus().Repeat)
	}

	p.ToggleShuffle()
	if !p.GetStatus().Shuffle {
		t.Errorf("expected Shuffle true")
	}
}
