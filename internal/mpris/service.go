package mpris

import (
	"net/url"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"

	"music/internal/library"
	"music/internal/player"
)

const (
	mprisObjectPath  = "/org/mpris/MediaPlayer2"
	mprisServiceName = "org.mpris.MediaPlayer2.muzitui"
	ifaceRoot        = "org.mpris.MediaPlayer2"
	ifacePlayer      = "org.mpris.MediaPlayer2.Player"
)

// Controller defines the subset of Player operations needed by MPRIS.
type Controller interface {
	PlayPause()
	Pause()
	Resume()
	Stop()
	Next()
	Prev()
	Seek(deltaSec float64)
	SeekAbsolute(posSec float64)
	SetVolume(vol int)
	ToggleMute()
	SetMute(muted bool)
	SetRepeat(mode player.RepeatMode)
	SetShuffle(enabled bool)
}

// Service manages the D-Bus MPRIS v2 interface.
type Service struct {
	mu           sync.RWMutex
	conn         *dbus.Conn
	props        *prop.Properties
	ctrl         Controller
	enabled      bool
	currentTrack *library.Track

	lastStatus  string
	lastLoop    string
	lastShuffle bool
	lastVolume  float64
}

type rootAdapter struct {
	svc *Service
}

func (r *rootAdapter) Raise() *dbus.Error {
	return nil
}

func (r *rootAdapter) Quit() *dbus.Error {
	if r.svc != nil && r.svc.ctrl != nil {
		r.svc.ctrl.Stop()
	}
	return nil
}

type playerAdapter struct {
	svc *Service
}

func (p *playerAdapter) Next() *dbus.Error {
	if p.svc != nil && p.svc.ctrl != nil {
		p.svc.ctrl.Next()
	}
	return nil
}

func (p *playerAdapter) Previous() *dbus.Error {
	if p.svc != nil && p.svc.ctrl != nil {
		p.svc.ctrl.Prev()
	}
	return nil
}

func (p *playerAdapter) Pause() *dbus.Error {
	if p.svc != nil && p.svc.ctrl != nil {
		p.svc.ctrl.Pause()
	}
	return nil
}

func (p *playerAdapter) PlayPause() *dbus.Error {
	if p.svc != nil && p.svc.ctrl != nil {
		p.svc.ctrl.PlayPause()
	}
	return nil
}

func (p *playerAdapter) Stop() *dbus.Error {
	if p.svc != nil && p.svc.ctrl != nil {
		p.svc.ctrl.Stop()
	}
	return nil
}

func (p *playerAdapter) Play() *dbus.Error {
	if p.svc != nil && p.svc.ctrl != nil {
		p.svc.ctrl.Resume()
	}
	return nil
}

func (p *playerAdapter) MprisSeek(offset int64) *dbus.Error {
	if p.svc != nil && p.svc.ctrl != nil {
		p.svc.ctrl.Seek(float64(offset) / 1e6)
	}
	return nil
}

func (p *playerAdapter) SetPosition(trackID dbus.ObjectPath, position int64) *dbus.Error {
	if p.svc != nil && p.svc.ctrl != nil {
		p.svc.ctrl.SeekAbsolute(float64(position) / 1e6)
	}
	return nil
}

func (p *playerAdapter) OpenUri(uri string) *dbus.Error {
	return nil
}

