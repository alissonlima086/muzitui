package player

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand"
	"net"
	"os"
	"os/exec"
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

// RepeatMode represents queue repeat behavior.
type RepeatMode string

const (
	RepeatOff RepeatMode = "off"
	RepeatAll RepeatMode = "all"
	RepeatOne RepeatMode = "one"
)

// Status provides a thread-safe snapshot of the player.
type Status struct {
	State        PlayState
	CurrentTrack *library.Track
	CurrentIndex int
	QueueLength  int
	Position     float64 // in seconds
	Duration     float64 // in seconds
	Volume       int     // 0 - 100
	Repeat       RepeatMode
	Shuffle      bool
	ErrorMsg     string
}

// TrackFinishedCallback is invoked when a track playback ends.
type TrackFinishedCallback func(track *library.Track, position float64, duration float64)

// Player manages mpv via JSON IPC Unix socket.
type Player struct {
	mu             sync.RWMutex
	mpvPath        string
	socketPath     string
	volume         int
	cmd            *exec.Cmd
	conn           net.Conn
	writer         *bufio.Writer
	queue          []library.Track
	originalQueue  []library.Track
	currentIndex   int
	state          PlayState
	position       float64
	duration       float64
	repeat         RepeatMode
	shuffle        bool
	reqIDCounter   uint64
	isMock         bool
	closed         bool
	onFinish       TrackFinishedCallback
}

// New creates a new Player.
func New(mpvPath, socketPath string, initialVolume int) *Player {
	if mpvPath == "" {
		mpvPath = "mpv"
	}
	if initialVolume <= 0 || initialVolume > 100 {
		initialVolume = 80
	}
	return &Player{
		mpvPath:      mpvPath,
		socketPath:   socketPath,
		volume:       initialVolume,
		state:        StateStopped,
		currentIndex: -1,
		repeat:       RepeatOff,
	}
}

// SetOnFinishCallback sets the callback called when a song completes.
func (p *Player) SetOnFinishCallback(cb TrackFinishedCallback) {
	p.mu.Lock()
	p.onFinish = cb
	p.mu.Unlock()
}

// Start launches the mpv process and connects to its IPC socket.
func (p *Player) Start() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	realMpvPath, err := exec.LookPath(p.mpvPath)
	if err != nil {
		p.isMock = true
		return nil
	}

	_ = os.Remove(p.socketPath)

	cmd := exec.Command(
		realMpvPath,
		"--idle=yes",
		"--no-video",
		"--input-terminal=no",
		"--volume="+fmt.Sprintf("%d", p.volume),
		"--input-ipc-server="+p.socketPath,
	)

	if err := cmd.Start(); err != nil {
		p.isMock = true
		return nil
	}
	p.cmd = cmd

	// Wait for IPC socket
	var conn net.Conn
	var dialErr error
	for i := 0; i < 20; i++ {
		time.Sleep(50 * time.Millisecond)
		conn, dialErr = net.Dial("unix", p.socketPath)
		if dialErr == nil {
			break
		}
	}

	if dialErr != nil {
		p.isMock = true
		return nil
	}

	p.conn = conn
	p.writer = bufio.NewWriter(conn)

	go p.readLoop(conn)

	// Observe properties
	_ = p.sendCommandLocked("observe_property", 1, "time-pos")
	_ = p.sendCommandLocked("observe_property", 2, "duration")
	_ = p.sendCommandLocked("observe_property", 3, "pause")
	_ = p.sendCommandLocked("observe_property", 4, "volume")

	return nil
}

// Close gracefully terminates mpv and cleans up socket.
func (p *Player) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true

	if p.conn != nil {
		_ = p.conn.Close()
	}

	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_ = p.cmd.Wait()
	}

	_ = os.Remove(p.socketPath)
	p.mu.Unlock()
}

