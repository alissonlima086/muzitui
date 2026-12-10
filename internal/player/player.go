package player

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand"
	"net"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"music/internal/library"
)

// PlayState represents the playback status.
type PlayState string

const (
	StateStopped PlayState = "STOPPED"
	StatePlaying PlayState = "PLAYING"
	StatePaused  PlayState = "PAUSED"
)

// HealthState describes whether commands can currently reach mpv.
type HealthState string

const (
	HealthStarting    HealthState = "STARTING"
	HealthReady       HealthState = "READY"
	HealthUnavailable HealthState = "UNAVAILABLE"
	HealthMock        HealthState = "MOCK"
	HealthClosed      HealthState = "CLOSED"
)

const defaultCommandTimeout = 2 * time.Second

// RepeatMode represents queue repeat behavior.
type RepeatMode string

const (
	RepeatOff RepeatMode = "off"
	RepeatAll RepeatMode = "all"
	RepeatOne RepeatMode = "one"
)

// Status provides a thread-safe snapshot of the player.
type Status struct {
	Health            HealthState
	State             PlayState
	CurrentTrack      *library.Track
	CurrentIndex      int
	QueueLength       int
	ManualQueueLength int
	Position          float64 // in seconds
	Duration          float64 // in seconds
	Volume            int     // 0 - 100
	Muted             bool
	Repeat            RepeatMode
	Shuffle           bool
	SubText           string
	ErrorMsg          string
}

// TrackFinishedCallback is invoked when a track playback ends.
type TrackFinishedCallback func(track *library.Track, position float64, duration float64)

// TrackStartedCallback is invoked when a track starts playing.
type TrackStartedCallback func(track *library.Track)

// TrackEndedCallback is invoked exactly once when the active playback session ends.
type TrackEndedCallback func(track *library.Track, position float64, duration float64, reason string)

// PlayerErrorCallback reports persistent playback/IPC failures to the app.
type PlayerErrorCallback func(error)

type commandResult struct {
	err string
}

type ipcMessage struct {
	Event     string      `json:"event"`
	Name      string      `json:"name"`
	Data      interface{} `json:"data"`
	Reason    string      `json:"reason"`
	FileError string      `json:"file_error"`
	RequestID uint64      `json:"request_id"`
	Error     string      `json:"error"`
}

// Player manages mpv via JSON IPC Unix socket.
type Player struct {
	mu             sync.RWMutex
	pendingMu      sync.Mutex
	callbackWG     sync.WaitGroup
	readWG         sync.WaitGroup
	mpvPath        string
	volume         int
	muted          bool
	cmd            *exec.Cmd
	conn           net.Conn
	writer         *bufio.Writer
	pending        map[uint64]chan commandResult
	commandTimeout time.Duration

	// Context playback sequence (album, playlist, or library list)
	contextQueue  []library.Track
	originalQueue []library.Track
	contextIndex  int

	// Manual user queue (explicitly added via 'a' / Enqueue)
	manualQueue       []library.Track
	isPlayingManual   bool
	manualPlayedCount int

	// Currently playing track
	currentTrack *library.Track

	// Playback history for stepping backwards
	history []library.Track

	state         PlayState
	position      float64
	lastPosUpdate time.Time
	subText       string
	duration      float64
	repeat        RepeatMode
	shuffle       bool
	reqIDCounter  uint64
	isMock        bool
	closed        bool
	startErr      error
	onFinish      TrackFinishedCallback
	onTrackStart  TrackStartedCallback
	onTrackEnd    TrackEndedCallback
	onError       PlayerErrorCallback
	health        HealthState
	lastStartDone chan struct{}
	trackEnded    bool
}

// New creates a new Player.
func New(mpvPath string, initialVolume int) *Player {
	if mpvPath == "" {
		mpvPath = "mpv"
	}
	if initialVolume <= 0 || initialVolume > 100 {
		initialVolume = 80
	}
	return &Player{
		mpvPath:        mpvPath,
		volume:         initialVolume,
		state:          StateStopped,
		contextIndex:   -1,
		repeat:         RepeatOff,
		health:         HealthUnavailable,
		pending:        make(map[uint64]chan commandResult),
		commandTimeout: defaultCommandTimeout,
	}
}