// NewService initializes and exports the MPRIS D-Bus interface.
// If D-Bus is unavailable, it returns a disabled Service gracefully without failing.
func NewService(ctrl Controller) *Service {
	s := &Service{
		ctrl:        ctrl,
		lastStatus:  "Stopped",
		lastLoop:    "None",
		lastShuffle: false,
		lastVolume:  0.8,
	}

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		// D-Bus not available in this environment
		return s
	}

	reply, err := conn.RequestName(mprisServiceName, dbus.NameFlagReplaceExisting)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		_ = conn.Close()
		return s
	}

	root := &rootAdapter{svc: s}
	pAdapter := &playerAdapter{svc: s}

	if err := conn.Export(root, mprisObjectPath, ifaceRoot); err != nil {
		_ = conn.Close()
		return s
	}

	playerMethods := map[string]any{
		"Next":        pAdapter.Next,
		"Previous":    pAdapter.Previous,
		"Pause":       pAdapter.Pause,
		"PlayPause":   pAdapter.PlayPause,
		"Stop":        pAdapter.Stop,
		"Play":        pAdapter.Play,
		"Seek":        pAdapter.MprisSeek,
		"SetPosition": pAdapter.SetPosition,
		"OpenUri":     pAdapter.OpenUri,
	}
	if err := conn.ExportMethodTable(playerMethods, mprisObjectPath, ifacePlayer); err != nil {
		_ = conn.Close()
		return s
	}

	propsSpec := prop.Map{
		ifaceRoot: {
			"CanQuit":             {Value: false, Writable: false, Emit: prop.EmitFalse},
			"Fullscreen":          {Value: false, Writable: false, Emit: prop.EmitFalse},
			"CanSetFullscreen":    {Value: false, Writable: false, Emit: prop.EmitFalse},
			"CanRaise":            {Value: false, Writable: false, Emit: prop.EmitFalse},
			"HasTrackList":        {Value: false, Writable: false, Emit: prop.EmitFalse},
			"Identity":            {Value: "MuziTUI", Writable: false, Emit: prop.EmitFalse},
			"SupportedUriSchemes": {Value: []string{"file"}, Writable: false, Emit: prop.EmitFalse},
			"SupportedMimeTypes": {
				Value: []string{
					"audio/mpeg",
					"audio/flac",
					"audio/ogg",
					"audio/mp4",
					"audio/opus",
					"audio/x-wav",
				},
				Writable: false,
				Emit:     prop.EmitFalse,
			},
		},
		ifacePlayer: {
			"PlaybackStatus": {Value: "Stopped", Writable: false, Emit: prop.EmitTrue},
			"LoopStatus": {
				Value:    "None",
				Writable: true,
				Emit:     prop.EmitTrue,
				Callback: func(c *prop.Change) *dbus.Error {
					if modeStr, ok := c.Value.(string); ok && s.ctrl != nil {
						switch modeStr {
						case "None":
							s.ctrl.SetRepeat(player.RepeatOff)
						case "Track":
							s.ctrl.SetRepeat(player.RepeatOne)
						case "Playlist":
							s.ctrl.SetRepeat(player.RepeatAll)
						}
					}
					return nil
				},
			},
			"Rate": {Value: 1.0, Writable: false, Emit: prop.EmitFalse},
			"Shuffle": {
				Value:    false,
				Writable: true,
				Emit:     prop.EmitTrue,
				Callback: func(c *prop.Change) *dbus.Error {
					if shuf, ok := c.Value.(bool); ok && s.ctrl != nil {
						s.ctrl.SetShuffle(shuf)
					}
					return nil
				},
			},
			"Metadata": {Value: make(map[string]dbus.Variant), Writable: false, Emit: prop.EmitInvalidates},
			"Volume": {
				Value:    0.8,
				Writable: true,
				Emit:     prop.EmitTrue,
				Callback: func(c *prop.Change) *dbus.Error {
					if vol, ok := c.Value.(float64); ok && s.ctrl != nil {
						if vol < 0 {
							vol = 0
						}
						if vol > 1 {
							vol = 1
						}
						s.ctrl.SetVolume(int(vol * 100))
					}
					return nil
				},
			},
			"Position":    {Value: int64(0), Writable: false, Emit: prop.EmitFalse},
			"MinimumRate": {Value: 1.0, Writable: false, Emit: prop.EmitFalse},
			"MaximumRate": {Value: 1.0, Writable: false, Emit: prop.EmitFalse},
			"CanGoNext":   {Value: true, Writable: false, Emit: prop.EmitFalse},
			"CanGoPrevious": {
				Value:    true,
				Writable: false,
				Emit:     prop.EmitFalse,
			},
			"CanPlay":    {Value: true, Writable: false, Emit: prop.EmitFalse},
			"CanPause":   {Value: true, Writable: false, Emit: prop.EmitFalse},
			"CanSeek":    {Value: true, Writable: false, Emit: prop.EmitFalse},
			"CanControl": {Value: true, Writable: false, Emit: prop.EmitFalse},
		},
	}

	props, err := prop.Export(conn, mprisObjectPath, propsSpec)
	if err != nil {
		_ = conn.Close()
		return s
	}

	// Wrap org.freedesktop.DBus.Properties with safeProperties to ensure map cloning on Get/GetAll,
	// preventing concurrent data races when D-Bus serializes the metadata map.
	_ = conn.Export(&safeProperties{svc: s, props: props}, mprisObjectPath, "org.freedesktop.DBus.Properties")

	node := &introspect.Node{
		Name: mprisObjectPath,
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			{
				Name:       ifaceRoot,
				Methods:    introspect.Methods(root),
				Properties: props.Introspection(ifaceRoot),
			},
			{
				Name:       ifacePlayer,
				Methods:    introspect.Methods(pAdapter),
				Properties: props.Introspection(ifacePlayer),
			},
		},
	}
	_ = conn.Export(introspect.NewIntrospectable(node), mprisObjectPath, "org.freedesktop.DBus.Introspectable")

	s.conn = conn
	s.props = props
	s.enabled = true
	return s
}

// IsEnabled returns true if the MPRIS service is registered and active on D-Bus.
func (s *Service) IsEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enabled
}