func (p *Player) sendCommandLocked(args ...interface{}) error {
	if p.isMock || p.writer == nil {
		return nil
	}

	reqID := atomic.AddUint64(&p.reqIDCounter, 1)
	payload := map[string]interface{}{
		"command":    args,
		"request_id": reqID,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	data = append(data, '\n')
	if _, err := p.writer.Write(data); err != nil {
		return err
	}

	return p.writer.Flush()
}

func (p *Player) readLoop(conn net.Conn) {
	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		line := scanner.Bytes()
		var msg struct {
			Event  string      `json:"event"`
			Name   string      `json:"name"`
			Data   interface{} `json:"data"`
			Reason string      `json:"reason"`
		}

		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}

		p.mu.Lock()
		switch msg.Event {
		case "property-change":
			switch msg.Name {
			case "time-pos":
				if v, ok := msg.Data.(float64); ok {
					p.position = v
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
				var finishedTrack *library.Track
				pos := p.position
				dur := p.duration
				cb := p.onFinish
				if p.currentIndex >= 0 && p.currentIndex < len(p.queue) {
					t := p.queue[p.currentIndex]
					finishedTrack = &t
				}
				p.mu.Unlock()

				if cb != nil && finishedTrack != nil {
					cb(finishedTrack, pos, dur)
				}

				p.Next()
				continue
			}
		}
		p.mu.Unlock()
	}
}

// Play replaces current track and plays immediately.
func (p *Player) Play(track library.Track) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.queue = []library.Track{track}
	p.originalQueue = []library.Track{track}
	p.currentIndex = 0
	p.state = StatePlaying
	p.position = 0
	p.duration = track.Duration

	if !p.isMock {
		_ = p.sendCommandLocked("loadfile", track.Path, "replace")
		_ = p.sendCommandLocked("set_property", "pause", false)
	}
}

// PlayQueue sets a list of tracks as queue and starts at startIndex.
func (p *Player) PlayQueue(tracks []library.Track, startIndex int) {
	if len(tracks) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	p.queue = make([]library.Track, len(tracks))
	copy(p.queue, tracks)
	p.originalQueue = make([]library.Track, len(tracks))
	copy(p.originalQueue, tracks)

	if startIndex < 0 || startIndex >= len(tracks) {
		startIndex = 0
	}
	p.currentIndex = startIndex
	track := p.queue[startIndex]
	p.state = StatePlaying
	p.position = 0
	p.duration = track.Duration

	if !p.isMock {
		_ = p.sendCommandLocked("loadfile", track.Path, "replace")
		_ = p.sendCommandLocked("set_property", "pause", false)
	}
}

// Enqueue appends a track to the queue.
func (p *Player) Enqueue(track library.Track) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.queue = append(p.queue, track)
	p.originalQueue = append(p.originalQueue, track)

	if p.currentIndex == -1 || p.state == StateStopped {
		p.currentIndex = len(p.queue) - 1
		p.state = StatePlaying
		p.position = 0
		p.duration = track.Duration

		if !p.isMock {
			_ = p.sendCommandLocked("loadfile", track.Path, "replace")
			_ = p.sendCommandLocked("set_property", "pause", false)
		}
	}
}

// TogglePause toggles playback between play and pause.
func (p *Player) TogglePause() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.state == StatePlaying {
		p.state = StatePaused
		if !p.isMock {
			_ = p.sendCommandLocked("set_property", "pause", true)
		}
	} else if p.state == StatePaused {
		p.state = StatePlaying
		if !p.isMock {
			_ = p.sendCommandLocked("set_property", "pause", false)
		}
	}
}

// Next moves to next track in queue.
func (p *Player) Next() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.repeat == RepeatOne && p.currentIndex >= 0 && p.currentIndex < len(p.queue) {
		p.position = 0
		track := p.queue[p.currentIndex]
		if !p.isMock {
			_ = p.sendCommandLocked("loadfile", track.Path, "replace")
			_ = p.sendCommandLocked("set_property", "pause", false)
		}
		return
	}

	if p.currentIndex+1 < len(p.queue) {
		p.currentIndex++
		track := p.queue[p.currentIndex]
		p.state = StatePlaying
		p.position = 0
		p.duration = track.Duration

		if !p.isMock {
			_ = p.sendCommandLocked("loadfile", track.Path, "replace")
			_ = p.sendCommandLocked("set_property", "pause", false)
		}
	} else if p.repeat == RepeatAll && len(p.queue) > 0 {
		p.currentIndex = 0
		track := p.queue[0]
		p.state = StatePlaying
		p.position = 0
		p.duration = track.Duration

		if !p.isMock {
			_ = p.sendCommandLocked("loadfile", track.Path, "replace")
			_ = p.sendCommandLocked("set_property", "pause", false)
		}
	} else {
		p.state = StateStopped
		p.position = 0
		if !p.isMock {
			_ = p.sendCommandLocked("stop")
		}
	}
}