// SetOnFinishCallback sets the callback called when a song completes.
func (p *Player) SetOnFinishCallback(cb TrackFinishedCallback) {
	p.mu.Lock()
	p.onFinish = cb
	p.mu.Unlock()
}

// SetOnTrackStartCallback sets the callback called when a song begins playback.
func (p *Player) SetOnTrackStartCallback(cb TrackStartedCallback) {
	p.mu.Lock()
	p.onTrackStart = cb
	p.mu.Unlock()
}

// SetOnTrackEndCallback sets the unified callback for all terminal reasons.
func (p *Player) SetOnTrackEndCallback(cb TrackEndedCallback) {
	p.mu.Lock()
	p.onTrackEnd = cb
	p.mu.Unlock()
}

func (p *Player) notifyTrackEndedLocked(reason string) {
	if p.currentTrack == nil || p.trackEnded {
		return
	}
	p.trackEnded = true
	if p.closed || p.onTrackEnd == nil {
		return
	}
	t := *p.currentTrack
	position := p.position
	duration := p.duration
	cb := p.onTrackEnd
	previous := p.lastStartDone
	done := make(chan struct{})
	p.lastStartDone = done
	p.callbackWG.Add(1)
	go func() {
		defer p.callbackWG.Done()
		defer close(done)
		if previous != nil {
			<-previous
		}
		cb(&t, position, duration, reason)
	}()
}

// SetOnErrorCallback sets the callback used for playback and IPC failures.
func (p *Player) SetOnErrorCallback(cb PlayerErrorCallback) {
	p.mu.Lock()
	p.onError = cb
	p.mu.Unlock()
}

func (p *Player) notifyTrackStartedLocked() {
	if p.closed || p.onTrackStart == nil || p.currentTrack == nil {
		return
	}
	t := *p.currentTrack
	cb := p.onTrackStart
	previous := p.lastStartDone
	done := make(chan struct{})
	p.lastStartDone = done
	p.callbackWG.Add(1)
	go func() {
		defer p.callbackWG.Done()
		defer close(done)
		if previous != nil {
			<-previous
		}
		cb(&t)
	}()
}

func (p *Player) reportErrorLocked(err error) {
	if err == nil {
		return
	}
	p.startErr = err
	if p.closed || p.onError == nil {
		return
	}
	cb := p.onError
	p.callbackWG.Add(1)
	go func() {
		defer p.callbackWG.Done()
		cb(err)
	}()
}

func (p *Player) markUnavailableLocked(err error) {
	p.notifyTrackEndedLocked("error")
	p.health = HealthUnavailable
	p.state = StateStopped
	p.lastPosUpdate = time.Time{}
	p.writer = nil
	if p.conn != nil {
		_ = p.conn.Close()
		p.conn = nil
	}
	p.reportErrorLocked(err)
}

func (p *Player) clearErrorLocked() {
	p.startErr = nil
}

