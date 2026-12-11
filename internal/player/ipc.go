package player

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"music/internal/library"
)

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

// sendCommand sends an IPC command to mpv and waits for its acknowledgement.
// The caller must hold p.cmdMu and must not hold p.mu.
func (p *Player) sendCommand(args ...interface{}) error {
	p.mu.RLock()
	if p.isMock {
		p.mu.RUnlock()
		return nil
	}
	writer := p.writer
	conn := p.conn
	health := p.health
	startErr := p.startErr
	timeout := p.commandTimeout
	p.mu.RUnlock()

	if writer == nil || health != HealthReady {
		if startErr != nil {
			return startErr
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
	if _, err := writer.Write(data); err != nil {
		cleanupPending()
		p.mu.Lock()
		if !p.closed && p.conn == conn {
			p.markUnavailableLocked(fmt.Errorf("write mpv command: %w", err))
		}
		p.mu.Unlock()
		return err
	}

	if err := writer.Flush(); err != nil {
		cleanupPending()
		p.mu.Lock()
		if !p.closed && p.conn == conn {
			p.markUnavailableLocked(fmt.Errorf("flush mpv command: %w", err))
		}
		p.mu.Unlock()
		return err
	}

	if timeout <= 0 {
		timeout = defaultCommandTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case result := <-resultCh:
		if result.err != "" && result.err != "success" {
			err := fmt.Errorf("mpv rejected command: %s", result.err)
			p.mu.Lock()
			if !p.closed {
				p.reportErrorLocked(err)
			}
			p.mu.Unlock()
			return err
		}
		return nil
	case <-timer.C:
		cleanupPending()
		err := fmt.Errorf("mpv command timed out after %s", timeout)
		p.mu.Lock()
		if !p.closed && p.conn == conn {
			p.markUnavailableLocked(err)
		}
		p.mu.Unlock()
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