// Prev moves to previous track or restarts current track.
func (p *Player) Prev() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.position > 3.0 || p.currentIndex <= 0 {
		p.position = 0
		if !p.isMock {
			_ = p.sendCommandLocked("seek", 0, "absolute")
		}
		return
	}

	if p.currentIndex > 0 {
		p.currentIndex--
		track := p.queue[p.currentIndex]
		p.state = StatePlaying
		p.position = 0
		p.duration = track.Duration

		if !p.isMock {
			_ = p.sendCommandLocked("loadfile", track.Path, "replace")
			_ = p.sendCommandLocked("set_property", "pause", false)
		}
	}
}

// Seek seeks relative by delta seconds.
func (p *Player) Seek(deltaSec float64) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.position += deltaSec
	if p.position < 0 {
		p.position = 0
	}
	if p.duration > 0 && p.position > p.duration {
		p.position = p.duration
	}

	if !p.isMock {
		_ = p.sendCommandLocked("seek", deltaSec, "relative")
	}
}

// SetVolume sets volume (0 - 100).
func (p *Player) SetVolume(v int) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if v < 0 {
		v = 0
	} else if v > 100 {
		v = 100
	}
	p.volume = v

	if !p.isMock {
		_ = p.sendCommandLocked("set_property", "volume", v)
	}
}

// VolumeUp increases volume by 5%.
func (p *Player) VolumeUp() {
	p.SetVolume(p.volume + 5)
}

// VolumeDown decreases volume by 5%.
func (p *Player) VolumeDown() {
	p.SetVolume(p.volume - 5)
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

	p.shuffle = !p.shuffle
	if p.shuffle {
		// Shuffle queue while keeping current track at index 0
		if len(p.queue) > 1 {
			current := p.queue[p.currentIndex]
			remaining := make([]library.Track, 0, len(p.queue)-1)
			for i, t := range p.queue {
				if i != p.currentIndex {
					remaining = append(remaining, t)
				}
			}
			rand.Shuffle(len(remaining), func(i, j int) {
				remaining[i], remaining[j] = remaining[j], remaining[i]
			})
			p.queue = append([]library.Track{current}, remaining...)
			p.currentIndex = 0
		}
	} else {
		// Restore original queue order
		if len(p.originalQueue) > 0 {
			var currentID string
			if p.currentIndex >= 0 && p.currentIndex < len(p.queue) {
				currentID = p.queue[p.currentIndex].ID
			}
			p.queue = make([]library.Track, len(p.originalQueue))
			copy(p.queue, p.originalQueue)
			for i, t := range p.queue {
				if t.ID == currentID {
					p.currentIndex = i
					break
				}
			}
		}
	}
}

// ClearQueue clears the queue.
func (p *Player) ClearQueue() {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.queue = nil
	p.originalQueue = nil
	p.currentIndex = -1
	p.state = StateStopped
	p.position = 0
	if !p.isMock {
		_ = p.sendCommandLocked("stop")
	}
}

// GetQueue returns the current playlist queue.
func (p *Player) GetQueue() []library.Track {
	p.mu.RLock()
	defer p.mu.RUnlock()
	res := make([]library.Track, len(p.queue))
	copy(res, p.queue)
	return res
}

// TickMock advances mock time when running without mpv.
func (p *Player) TickMock(deltaSec float64) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.isMock || p.state != StatePlaying {
		return
	}

	p.position += deltaSec
	if p.duration > 0 && p.position >= p.duration {
		p.mu.Unlock()
		p.Next()
		p.mu.Lock()
	}
}

// GetStatus returns the current status snapshot.
func (p *Player) GetStatus() Status {
	p.mu.RLock()
	defer p.mu.RUnlock()

	var cur *library.Track
	if p.currentIndex >= 0 && p.currentIndex < len(p.queue) {
		t := p.queue[p.currentIndex]
		cur = &t
	}

	return Status{
		State:        p.state,
		CurrentTrack: cur,
		CurrentIndex: p.currentIndex,
		QueueLength:  len(p.queue),
		Position:     p.position,
		Duration:     p.duration,
		Volume:       p.volume,
		Repeat:       p.repeat,
		Shuffle:      p.shuffle,
	}
}