// Start launches the mpv process and connects to its IPC socket.
func (p *Player) Start() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.health = HealthStarting

	realMpvPath, err := exec.LookPath(p.mpvPath)
	if err != nil {
		p.startErr = fmt.Errorf("mpv executable %q not found: %w", p.mpvPath, err)
		p.health = HealthUnavailable
		return p.startErr
	}

	conn, child, err := newIPCPair()
	if err != nil {
		p.startErr = fmt.Errorf("create mpv IPC pair: %w", err)
		p.health = HealthUnavailable
		return p.startErr
	}

	cmd := exec.Command(
		realMpvPath,
		"--idle=yes",
		"--no-video",
		"--keep-open=no",
		"--force-window=no",
		"--gapless-audio=yes",
		"--input-terminal=no",
		"--volume="+fmt.Sprintf("%d", p.volume),
		"--input-ipc-client=fd://3",
	)

	cmd.ExtraFiles = append(cmd.ExtraFiles, child) // The first ExtraFiles entry is fd 3.
	startErr := cmd.Start()
	_ = child.Close()
	if startErr != nil {
		_ = conn.Close()
		p.startErr = fmt.Errorf("start mpv: %w", startErr)
		p.health = HealthUnavailable
		return p.startErr
	}
	p.cmd = cmd

	p.conn = conn
	p.writer = bufio.NewWriter(conn)
	p.startErr = nil
	p.health = HealthReady

	p.readWG.Add(1)
	go func() {
		defer p.readWG.Done()
		p.readLoop(conn)
	}()

	// Observe properties
	for id, property := range []string{"time-pos", "duration", "pause", "volume", "sub-text"} {
		if err := p.sendCommandLocked("observe_property", id+1, property); err != nil {
			p.markUnavailableLocked(fmt.Errorf("initialize mpv observation %q: %w", property, err))
			if p.cmd != nil && p.cmd.Process != nil {
				_ = p.cmd.Process.Kill()
				_ = p.cmd.Wait()
				p.cmd = nil
			}
			return p.startErr
		}
	}

	return nil
}

// Close terminates mpv and closes its IPC connection.
func (p *Player) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.notifyTrackEndedLocked("shutdown")
	p.closed = true
	p.health = HealthClosed
	p.state = StateStopped

	if p.conn != nil {
		_ = p.conn.Close()
		p.conn = nil
	}
	p.writer = nil

	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_ = p.cmd.Wait()
	}

	p.mu.Unlock()
	p.failPending("player closed")
	p.readWG.Wait()
	p.callbackWG.Wait()
}

// EnableMockForTests enables the deterministic in-memory player used by unit
// tests. Production startup never falls back to this mode automatically.
func (p *Player) EnableMockForTests() {
	p.mu.Lock()
	p.isMock = true
	p.startErr = nil
	p.closed = false
	p.health = HealthMock
	p.mu.Unlock()
}

// Available reports whether playback is backed by mpv or an explicitly
// enabled test player.
func (p *Player) Available() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return !p.closed && (p.health == HealthReady || p.health == HealthMock)
}

func (p *Player) sendCommandLocked(args ...interface{}) error {
	if p.isMock {
		return nil
	}
	if p.writer == nil || p.health != HealthReady {
		if p.startErr != nil {
			return p.startErr
		}
		return fmt.Errorf("mpv IPC is unavailable")
	}

	reqID := atomic.AddUint64(&p.reqIDCounter, 1)
	resultCh := make(chan commandResult, 1)
	p.pendingMu.Lock()
	p.pending[reqID] = resultCh
	p.pendingMu.Unlock()
	cleanupPending := func() {
		p.pendingMu.Lock()
		delete(p.pending, reqID)
		p.pendingMu.Unlock()
	}
	payload := map[string]interface{}{
		"command":    args,
		"request_id": reqID,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		cleanupPending()
		return err
	}

	data = append(data, '\n')
	if _, err := p.writer.Write(data); err != nil {
		cleanupPending()
		p.markUnavailableLocked(fmt.Errorf("write mpv command: %w", err))
		return err
	}

	if err := p.writer.Flush(); err != nil {
		cleanupPending()
		p.markUnavailableLocked(fmt.Errorf("flush mpv command: %w", err))
		return err
	}

	timeout := p.commandTimeout
	if timeout <= 0 {
		timeout = defaultCommandTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case result := <-resultCh:
		if result.err != "" && result.err != "success" {
			err := fmt.Errorf("mpv rejected command: %s", result.err)
			p.reportErrorLocked(err)
			return err
		}
		return nil
	case <-timer.C:
		cleanupPending()
		err := fmt.Errorf("mpv command timed out after %s", timeout)
		p.markUnavailableLocked(err)
		return err
	}
}

