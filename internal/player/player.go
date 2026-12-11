package player

import (
	"bufio"
	"fmt"
	"net"
	"os/exec"
	"sync"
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

// Player manages mpv via JSON IPC Unix socket.
type Player struct {
	cmdMu          sync.Mutex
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
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.Lock()
	p.health = HealthStarting
	mpvPath := p.mpvPath
	volume := p.volume
	p.mu.Unlock()

	realMpvPath, err := exec.LookPath(mpvPath)
	if err != nil {
		p.mu.Lock()
		p.startErr = fmt.Errorf("mpv executable %q not found: %w", mpvPath, err)
		p.health = HealthUnavailable
		err = p.startErr
		p.mu.Unlock()
		return err
	}

	conn, child, err := newIPCPair()
	if err != nil {
		p.mu.Lock()
		p.startErr = fmt.Errorf("create mpv IPC pair: %w", err)
		p.health = HealthUnavailable
		err = p.startErr
		p.mu.Unlock()
		return err
	}

	cmd := exec.Command(
		realMpvPath,
		"--idle=yes",
		"--no-video",
		"--keep-open=no",
		"--force-window=no",
		"--gapless-audio=yes",
		"--input-terminal=no",
		"--volume="+fmt.Sprintf("%d", volume),
		"--input-ipc-client=fd://3",
	)

	cmd.ExtraFiles = append(cmd.ExtraFiles, child) // The first ExtraFiles entry is fd 3.
	startErr := cmd.Start()
	_ = child.Close()
	if startErr != nil {
		_ = conn.Close()
		p.mu.Lock()
		p.startErr = fmt.Errorf("start mpv: %w", startErr)
		p.health = HealthUnavailable
		err = p.startErr
		p.mu.Unlock()
		return err
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		_ = conn.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
		return fmt.Errorf("player closed")
	}
	p.cmd = cmd
	p.conn = conn
	p.writer = bufio.NewWriter(conn)
	p.startErr = nil
	p.health = HealthReady
	p.readWG.Add(1)
	p.mu.Unlock()

	go func() {
		defer p.readWG.Done()
		p.readLoop(conn)
	}()

	// Observe properties without holding p.mu so readLoop/handleIPCEvent cannot deadlock.
	for id, property := range []string{"time-pos", "duration", "pause", "volume", "sub-text"} {
		if err := p.sendCommand("observe_property", id+1, property); err != nil {
			p.mu.Lock()
			var startErr error
			if !p.closed {
				p.markUnavailableLocked(fmt.Errorf("initialize mpv observation %q: %w", property, err))
				startErr = p.startErr
			} else {
				startErr = fmt.Errorf("player closed")
			}
			cmdToKill := p.cmd
			p.cmd = nil
			p.mu.Unlock()
			if cmdToKill != nil && cmdToKill.Process != nil {
				_ = cmdToKill.Process.Kill()
				_ = cmdToKill.Wait()
			}
			return startErr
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

	conn := p.conn
	p.conn = nil
	p.writer = nil
	cmd := p.cmd
	p.cmd = nil
	p.mu.Unlock()

	if conn != nil {
		_ = conn.Close()
	}
	p.failPending("player closed")
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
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

// TickMock advances mock time when running without mpv.
func (p *Player) TickMock(deltaSec float64) {
	p.mu.Lock()

	if !p.isMock || p.state != StatePlaying {
		p.mu.Unlock()
		return
	}

	p.position += deltaSec
	if p.duration > 0 && p.position >= p.duration {
		p.notifyTrackEndedLocked("eof")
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
