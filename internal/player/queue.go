package player

import (
	"fmt"
	"math/rand"
	"time"

	"music/internal/library"
)

// activateTrack asks mpv to accept the file before publishing a playing
// state or notifying integrations. The caller must hold p.cmdMu and must not hold p.mu.
func (p *Player) activateTrack(track library.Track, onActivated func()) error {
	p.mu.RLock()
	isMock := p.isMock
	p.mu.RUnlock()

	if !isMock {
		if err := p.sendCommand("loadfile", track.Path, "replace"); err != nil {
			return err
		}
		if err := p.sendCommand("set_property", "pause", false); err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return fmt.Errorf("player closed")
	}
	if onActivated != nil {
		onActivated()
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
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.Lock()
	if !p.isMock && p.health != HealthReady {
		p.state = StateStopped
		if p.startErr == nil {
			p.startErr = fmt.Errorf("mpv player is unavailable")
		}
		p.mu.Unlock()
		return
	}

	if startIndex < 0 || startIndex >= len(tracks) {
		startIndex = 0
	}
	track := tracks[startIndex]
	p.notifyTrackEndedLocked("replaced")
	p.mu.Unlock()

	_ = p.activateTrack(track, func() {
		p.contextQueue = make([]library.Track, len(tracks))
		copy(p.contextQueue, tracks)
		p.originalQueue = make([]library.Track, len(tracks))
		copy(p.originalQueue, tracks)
		p.contextIndex = startIndex
		p.isPlayingManual = false
		p.manualPlayedCount = 0
	})
}

// Enqueue appends a track to the manual user queue.
func (p *Player) Enqueue(track library.Track) {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.Lock()
	p.manualQueue = append(p.manualQueue, track)
	shouldStart := p.currentTrack == nil || p.state == StateStopped
	p.mu.Unlock()

	if shouldStart {
		_ = p.playNextManual(nil)
	}
}

// playNextManual pops the next track from manualQueue and begins playback.
// The caller must hold p.cmdMu and must not hold p.mu.
func (p *Player) playNextManual(previous *library.Track) bool {
	p.mu.RLock()
	if len(p.manualQueue) == 0 || (!p.isMock && p.health != HealthReady) {
		p.mu.RUnlock()
		return false
	}
	next := p.manualQueue[0]
	p.mu.RUnlock()

	if err := p.activateTrack(next, func() {
		if len(p.manualQueue) > 0 {
			p.manualQueue = p.manualQueue[1:]
		}
		p.isPlayingManual = true
		p.manualPlayedCount++
		if previous != nil {
			p.history = append(p.history, *previous)
		}
	}); err != nil {
		return false
	}
	return true
}

// PlayPause toggles playback between play and pause (alias for TogglePause).
func (p *Player) PlayPause() {
	p.TogglePause()
}

// TogglePause toggles playback between play and pause.
func (p *Player) TogglePause() {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.RLock()
	state := p.state
	isMock := p.isMock
	p.mu.RUnlock()

	if state == StatePlaying {
		if !isMock {
			if err := p.sendCommand("set_property", "pause", true); err != nil {
				return
			}
		}
		p.mu.Lock()
		if !p.closed {
			if !p.isMock && !p.lastPosUpdate.IsZero() {
				elapsed := time.Since(p.lastPosUpdate).Seconds()
				if elapsed > 0 && elapsed < 1.0 {
					p.position += elapsed
				}
			}
			p.lastPosUpdate = time.Time{}
			p.state = StatePaused
		}
		p.mu.Unlock()
	} else if state == StatePaused {
		if !isMock {
			if err := p.sendCommand("set_property", "pause", false); err != nil {
				return
			}
		}
		p.mu.Lock()
		if !p.closed {
			p.state = StatePlaying
			p.lastPosUpdate = time.Now()
		}
		p.mu.Unlock()
	}
}

// Pause pauses playback if currently playing.
func (p *Player) Pause() {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.RLock()
	state := p.state
	isMock := p.isMock
	p.mu.RUnlock()

	if state == StatePlaying {
		if !isMock {
			if err := p.sendCommand("set_property", "pause", true); err != nil {
				return
			}
		}
		p.mu.Lock()
		if !p.closed {
			if !p.isMock && !p.lastPosUpdate.IsZero() {
				elapsed := time.Since(p.lastPosUpdate).Seconds()
				if elapsed > 0 && elapsed < 1.0 {
					p.position += elapsed
				}
			}
			p.lastPosUpdate = time.Time{}
			p.state = StatePaused
		}
		p.mu.Unlock()
	}
}

// Resume resumes playback if currently paused.
func (p *Player) Resume() {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.RLock()
	state := p.state
	isMock := p.isMock
	p.mu.RUnlock()

	if state == StatePaused {
		if !isMock {
			if err := p.sendCommand("set_property", "pause", false); err != nil {
				return
			}
		}
		p.mu.Lock()
		if !p.closed {
			p.state = StatePlaying
			p.lastPosUpdate = time.Now()
		}
		p.mu.Unlock()
	}
}

// Stop stops playback and resets position.
func (p *Player) Stop() {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.Lock()
	p.notifyTrackEndedLocked("stop")
	isMock := p.isMock
	p.mu.Unlock()

	if !isMock {
		if err := p.sendCommand("stop"); err != nil {
			return
		}
	}
	p.mu.Lock()
	p.state = StateStopped
	p.position = 0
	p.lastPosUpdate = time.Time{}
	p.mu.Unlock()
}

// Next moves to next track: repeats if RepeatOne, prioritizes manualQueue,
// and returns to contextQueue when manualQueue is empty.
func (p *Player) Next() {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.Lock()
	p.notifyTrackEndedLocked("skip")

	// 1. Loop current track (RepeatOne)
	if p.repeat == RepeatOne && p.currentTrack != nil {
		track := *p.currentTrack
		p.mu.Unlock()
		_ = p.activateTrack(track, nil)
		return
	}

	var previous *library.Track
	if p.currentTrack != nil {
		trackCopy := *p.currentTrack
		previous = &trackCopy
	}

	hasManual := len(p.manualQueue) > 0
	nextIndex := p.contextIndex + 1
	if p.currentTrack == nil {
		nextIndex = 0
	}
	var nextContextTrack *library.Track
	if !hasManual && nextIndex < len(p.contextQueue) {
		t := p.contextQueue[nextIndex]
		nextContextTrack = &t
	}
	var repeatAllTrack *library.Track
	if !hasManual && nextContextTrack == nil && p.repeat == RepeatAll && len(p.contextQueue) > 0 {
		t := p.contextQueue[0]
		repeatAllTrack = &t
	}
	isMock := p.isMock
	p.mu.Unlock()

	// 2. Prioritize manual user queue
	if hasManual {
		p.playNextManual(previous)
		return
	}

	// 3. Return to / advance in contextQueue
	if nextContextTrack != nil {
		_ = p.activateTrack(*nextContextTrack, func() {
			if previous != nil {
				p.history = append(p.history, *previous)
			}
			p.contextIndex = nextIndex
			p.isPlayingManual = false
			p.manualPlayedCount = 0
		})
		return
	}

	// 4. Repeat all context queue if RepeatAll is set
	if repeatAllTrack != nil {
		_ = p.activateTrack(*repeatAllTrack, func() {
			if previous != nil {
				p.history = append(p.history, *previous)
			}
			p.contextIndex = 0
			p.isPlayingManual = false
			p.manualPlayedCount = 0
		})
		return
	}

	// 5. End of playback
	if !isMock {
		if err := p.sendCommand("stop"); err != nil {
			return
		}
	}
	p.mu.Lock()
	if previous != nil {
		p.history = append(p.history, *previous)
	}
	p.state = StateStopped
	p.position = 0
	p.currentTrack = nil
	p.mu.Unlock()
}

// Prev moves to previous track or restarts current track.
func (p *Player) Prev() {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.Lock()
	isMock := p.isMock

	// If played more than 3 seconds or at the start, restart current track
	if p.position > 3.0 || (p.contextIndex <= 0 && len(p.history) == 0) {
		p.mu.Unlock()
		if !isMock {
			if err := p.sendCommand("seek", 0, "absolute"); err != nil {
				return
			}
		}
		p.mu.Lock()
		p.position = 0
		p.mu.Unlock()
		return
	}

	// If playing manual track or has history, step back in history
	if p.isPlayingManual && len(p.history) > 0 {
		p.notifyTrackEndedLocked("previous")
		prev := p.history[len(p.history)-1]
		p.mu.Unlock()
		_ = p.activateTrack(prev, func() {
			if len(p.history) > 0 {
				p.history = p.history[:len(p.history)-1]
			}
		})
		return
	}

	// Step back in context queue
	if p.contextIndex > 0 {
		p.notifyTrackEndedLocked("previous")
		previousIndex := p.contextIndex - 1
		track := p.contextQueue[previousIndex]
		p.mu.Unlock()
		_ = p.activateTrack(track, func() {
			p.contextIndex = previousIndex
			p.isPlayingManual = false
		})
		return
	}
	p.mu.Unlock()
}

// Seek seeks relative by delta seconds.
func (p *Player) Seek(deltaSec float64) {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.RLock()
	target := p.position + deltaSec
	if target < 0 {
		target = 0
	}
	if p.duration > 0 && target > p.duration {
		target = p.duration
	}
	isMock := p.isMock
	p.mu.RUnlock()

	if !isMock {
		if err := p.sendCommand("seek", deltaSec, "relative"); err != nil {
			return
		}
	}
	p.mu.Lock()
	p.position = target
	p.lastPosUpdate = time.Now()
	p.mu.Unlock()
}

// SeekAbsolute seeks to an absolute position in seconds.
func (p *Player) SeekAbsolute(targetSec float64) {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.RLock()
	if targetSec < 0 {
		targetSec = 0
	}
	if p.duration > 0 && targetSec > p.duration {
		targetSec = p.duration
	}
	isMock := p.isMock
	p.mu.RUnlock()

	if !isMock {
		if err := p.sendCommand("seek", targetSec, "absolute"); err != nil {
			return
		}
	}
	p.mu.Lock()
	p.position = targetSec
	p.lastPosUpdate = time.Now()
	p.mu.Unlock()
}

// SetVolume sets volume (0 - 100).
func (p *Player) SetVolume(v int) {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()
	p.setVolume(v)
}

func (p *Player) setVolume(v int) {
	if v < 0 {
		v = 0
	} else if v > 100 {
		v = 100
	}
	p.mu.RLock()
	unmute := p.muted && v > 0
	isMock := p.isMock
	p.mu.RUnlock()

	if !isMock {
		if unmute {
			if err := p.sendCommand("set_property", "mute", false); err != nil {
				return
			}
		}
		if err := p.sendCommand("set_property", "volume", v); err != nil {
			return
		}
	}
	p.mu.Lock()
	p.volume = v
	if unmute {
		p.muted = false
	}
	p.mu.Unlock()
}

// ToggleMute toggles audio mute on and off.
func (p *Player) ToggleMute() {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.RLock()
	next := !p.muted
	isMock := p.isMock
	p.mu.RUnlock()

	if !isMock {
		if err := p.sendCommand("set_property", "mute", next); err != nil {
			return
		}
	}
	p.mu.Lock()
	p.muted = next
	p.mu.Unlock()
}

// SetMute explicitly sets the mute state.
func (p *Player) SetMute(muted bool) {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.RLock()
	isMock := p.isMock
	p.mu.RUnlock()

	if !isMock {
		if err := p.sendCommand("set_property", "mute", muted); err != nil {
			return
		}
	}
	p.mu.Lock()
	p.muted = muted
	p.mu.Unlock()
}

// IsMuted returns whether the player is currently muted.
func (p *Player) IsMuted() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.muted
}

// VolumeUp increases volume by 5%.
func (p *Player) VolumeUp() {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.RLock()
	v := p.volume + 5
	p.mu.RUnlock()
	p.setVolume(v)
}

// VolumeDown decreases volume by 5%.
func (p *Player) VolumeDown() {
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.RLock()
	v := p.volume - 5
	p.mu.RUnlock()
	p.setVolume(v)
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
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()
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
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()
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
	p.cmdMu.Lock()
	defer p.cmdMu.Unlock()

	p.mu.Lock()
	p.notifyTrackEndedLocked("clear-queue")
	isMock := p.isMock
	p.mu.Unlock()

	if !isMock {
		if err := p.sendCommand("stop"); err != nil {
			return
		}
	}
	p.mu.Lock()
	p.manualQueue = nil
	p.contextQueue = nil
	p.originalQueue = nil
	p.currentTrack = nil
	p.contextIndex = -1
	p.isPlayingManual = false
	p.state = StateStopped
	p.position = 0
	p.mu.Unlock()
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