func (p *Player) resolvePending(requestID uint64, result commandResult) bool {
	if requestID == 0 {
		return false
	}
	p.pendingMu.Lock()
	resultCh, ok := p.pending[requestID]
	if ok {
		delete(p.pending, requestID)
	}
	p.pendingMu.Unlock()
	if ok {
		resultCh <- result
	}
	return ok
}

func (p *Player) failPending(reason string) {
	p.pendingMu.Lock()
	pending := p.pending
	p.pending = make(map[uint64]chan commandResult)
	p.pendingMu.Unlock()
	for _, resultCh := range pending {
		resultCh <- commandResult{err: reason}
	}
}

func (p *Player) readLoop(conn net.Conn) {
	events := make(chan ipcMessage, 32)
	eventsDone := make(chan struct{})
	go func() {
		defer close(eventsDone)
		for msg := range events {
			p.handleIPCEvent(msg)
		}
	}()

	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		line := scanner.Bytes()
		var msg ipcMessage

		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		if p.resolvePending(msg.RequestID, commandResult{err: msg.Error}) {
			continue
		}
		if msg.Event != "" {
			if msg.Event == "property-change" {
				select {
				case events <- msg:
				default:
					// Property updates are snapshots; dropping an old update is
					// preferable to starving command acknowledgements.
				}
			} else {
				events <- msg
			}
		}
	}
	close(events)
	<-eventsDone

	disconnectErr := scanner.Err()
	if disconnectErr == nil {
		disconnectErr = fmt.Errorf("mpv IPC connection closed")
	} else {
		disconnectErr = fmt.Errorf("mpv IPC read failed: %w", disconnectErr)
	}
	p.failPending(disconnectErr.Error())
	p.mu.Lock()
	if !p.closed && p.conn == conn {
		p.markUnavailableLocked(disconnectErr)
	}
	p.mu.Unlock()
}

func (p *Player) handleIPCEvent(msg ipcMessage) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	switch msg.Event {
	case "property-change":
		switch msg.Name {
		case "time-pos":
			if v, ok := msg.Data.(float64); ok {
				p.position = v
				p.lastPosUpdate = time.Now()
			}
		case "sub-text":
			if s, ok := msg.Data.(string); ok {
				p.subText = strings.TrimSpace(s)
			} else {
				p.subText = ""
			}
		case "duration":
			if v, ok := msg.Data.(float64); ok && v > 0 {
				p.duration = v
			}
		case "pause":
			if v, ok := msg.Data.(bool); ok {
				if v {
					p.state = StatePaused
				} else if p.state != StateStopped {
					p.state = StatePlaying
				}
			}
		case "volume":
			if v, ok := msg.Data.(float64); ok {
				p.volume = int(v)
			}
		}
	case "end-file":
		if msg.Reason == "eof" {
			p.notifyTrackEndedLocked("eof")
			var finishedTrack *library.Track
			pos := p.position
			dur := p.duration
			cb := p.onFinish
			if p.currentTrack != nil {
				t := *p.currentTrack
				finishedTrack = &t
			}
			p.callbackWG.Add(1)
			go func() {
				defer p.callbackWG.Done()
				if cb != nil && finishedTrack != nil {
					cb(finishedTrack, pos, dur)
				}
				p.Next()
			}()
		} else if msg.Reason == "error" {
			p.notifyTrackEndedLocked("error")
			trackTitle := "current track"
			if p.currentTrack != nil && p.currentTrack.Title != "" {
				trackTitle = p.currentTrack.Title
			}
			detail := strings.TrimSpace(msg.FileError)
			if detail == "" {
				detail = "mpv could not play the file"
			}
			p.state = StateStopped
			p.lastPosUpdate = time.Time{}
			p.reportErrorLocked(fmt.Errorf("failed to play %q: %s", trackTitle, detail))
		}
	}
}

