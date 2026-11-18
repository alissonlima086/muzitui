package player

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"music/internal/subsonic"
)

// PlayState represents the current playback status.
type PlayState string

const (
	StateStopped PlayState = "STOPPED"
	StatePlaying PlayState = "PLAYING"
	StatePaused  PlayState = "PAUSED"
)

// PlayItem represents a track in the playback queue.
type PlayItem struct {
	Song      subsonic.Song
	StreamURL string
}

// Status snapshot of player state for UI consumption.
type Status struct {
	State        PlayState
	CurrentItem  *PlayItem
	CurrentIndex int
	QueueLength  int
	Position     float64 // current position in seconds
	Duration     float64 // duration in seconds
	Volume       int     // 0 - 100
	ErrorMsg     string
}

// Player controls audio playback via mpv JSON IPC.
type Player struct {
	mu           sync.RWMutex
	socketPath   string
	volume       int
	cmd          *exec.Cmd
	conn         net.Conn
	writer       *bufio.Writer
	queue        []PlayItem
	currentIndex int
	state        PlayState
	position     float64
	duration     float64
	reqIDCounter uint64
	isMock       bool
	closed       bool
	stopChan     chan struct{}
}

// New creates a new Player instance.
func New(socketPath string, initialVolume int) *Player {
	if initialVolume <= 0 || initialVolume > 100 {
		initialVolume = 80
	}
	return &Player{
		socketPath:   socketPath,
		volume:       initialVolume,
		state:        StateStopped,
		currentIndex: -1,
		stopChan:     make(chan struct{}),
	}
}

// Start launches mpv and establishes the IPC connection.
func (p *Player) Start() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	mpvPath, err := exec.LookPath("mpv")
	if err != nil {
		p.isMock = true
		return nil
	}

	_ = os.Remove(p.socketPath)

	cmd := exec.Command(
		mpvPath,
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

	// Wait briefly for IPC socket to become ready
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

	// Observe necessary properties
	_ = p.sendCommandLocked("observe_property", 1, "time-pos")
	_ = p.sendCommandLocked("observe_property", 2, "duration")
	_ = p.sendCommandLocked("observe_property", 3, "pause")
	_ = p.sendCommandLocked("observe_property", 4, "volume")

	return nil
}

// Close shuts down mpv and cleans up resources.
func (p *Player) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	close(p.stopChan)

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
				if v, ok := msg.Data.(float64); ok {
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
				p.mu.Unlock()
				p.Next()
				continue
			}
		}
		p.mu.Unlock()
	}
}

// Play clears the queue or replaces current track, and plays the song immediately.
func (p *Player) Play(song subsonic.Song, streamURL string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	item := PlayItem{Song: song, StreamURL: streamURL}
	p.queue = []PlayItem{item}
	p.currentIndex = 0
	p.state = StatePlaying
	p.position = 0
	p.duration = float64(song.Duration)

	if p.isMock {
		return
	}

	target := streamURL
	if target == "" {
		target = "null://"
	}

	_ = p.sendCommandLocked("loadfile", target, "replace")
	_ = p.sendCommandLocked("set_property", "pause", false)
}

// Enqueue adds a song to the playback queue.
func (p *Player) Enqueue(song subsonic.Song, streamURL string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	item := PlayItem{Song: song, StreamURL: streamURL}
	p.queue = append(p.queue, item)

	// If stopped or empty, play immediately
	if p.currentIndex == -1 || p.state == StateStopped {
		p.currentIndex = len(p.queue) - 1
		p.state = StatePlaying
		p.position = 0
		p.duration = float64(song.Duration)

		if !p.isMock {
			target := streamURL
			if target == "" {
				target = "null://"
			}
			_ = p.sendCommandLocked("loadfile", target, "replace")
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

// Next advances to the next track in the queue.
func (p *Player) Next() {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.currentIndex+1 < len(p.queue) {
		p.currentIndex++
		item := p.queue[p.currentIndex]
		p.state = StatePlaying
		p.position = 0
		p.duration = float64(item.Song.Duration)

		if !p.isMock {
			target := item.StreamURL
			if target == "" {
				target = "null://"
			}
			_ = p.sendCommandLocked("loadfile", target, "replace")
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

// Prev goes back to the previous track or restarts the current track.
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
		item := p.queue[p.currentIndex]
		p.state = StatePlaying
		p.position = 0
		p.duration = float64(item.Song.Duration)

		if !p.isMock {
			target := item.StreamURL
			if target == "" {
				target = "null://"
			}
			_ = p.sendCommandLocked("loadfile", target, "replace")
			_ = p.sendCommandLocked("set_property", "pause", false)
		}
	}
}

// SetVolume sets the volume level (0-100).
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

// Seek seeks by delta seconds relative to current position.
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

// TickMock advances mock player time (used when running without active mpv playback).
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

// GetStatus returns a snapshot of current player status.
func (p *Player) GetStatus() Status {
	p.mu.RLock()
	defer p.mu.RUnlock()

	var current *PlayItem
	if p.currentIndex >= 0 && p.currentIndex < len(p.queue) {
		item := p.queue[p.currentIndex]
		current = &item
	}

	return Status{
		State:        p.state,
		CurrentItem:  current,
		CurrentIndex: p.currentIndex,
		QueueLength:  len(p.queue),
		Position:     p.position,
		Duration:     p.duration,
		Volume:       p.volume,
	}
}