// UpdateTrack updates the MPRIS Metadata property with current track information.
func (s *Service) UpdateTrack(t *library.Track) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.enabled || s.props == nil {
		return
	}
	if t != nil && s.currentTrack != nil && s.currentTrack.ID == t.ID && s.currentTrack.Title == t.Title {
		return
	}
	s.currentTrack = t

	meta := make(map[string]dbus.Variant)
	if t != nil {
		trackID := formatTrackPath(t.ID)
		meta["mpris:trackid"] = dbus.MakeVariant(trackID)
		meta["mpris:length"] = dbus.MakeVariant(int64(t.Duration * 1e6))
		meta["xesam:title"] = dbus.MakeVariant(t.Title)

		if t.ArtistName != "" {
			meta["xesam:artist"] = dbus.MakeVariant([]string{t.ArtistName})
		}
		if t.AlbumTitle != "" {
			meta["xesam:album"] = dbus.MakeVariant(t.AlbumTitle)
		}
		if t.AlbumArtist != "" {
			meta["xesam:albumArtist"] = dbus.MakeVariant([]string{t.AlbumArtist})
		}
		if t.TrackNumber > 0 {
			meta["xesam:trackNumber"] = dbus.MakeVariant(int32(t.TrackNumber))
		}
		if t.Path != "" {
			meta["xesam:url"] = dbus.MakeVariant((&url.URL{Scheme: "file", Path: t.Path}).String())
		}
		if t.CoverArtPath != "" {
			meta["mpris:artUrl"] = dbus.MakeVariant((&url.URL{Scheme: "file", Path: t.CoverArtPath}).String())
		}
	}

	s.props.SetMust(ifacePlayer, "Metadata", meta)
}

// UpdateState syncs playback status, volume, loop, shuffle, and position with D-Bus.
func (s *Service) UpdateState(st player.Status) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if !s.enabled || s.props == nil {
		return
	}

	// 1. PlaybackStatus
	statusStr := "Stopped"
	switch st.State {
	case player.StatePlaying:
		statusStr = "Playing"
	case player.StatePaused:
		statusStr = "Paused"
	}
	if statusStr != s.lastStatus {
		s.lastStatus = statusStr
		s.props.SetMust(ifacePlayer, "PlaybackStatus", statusStr)
	}

	// 2. LoopStatus
	loopStr := "None"
	switch st.Repeat {
	case player.RepeatOne:
		loopStr = "Track"
	case player.RepeatAll:
		loopStr = "Playlist"
	}
	if loopStr != s.lastLoop {
		s.lastLoop = loopStr
		s.props.SetMust(ifacePlayer, "LoopStatus", loopStr)
	}

	// 3. Shuffle
	if st.Shuffle != s.lastShuffle {
		s.lastShuffle = st.Shuffle
		s.props.SetMust(ifacePlayer, "Shuffle", st.Shuffle)
	}

	// 4. Volume (0.0 - 1.0)
	vol := float64(st.Volume) / 100.0
	if st.Muted {
		vol = 0.0
	}
	if vol != s.lastVolume {
		s.lastVolume = vol
		s.props.SetMust(ifacePlayer, "Volume", vol)
	}

	// 5. Position (in microseconds, EmitFalse to avoid bus spam)
	posMicro := int64(st.Position * 1e6)
	s.props.SetMust(ifacePlayer, "Position", posMicro)
}

// Close closes the D-Bus connection and unregisters the MPRIS service.
func (s *Service) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.enabled && s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
		s.props = nil
		s.enabled = false
	}
}

func formatTrackPath(id string) dbus.ObjectPath {
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return '_'
	}, id)
	if clean == "" {
		clean = "0"
	}
	return dbus.ObjectPath("/org/mpris/MediaPlayer2/track/" + clean)
}

type safeProperties struct {
	svc   *Service
	props *prop.Properties
}

func (sp *safeProperties) Get(iface, property string) (dbus.Variant, *dbus.Error) {
	sp.svc.mu.RLock()
	defer sp.svc.mu.RUnlock()

	v, err := sp.props.Get(iface, property)
	if err != nil {
		return v, err
	}
	if iface == ifacePlayer && property == "Metadata" {
		if m, ok := v.Value().(map[string]dbus.Variant); ok {
			cp := make(map[string]dbus.Variant, len(m))
			for k, val := range m {
				cp[k] = val
			}
			return dbus.MakeVariant(cp), nil
		}
	}
	return v, nil
}

func (sp *safeProperties) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	sp.svc.mu.RLock()
	defer sp.svc.mu.RUnlock()

	all, err := sp.props.GetAll(iface)
	if err != nil {
		return nil, err
	}
	if iface == ifacePlayer {
		if metaV, ok := all["Metadata"]; ok {
			if m, ok := metaV.Value().(map[string]dbus.Variant); ok {
				cp := make(map[string]dbus.Variant, len(m))
				for k, val := range m {
					cp[k] = val
				}
				all["Metadata"] = dbus.MakeVariant(cp)
			}
		}
	}
	return all, nil
}

func (sp *safeProperties) Set(iface, property string, newv dbus.Variant) *dbus.Error {
	sp.svc.mu.Lock()
	defer sp.svc.mu.Unlock()
	return sp.props.Set(iface, property, newv)
}