// activateTrackLocked asks mpv to accept the file before publishing a playing
// state or notifying integrations. The caller must hold p.mu.
func (p *Player) activateTrackLocked(track library.Track) error {
	if !p.isMock {
		if err := p.sendCommandLocked("loadfile", track.Path, "replace"); err != nil {
			return err
		}
		if err := p.sendCommandLocked("set_property", "pause", false); err != nil {
			return err
		}
	}
	p.currentTrack = &track
	p.trackEnded = false
	p.state = StatePlaying
	p.position = 0
	p.lastPosUpdate = time.Now()
	p.subText = ""
	p.duration = track.Duration
	p.clearErrorLocked()
	p.notifyTrackStartedLocked()
	return nil
}

// Play replaces current track and context queue, playing immediately.
// Preserves any existing manual user queue.
func (p *Player) Play(track library.Track) {
	p.PlayQueue([]library.Track{track}, 0)
}

// PlayQueue sets the context sequence and starts playback at startIndex.
// Preserves any existing manual user queue.
func (p *Player) PlayQueue(tracks []library.Track, startIndex int) {
	if len(tracks) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.isMock && p.health != HealthReady {
		p.state = StateStopped
		if p.startErr == nil {
			p.startErr = fmt.Errorf("mpv player is unavailable")
		}
		return
	}

	if startIndex < 0 || startIndex >= len(tracks) {
		startIndex = 0
	}
	track := tracks[startIndex]
	p.notifyTrackEndedLocked("replaced")
	if err := p.activateTrackLocked(track); err != nil {
		return
	}

	p.contextQueue = make([]library.Track, len(tracks))
	copy(p.contextQueue, tracks)
	p.originalQueue = make([]library.Track, len(tracks))
	copy(p.originalQueue, tracks)
	p.contextIndex = startIndex
	p.isPlayingManual = false
	p.manualPlayedCount = 0
}

// Enqueue appends a track to the manual user queue.
func (p *Player) Enqueue(track library.Track) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.manualQueue = append(p.manualQueue, track)

	if p.currentTrack == nil || p.state == StateStopped {
		_ = p.playNextManualLocked()
	}
}

// playNextManualLocked pops the next track from manualQueue and begins playback.
// Assumes p.mu is held.
func (p *Player) playNextManualLocked() bool {
	if len(p.manualQueue) == 0 {
		return false
	}
	if !p.isMock && p.health != HealthReady {
		return false
	}
	next := p.manualQueue[0]
	if err := p.activateTrackLocked(next); err != nil {
		return false
	}
	p.manualQueue = p.manualQueue[1:]
	p.isPlayingManual = true
	p.manualPlayedCount++
	return true
}

// PlayPause toggles playback between play and pause (alias for TogglePause).
func (p *Player) PlayPause() {
	p.TogglePause()
}

// TogglePause toggles playback between play and pause.
func (p *Player) TogglePause() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.state == StatePlaying {
		if !p.isMock {
			if err := p.sendCommandLocked("set_property", "pause", true); err != nil {
				return
			}
		}
		if !p.isMock && !p.lastPosUpdate.IsZero() {
			elapsed := time.Since(p.lastPosUpdate).Seconds()
			if elapsed > 0 && elapsed < 1.0 {
				p.position += elapsed
			}
		}
		p.lastPosUpdate = time.Time{}
		p.state = StatePaused
	} else if p.state == StatePaused {
		if !p.isMock {
			if err := p.sendCommandLocked("set_property", "pause", false); err != nil {
				return
			}
		}
		p.state = StatePlaying
		p.lastPosUpdate = time.Now()
	}
}

// Pause pauses playback if currently playing.
func (p *Player) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.state == StatePlaying {
		if !p.isMock {
			if err := p.sendCommandLocked("set_property", "pause", true); err != nil {
				return
			}
		}
		if !p.isMock && !p.lastPosUpdate.IsZero() {
			elapsed := time.Since(p.lastPosUpdate).Seconds()
			if elapsed > 0 && elapsed < 1.0 {
				p.position += elapsed
			}
		}
		p.lastPosUpdate = time.Time{}
		p.state = StatePaused
	}
}

