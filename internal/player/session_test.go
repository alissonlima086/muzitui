package player

import (
	"testing"
	"time"

	"music/internal/library"
)

func TestTrackEndCallbackCoversSkipStopAndReplacement(t *testing.T) {
	p := New("", 80)
	p.EnableMockForTests()
	events := make(chan string, 4)
	p.SetOnTrackEndCallback(func(track *library.Track, position, duration float64, reason string) {
		events <- track.ID + ":" + reason
	})

	p.PlayQueue([]library.Track{{ID: "one"}, {ID: "two"}}, 0)
	p.Next()
	p.Stop()
	p.Play(library.Track{ID: "three"})
	p.Play(library.Track{ID: "four"})
	p.Close()

	want := []string{"one:skip", "two:stop", "three:replaced", "four:shutdown"}
	for _, expected := range want {
		select {
		case got := <-events:
			if got != expected {
				t.Fatalf("event = %q, want %q", got, expected)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for %q", expected)
		}
	}
}
