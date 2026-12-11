package player

import (
	"bufio"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"music/internal/library"
)

type testIPCRequest struct {
	Command   []any  `json:"command"`
	RequestID uint64 `json:"request_id"`
}

func newTestIPCPlayer(t *testing.T, response func(testIPCRequest) string) (*Player, net.Conn) {
	t.Helper()
	client, server := net.Pipe()
	p := New("mpv", 80)
	p.mu.Lock()
	p.conn = client
	p.writer = bufio.NewWriter(client)
	p.health = HealthReady
	p.mu.Unlock()
	p.readWG.Add(1)
	go func() {
		defer p.readWG.Done()
		p.readLoop(client)
	}()
	go func() {
		scanner := bufio.NewScanner(server)
		encoder := json.NewEncoder(server)
		for scanner.Scan() {
			var request testIPCRequest
			if json.Unmarshal(scanner.Bytes(), &request) != nil {
				continue
			}
			errText := "success"
			if response != nil {
				errText = response(request)
			}
			_ = encoder.Encode(map[string]any{"request_id": request.RequestID, "error": errText})
		}
	}()
	t.Cleanup(func() {
		p.Close()
		_ = server.Close()
	})
	return p, server
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition was not reached before timeout")
}

func TestStartFailsWithoutSilentMock(t *testing.T) {
	p := New("definitely-not-an-mpv-binary", 80)
	if err := p.Start(); err == nil {
		t.Fatal("expected missing mpv to return an error")
	}
	if p.Available() {
		t.Fatal("player must not become available through an automatic mock fallback")
	}
	if p.GetStatus().ErrorMsg == "" {
		t.Fatal("expected player error to be exposed in status")
	}
}

func TestGetStatusReturnsTrackSnapshot(t *testing.T) {
	p := New("mpv", 80)
	p.EnableMockForTests()
	p.Play(library.Track{ID: "original", Title: "Original"})

	status := p.GetStatus()
	status.CurrentTrack.Title = "mutated externally"
	if got := p.GetStatus().CurrentTrack.Title; got != "Original" {
		t.Fatalf("internal track mutated through status snapshot: %q", got)
	}
}