// Resume resumes playback if currently paused.
func (p *Player) Resume() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.state == StatePaused {
		if !p.isMock {
			if err := p.sendCommandLocked("set_property", "pause", false); err != nil {
				return
			}
		}
		p.state = StatePlaying
		p.lastPosUpdate = time.Now()
	}
}

// Stop stops playback and resets position.
func (p *Player) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.notifyTrackEndedLocked("stop")

	if !p.isMock {
		if err := p.sendCommandLocked("stop"); err != nil {
			return
		}
	}
	p.state = StateStopped
	p.position = 0
	p.lastPosUpdate = time.Time{}
}

// Next moves to next track: repeats if RepeatOne, prioritizes manualQueue,
// and returns to contextQueue when manualQueue is empty.
func (p *Player) Next() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.notifyTrackEndedLocked("skip")

	// 1. Loop current track (RepeatOne)
	if p.repeat == RepeatOne && p.currentTrack != nil {
		track := *p.currentTrack
		_ = p.activateTrackLocked(track)
		return
	}

	var previous *library.Track
	if p.currentTrack != nil {
		trackCopy := *p.currentTrack
		previous = &trackCopy
	}

	// 2. Prioritize manual user queue
	if len(p.manualQueue) > 0 {
		if p.playNextManualLocked() && previous != nil {
			p.history = append(p.history, *previous)
		}
		return
	}

	// 3. Return to / advance in contextQueue
	nextIndex := p.contextIndex + 1
	if p.currentTrack == nil {
		nextIndex = 0
	}

	if nextIndex < len(p.contextQueue) {
		track := p.contextQueue[nextIndex]
		if err := p.activateTrackLocked(track); err != nil {
			return
		}
		if previous != nil {
			p.history = append(p.history, *previous)
		}
		p.contextIndex = nextIndex
		p.isPlayingManual = false
		p.manualPlayedCount = 0
		return
	}

	// 4. Repeat all context queue if RepeatAll is set
	if p.repeat == RepeatAll && len(p.contextQueue) > 0 {
		track := p.contextQueue[0]
		if err := p.activateTrackLocked(track); err != nil {
			return
		}
		if previous != nil {
			p.history = append(p.history, *previous)
		}
		p.contextIndex = 0
		p.isPlayingManual = false
		p.manualPlayedCount = 0
		return
	}

	// 5. End of playback
	if !p.isMock {
		if err := p.sendCommandLocked("stop"); err != nil {
			return
		}
	}
	if previous != nil {
		p.history = append(p.history, *previous)
	}
	p.state = StateStopped
	p.position = 0
	p.currentTrack = nil
}

// Prev moves to previous track or restarts current track.
func (p *Player) Prev() {
	p.mu.Lock()
	defer p.mu.Unlock()

	// If played more than 3 seconds or at the start, restart current track
	if p.position > 3.0 || (p.contextIndex <= 0 && len(p.history) == 0) {
		if !p.isMock {
			if err := p.sendCommandLocked("seek", 0, "absolute"); err != nil {
				return
			}
		}
		p.position = 0
		return
	}

	// If playing manual track or has history, step back in history
	if p.isPlayingManual && len(p.history) > 0 {
		p.notifyTrackEndedLocked("previous")
		prev := p.history[len(p.history)-1]
		if err := p.activateTrackLocked(prev); err != nil {
			return
		}
		p.history = p.history[:len(p.history)-1]
		return
	}

	// Step back in context queue
	if p.contextIndex > 0 {
		p.notifyTrackEndedLocked("previous")
		previousIndex := p.contextIndex - 1
		track := p.contextQueue[previousIndex]
		if err := p.activateTrackLocked(track); err != nil {
			return
		}
		p.contextIndex = previousIndex
		p.isPlayingManual = false
	}
}

