package player

import (
	"testing"

	"music/internal/subsonic"
)

func TestPlayerQueueAndControls(t *testing.T) {
	p := New("/tmp/test-non-existent.sock", 75)
	p.isMock = true // run in mock mode without needing mpv process

	s1 := subsonic.Song{ID: "1", Title: "Song 1", Duration: 100}
	s2 := subsonic.Song{ID: "2", Title: "Song 2", Duration: 200}

	p.Play(s1, "http://stream/1")
	st := p.GetStatus()
	if st.State != StatePlaying {
		t.Errorf("expected playing, got %v", st.State)
	}
	if st.CurrentItem == nil || st.CurrentItem.Song.ID != "1" {
		t.Errorf("expected song 1, got %+v", st.CurrentItem)
	}

	p.TogglePause()
	st = p.GetStatus()
	if st.State != StatePaused {
		t.Errorf("expected paused, got %v", st.State)
	}

	p.TogglePause()
	st = p.GetStatus()
	if st.State != StatePlaying {
		t.Errorf("expected playing after toggle, got %v", st.State)
	}

	p.Enqueue(s2, "http://stream/2")
	st = p.GetStatus()
	if st.QueueLength != 2 {
		t.Errorf("expected queue length 2, got %d", st.QueueLength)
	}

	p.Next()
	st = p.GetStatus()
	if st.CurrentIndex != 1 || st.CurrentItem.Song.ID != "2" {
		t.Errorf("expected song 2 playing after next, got index %d, song %+v", st.CurrentIndex, st.CurrentItem)
	}

	p.Prev()
	st = p.GetStatus()
	if st.CurrentIndex != 0 || st.CurrentItem.Song.ID != "1" {
		t.Errorf("expected song 1 playing after prev, got index %d", st.CurrentIndex)
	}

	p.SetVolume(50)
	if p.GetStatus().Volume != 50 {
		t.Errorf("expected volume 50, got %d", p.GetStatus().Volume)
	}

	p.VolumeUp()
	if p.GetStatus().Volume != 55 {
		t.Errorf("expected volume 55, got %d", p.GetStatus().Volume)
	}

	p.VolumeDown()
	if p.GetStatus().Volume != 50 {
		t.Errorf("expected volume 50, got %d", p.GetStatus().Volume)
	}
}