func TestPlayerQueueControlsAndShuffle(t *testing.T) {
	p := New("mpv", 80)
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

func TestIPCDisconnectMarksPlayerUnavailable(t *testing.T) {
	p, server := newTestIPCPlayer(t, nil)
	if !p.Available() {
		t.Fatal("expected connected test player to be available")
	}
	if err := server.Close(); err != nil {
		t.Fatalf("close server connection: %v", err)
	}
	waitFor(t, func() bool { return !p.Available() })
	status := p.GetStatus()
	if status.Health != HealthUnavailable || status.State != StateStopped {
		t.Fatalf("unexpected state after disconnect: %+v", status)
	}
	if !strings.Contains(status.ErrorMsg, "connection closed") {
		t.Fatalf("expected visible disconnect error, got %q", status.ErrorMsg)
	}
}

func TestRejectedLoadDoesNotPublishPlayingState(t *testing.T) {
	p, _ := newTestIPCPlayer(t, func(request testIPCRequest) string {
		if len(request.Command) > 0 && request.Command[0] == "loadfile" {
			return "loading failed"
		}
		return "success"
	})
	var starts atomic.Int32
	p.SetOnTrackStartCallback(func(*library.Track) { starts.Add(1) })
	p.Play(library.Track{ID: "broken", Title: "Broken", Path: "/missing.flac"})
	status := p.GetStatus()
	if status.State != StateStopped || status.CurrentTrack != nil {
		t.Fatalf("rejected load was published as playback: %+v", status)
	}
	if starts.Load() != 0 {
		t.Fatal("track-start callback ran for a rejected load")
	}
	if !strings.Contains(status.ErrorMsg, "loading failed") {
		t.Fatalf("expected command error in status, got %q", status.ErrorMsg)
	}
}

func TestEndFileErrorStopsAndReportsTrack(t *testing.T) {
	p, server := newTestIPCPlayer(t, nil)
	errorSeen := make(chan error, 1)
	p.SetOnErrorCallback(func(err error) { errorSeen <- err })
	p.Play(library.Track{ID: "bad", Title: "Unreadable", Path: "/bad.flac"})
	if p.GetStatus().State != StatePlaying {
		t.Fatal("expected accepted track to enter playing state")
	}
	if err := json.NewEncoder(server).Encode(map[string]any{
		"event": "end-file", "reason": "error", "file_error": "unsupported format",
	}); err != nil {
		t.Fatalf("send end-file error: %v", err)
	}
	select {
	case err := <-errorSeen:
		if !strings.Contains(err.Error(), "Unreadable") || !strings.Contains(err.Error(), "unsupported format") {
			t.Fatalf("error lacks track context: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("player error callback was not called")
	}
	status := p.GetStatus()
	if status.State != StateStopped {
		t.Fatalf("file error did not stop playback: %+v", status)
	}
}

func TestTrackStartCallbacksRemainOrdered(t *testing.T) {
	p := New("mpv", 80)
	p.EnableMockForTests()
	defer p.Close()

	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	var mu sync.Mutex
	var order []string
	p.SetOnTrackStartCallback(func(track *library.Track) {
		if track.ID == "first" {
			close(firstEntered)
			<-releaseFirst
		}
		mu.Lock()
		order = append(order, track.ID)
		mu.Unlock()
	})

	p.Play(library.Track{ID: "first", Title: "First"})
	<-firstEntered
	p.Play(library.Track{ID: "second", Title: "Second"})
	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	if len(order) != 0 {
		t.Fatalf("later callback overtook the blocked first callback: %v", order)
	}
	mu.Unlock()
	close(releaseFirst)
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(order) == 2
	})
	mu.Lock()
	defer mu.Unlock()
	if order[0] != "first" || order[1] != "second" {
		t.Fatalf("callbacks arrived out of order: %v", order)
	}
}

func TestPropertyEventBeforeResponseDoesNotBlockAcknowledgement(t *testing.T) {
	client, server := net.Pipe()
	p := New("mpv", 80)
	p.mu.Lock()
	p.conn = client
	p.writer = bufio.NewWriter(client)
	p.health = HealthReady
	p.mu.Unlock()
	p.readWG.Add(1)
	go func() {
		defer p.readWG.Done()
		p.readLoop(client)
	}()
	t.Cleanup(func() {
		p.Close()
		_ = server.Close()
	})

	go func() {
		scanner := bufio.NewScanner(server)
		if !scanner.Scan() {
			return
		}
		var request testIPCRequest
		if json.Unmarshal(scanner.Bytes(), &request) != nil {
			return
		}
		encoder := json.NewEncoder(server)
		_ = encoder.Encode(map[string]any{"event": "property-change", "name": "duration", "data": 123.0})
		_ = encoder.Encode(map[string]any{"request_id": request.RequestID, "error": "success"})
	}()

	done := make(chan struct{})
	go func() {
		p.SeekAbsolute(10)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("command response was starved by the preceding property event")
	}
	waitFor(t, func() bool { return p.GetStatus().Duration == 123 })
}

func TestCommandTimeoutMarksPlayerUnavailable(t *testing.T) {
	client, server := net.Pipe()
	p := New("mpv", 80)
	p.mu.Lock()
	p.conn = client
	p.writer = bufio.NewWriter(client)
	p.health = HealthReady
	p.commandTimeout = 25 * time.Millisecond
	p.mu.Unlock()
	p.readWG.Add(1)
	go func() {
		defer p.readWG.Done()
		p.readLoop(client)
	}()
	go func() {
		scanner := bufio.NewScanner(server)
		_ = scanner.Scan() // Consume the command but deliberately never acknowledge it.
	}()
	t.Cleanup(func() {
		p.Close()
		_ = server.Close()
	})

	p.SeekAbsolute(10)
	status := p.GetStatus()
	if status.Health != HealthUnavailable || p.Available() {
		t.Fatalf("timed-out IPC remained available: %+v", status)
	}
	if !strings.Contains(status.ErrorMsg, "timed out") {
		t.Fatalf("expected timeout error, got %q", status.ErrorMsg)
	}
}

func TestNonPropertyEventBurstBeforeCommandAckDoesNotDeadlock(t *testing.T) {
	client, server := net.Pipe()
	p := New("mpv", 80)
	p.mu.Lock()
	p.conn = client
	p.writer = bufio.NewWriter(client)
	p.health = HealthReady
	p.commandTimeout = 500 * time.Millisecond
	p.mu.Unlock()
	p.readWG.Add(1)
	go func() {
		defer p.readWG.Done()
		p.readLoop(client)
	}()
	t.Cleanup(func() {
		p.Close()
		_ = server.Close()
	})

	go func() {
		scanner := bufio.NewScanner(server)
		if !scanner.Scan() {
			return
		}
		var request testIPCRequest
		if json.Unmarshal(scanner.Bytes(), &request) != nil {
			return
		}
		encoder := json.NewEncoder(server)
		// Send >32 non-property-change events before acknowledging the IPC command.
		// Previously this deadlocked readLoop -> events <- msg -> handleIPCEvent -> p.mu.Lock()
		// because sendCommandLocked held p.mu.Lock() while awaiting the ACK.
		for range 50 {
			_ = encoder.Encode(map[string]any{"event": "playback-restart"})
		}
		_ = encoder.Encode(map[string]any{"request_id": request.RequestID, "error": "success"})
	}()

	done := make(chan struct{})
	go func() {
		p.SeekAbsolute(15)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("command deadlocked while non-property-change events arrived before ACK")
	}

	status := p.GetStatus()
	if status.Health != HealthReady || !p.Available() {
		t.Fatalf("expected player to remain HealthReady after event burst, got %+v", status)
	}
	if status.Position != 15 {
		t.Fatalf("expected position 15 after seek, got %v", status.Position)
	}
}

func TestTickMockCompletionReportsEOFReason(t *testing.T) {
	p := New("mpv", 80)
	p.EnableMockForTests()
	defer p.Close()

	var mu sync.Mutex
	var reasons []string
	p.SetOnTrackEndCallback(func(track *library.Track, position float64, duration float64, reason string) {
		mu.Lock()
		reasons = append(reasons, reason)
		mu.Unlock()
	})

	p.PlayQueue([]library.Track{
		{ID: "t1", Title: "Track 1", Duration: 10},
		{ID: "t2", Title: "Track 2", Duration: 20},
	}, 0)

	p.TickMock(10)

	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(reasons) >= 1
	})

	mu.Lock()
	defer mu.Unlock()
	if len(reasons) != 1 || reasons[0] != "eof" {
		t.Fatalf("expected single onTrackEnd reason 'eof', got %v", reasons)
	}
	st := p.GetStatus()
	if st.CurrentTrack == nil || st.CurrentTrack.ID != "t2" {
		t.Fatalf("expected mock playback to advance to t2 after EOF, got %+v", st.CurrentTrack)
	}
}