// Seek seeks relative by delta seconds.
func (p *Player) Seek(deltaSec float64) {
	p.mu.Lock()
	defer p.mu.Unlock()

	target := p.position + deltaSec
	if target < 0 {
		target = 0
	}
	if p.duration > 0 && target > p.duration {
		target = p.duration
	}
	if !p.isMock {
		if err := p.sendCommandLocked("seek", deltaSec, "relative"); err != nil {
			return
		}
	}
	p.position = target
	p.lastPosUpdate = time.Now()
}

// SeekAbsolute seeks to an absolute position in seconds.
func (p *Player) SeekAbsolute(targetSec float64) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if targetSec < 0 {
		targetSec = 0
	}
	if p.duration > 0 && targetSec > p.duration {
		targetSec = p.duration
	}
	if !p.isMock {
		if err := p.sendCommandLocked("seek", targetSec, "absolute"); err != nil {
			return
		}
	}
	p.position = targetSec
	p.lastPosUpdate = time.Now()
}

// SetVolume sets volume (0 - 100).
func (p *Player) SetVolume(v int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.setVolumeLocked(v)
}

func (p *Player) setVolumeLocked(v int) {
	if v < 0 {
		v = 0
	} else if v > 100 {
		v = 100
	}
	unmute := p.muted && v > 0
	if !p.isMock {
		if unmute {
			if err := p.sendCommandLocked("set_property", "mute", false); err != nil {
				return
			}
		}
		if err := p.sendCommandLocked("set_property", "volume", v); err != nil {
			return
		}
	}
	p.volume = v
	if unmute {
		p.muted = false
	}
}

// ToggleMute toggles audio mute on and off.
func (p *Player) ToggleMute() {
	p.mu.Lock()
	defer p.mu.Unlock()

	next := !p.muted
	if !p.isMock {
		if err := p.sendCommandLocked("set_property", "mute", next); err != nil {
			return
		}
	}
	p.muted = next
}

// SetMute explicitly sets the mute state.
func (p *Player) SetMute(muted bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.isMock {
		if err := p.sendCommandLocked("set_property", "mute", muted); err != nil {
			return
		}
	}
	p.muted = muted
}

// IsMuted returns whether the player is currently muted.
func (p *Player) IsMuted() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.muted
}

// VolumeUp increases volume by 5%.
func (p *Player) VolumeUp() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.setVolumeLocked(p.volume + 5)
}

// VolumeDown decreases volume by 5%.
func (p *Player) VolumeDown() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.setVolumeLocked(p.volume - 5)
}

// ToggleLoop toggles single track repeat (Loop) on and off.
func (p *Player) ToggleLoop() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.repeat == RepeatOne {
		p.repeat = RepeatOff
	} else {
		p.repeat = RepeatOne
	}
}

// SetRepeat explicitly sets the repeat mode.
func (p *Player) SetRepeat(mode RepeatMode) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.repeat = mode
}

// SetShuffle explicitly enables or disables shuffle.
func (p *Player) SetShuffle(enabled bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.setShuffleLocked(enabled)
}

// ToggleRepeat cycles repeat mode: off -> all -> one -> off.
func (p *Player) ToggleRepeat() {
	p.mu.Lock()
	defer p.mu.Unlock()

	switch p.repeat {
	case RepeatOff:
		p.repeat = RepeatAll
	case RepeatAll:
		p.repeat = RepeatOne
	default:
		p.repeat = RepeatOff
	}
}

// ToggleShuffle toggles queue shuffle.
func (p *Player) ToggleShuffle() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.setShuffleLocked(!p.shuffle)
}

func (p *Player) setShuffleLocked(enabled bool) {
	if p.shuffle == enabled {
		return
	}
	p.shuffle = enabled
	if p.shuffle {
		// Shuffle context queue while keeping current track at index 0
		if len(p.contextQueue) > 1 {
			current := p.contextQueue[p.contextIndex]
			remaining := make([]library.Track, 0, len(p.contextQueue)-1)
			for i, t := range p.contextQueue {
				if i != p.contextIndex {
					remaining = append(remaining, t)
				}
			}
			rand.Shuffle(len(remaining), func(i, j int) {
				remaining[i], remaining[j] = remaining[j], remaining[i]
			})
			p.contextQueue = append([]library.Track{current}, remaining...)
			p.contextIndex = 0
		}
	} else {
		// Restore original queue order
		if len(p.originalQueue) > 0 {
			var currentID string
			if p.currentTrack != nil {
				currentID = p.currentTrack.ID
			}
			p.contextQueue = make([]library.Track, len(p.originalQueue))
			copy(p.contextQueue, p.originalQueue)
			for i, t := range p.contextQueue {
				if t.ID == currentID {
					p.contextIndex = i
					break
				}
			}
		}
	}
}

// ClearQueue clears both context and manual queues.
func (p *Player) ClearQueue() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.notifyTrackEndedLocked("clear-queue")

	if !p.isMock {
		if err := p.sendCommandLocked("stop"); err != nil {
			return
		}
	}
	p.manualQueue = nil
	p.contextQueue = nil
	p.originalQueue = nil
	p.currentTrack = nil
	p.contextIndex = -1
	p.isPlayingManual = false
	p.state = StateStopped
	p.position = 0
}

// GetQueue returns pending tracks: manual queue followed by upcoming context tracks.
func (p *Player) GetQueue() []library.Track {
	p.mu.RLock()
	defer p.mu.RUnlock()

	var res []library.Track
	if len(p.manualQueue) > 0 {
		res = append(res, p.manualQueue...)
	}
	if p.contextIndex+1 < len(p.contextQueue) {
		res = append(res, p.contextQueue[p.contextIndex+1:]...)
	}
	return res
}

// TickMock advances mock time when running without mpv.
func (p *Player) TickMock(deltaSec float64) {
	p.mu.Lock()

	if !p.isMock || p.state != StatePlaying {
		p.mu.Unlock()
		return
	}

	p.position += deltaSec
	if p.duration > 0 && p.position >= p.duration {
		var finishedTrack *library.Track
		pos := p.position
		dur := p.duration
		cb := p.onFinish
		if p.currentTrack != nil {
			t := *p.currentTrack
			finishedTrack = &t
		}
		p.mu.Unlock()

		if cb != nil && finishedTrack != nil {
			cb(finishedTrack, pos, dur)
		}

		p.Next()
		return
	}

	p.mu.Unlock()
}

// GetStatus returns the current status snapshot.
func (p *Player) GetStatus() Status {
	p.mu.RLock()
	defer p.mu.RUnlock()

	totalQueue := len(p.contextQueue) + len(p.manualQueue) + p.manualPlayedCount
	currIdx := p.contextIndex
	if p.isPlayingManual {
		currIdx = p.contextIndex + p.manualPlayedCount
	}

	pos := p.position
	if !p.isMock && p.state == StatePlaying && !p.lastPosUpdate.IsZero() {
		elapsed := time.Since(p.lastPosUpdate).Seconds()
		if elapsed > 0 && elapsed < 1.0 {
			pos += elapsed
			if p.duration > 0 && pos > p.duration {
				pos = p.duration
			}
		}
	}

	var currentTrack *library.Track
	if p.currentTrack != nil {
		trackCopy := *p.currentTrack
		currentTrack = &trackCopy
	}
	errorMsg := ""
	if p.startErr != nil {
		errorMsg = p.startErr.Error()
	}

	return Status{
		Health:            p.health,
		State:             p.state,
		CurrentTrack:      currentTrack,
		CurrentIndex:      currIdx,
		QueueLength:       totalQueue,
		ManualQueueLength: len(p.manualQueue),
		Position:          pos,
		Duration:          p.duration,
		Volume:            p.volume,
		Muted:             p.muted,
		Repeat:            p.repeat,
		Shuffle:           p.shuffle,
		SubText:           p.subText,
		ErrorMsg:          errorMsg,
	}
}
