package pipeline

import (
	"log"
	"maps"
	"math"
	"sync"
	"time"

	"ts3client/protocol"
	"ts3client/voice/codec"
	vproto "ts3client/voice/protocol"
)

const (
	// DefaultDecoderIdleTimeout is how long an unused remote client's decoder/jitter buffer is kept before reclamation.
	DefaultDecoderIdleTimeout = 5 * time.Second
	// StereoFrameSamples is 20ms @ 48kHz Stereo = 1920 float32 samples.
	StereoFrameSamples = codec.FrameSamplesPerChannel * 2
)

// MixerConfig configures the multi-client voice decoder and stereo mixer.
type MixerConfig struct {
	Jitter       JitterConfig
	IdleTimeout  time.Duration
	MasterVolume float64
	UserVolumes  map[string]float64 // Keyed by Client UID (matches storage.AudioSettings.UserVolumes)
	UIDResolver  func(protocol.ClientId) string
	Logger       *log.Logger
}

// MixerStats aggregates RX mixer metrics across all active remote streams.
type MixerStats struct {
	ActiveDecoders  int
	ActiveTalkers   int
	PacketsReceived uint64
	PacketsPlayed   uint64
	PacketsLost     uint64
	FECRecovered    uint64
	PLCCount        uint64
	DecodeErrors    uint64
}

type rxStream struct {
	clientID     protocol.ClientId
	jb           *JitterBuffer
	dec          codec.Decoder
	codecType    protocol.Codec
	lastActive   time.Time
	legacyWarned bool
	decodeErrors uint64
}

// Mixer manages per-ClientId JitterBuffers and Opus decoders, mixes all active speakers
// into 48kHz Stereo float32 frames with per-user & master volume gains, and applies a soft limiter.
type Mixer struct {
	mu            sync.Mutex
	cfg           MixerConfig
	streams       map[protocol.ClientId]*rxStream
	masterVolume  float64
	uidVolumes    map[string]float64
	clientVolumes map[protocol.ClientId]float64
	outputMuted   bool
	softClipState [2]float32
	scratch       [StereoFrameSamples]float32 // Shared decode scratch protected by mu

	// Cumulative counters from reclaimed streams so stats never jump backwards.
	retiredStats MixerStats
}

// NewMixer creates a concurrency-safe multi-speaker stereo Mixer.
func NewMixer(cfg MixerConfig) *Mixer {
	cfg.Jitter.applyDefaults()
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = DefaultDecoderIdleTimeout
	}
	master := clampVolume(cfg.MasterVolume)
	if cfg.MasterVolume == 0 {
		// Distinguish explicit 0 vs zero-value struct: callers wanting 0 can call SetMasterVolume(0).
		master = 1.0
	}
	uidVols := make(map[string]float64, len(cfg.UserVolumes))
	for k, v := range cfg.UserVolumes {
		uidVols[k] = clampVolume(v)
	}
	return &Mixer{
		cfg:           cfg,
		streams:       make(map[protocol.ClientId]*rxStream),
		masterVolume:  master,
		uidVolumes:    uidVols,
		clientVolumes: make(map[protocol.ClientId]float64),
	}
}

// SetMasterVolume sets the output master gain multiplier in [0.0, 4.0].
func (m *Mixer) SetMasterVolume(vol float64) {
	m.mu.Lock()
	m.masterVolume = clampVolume(vol)
	m.mu.Unlock()
}

// MasterVolume returns the current master gain multiplier.
func (m *Mixer) MasterVolume() float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.masterVolume
}

// SetOutputMuted enables or disables local speaker output (deafen).
func (m *Mixer) SetOutputMuted(muted bool) {
	m.mu.Lock()
	m.outputMuted = muted
	if muted {
		for _, s := range m.streams {
			s.jb.Reset()
			if s.dec != nil {
				s.dec.Reset()
			}
		}
		m.softClipState = [2]float32{}
	}
	m.mu.Unlock()
}

// OutputMuted reports whether local speaker output is muted.
func (m *Mixer) OutputMuted() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.outputMuted
}

// SetUserVolumes replaces the UID-keyed per-user volume map (matching storage.AudioSettings.UserVolumes).
func (m *Mixer) SetUserVolumes(vols map[string]float64) {
	m.mu.Lock()
	m.uidVolumes = make(map[string]float64, len(vols))
	for uid, v := range vols {
		m.uidVolumes[uid] = clampVolume(v)
	}
	m.mu.Unlock()
}

// SetUserVolumeByUID updates a single UID's volume multiplier in [0.0, 4.0].
func (m *Mixer) SetUserVolumeByUID(uid string, vol float64) {
	m.mu.Lock()
	m.uidVolumes[uid] = clampVolume(vol)
	m.mu.Unlock()
}

// DeleteUserVolumeByUID removes a UID volume override (reverts to 1.0).
func (m *Mixer) DeleteUserVolumeByUID(uid string) {
	m.mu.Lock()
	delete(m.uidVolumes, uid)
	m.mu.Unlock()
}

// SetClientVolume overrides volume directly by ClientId (useful when UID is unavailable or in tests).
func (m *Mixer) SetClientVolume(clientID protocol.ClientId, vol float64) {
	m.mu.Lock()
	m.clientVolumes[clientID] = clampVolume(vol)
	m.mu.Unlock()
}

// DeleteClientVolume removes a direct ClientId volume override.
func (m *Mixer) DeleteClientVolume(clientID protocol.ClientId) {
	m.mu.Lock()
	delete(m.clientVolumes, clientID)
	m.mu.Unlock()
}

// UserVolumesSnapshot returns a copy of the UID-keyed volume map.
func (m *Mixer) UserVolumesSnapshot() map[string]float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make(map[string]float64, len(m.uidVolumes))
	maps.Copy(cp, m.uidVolumes)
	return cp
}

// PushPacket enqueues a decoded S2C voice/whisper packet into the sender's JitterBuffer.
// Legacy non-Opus codecs (Speex/CELT) are gracefully skipped after logging a one-time warning.
func (m *Mixer) PushPacket(pkt vproto.S2CVoicePacket, receivedAt time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.outputMuted {
		return
	}

	s, ok := m.streams[pkt.ClientID]
	if !ok {
		if pkt.IsEndOfStream() {
			return
		}
		s = &rxStream{
			clientID:   pkt.ClientID,
			jb:         NewJitterBuffer(m.cfg.Jitter),
			lastActive: receivedAt,
		}
		m.streams[pkt.ClientID] = s
	}
	s.lastActive = receivedAt

	if !pkt.IsEndOfStream() && !codec.IsOpusCodec(pkt.Codec) {
		if !s.legacyWarned {
			s.legacyWarned = true
			if m.cfg.Logger != nil {
				m.cfg.Logger.Printf("[voice] skipping unsupported legacy codec %s from client %d", pkt.Codec, pkt.ClientID)
			}
		}
		return
	}

	s.jb.Push(JitterPacket{
		VoiceID:     pkt.VoiceID,
		Codec:       pkt.Codec,
		Data:        pkt.Data,
		Whisper:     pkt.Whisper,
		EndOfStream: pkt.IsEndOfStream(),
		ReceivedAt:  receivedAt,
	})
}

// MixFrame produces one 20ms 48kHz Stereo float32 frame (1920 samples) into dstStereo,
// mixing all currently speaking clients with per-user & master volume gains and soft-clipping.
// Returns the number of streams that contributed audio to this frame.
func (m *Mixer) MixFrame(dstStereo []float32, now time.Time) int {
	count, _ := m.MixFrameWithActivity(dstStereo, now, nil)
	return count
}

// MixFrameWithActivity tracks decoded frames before per-user and master gain.
// Missing-packet concealment must not prolong speech. Callers dispatch changes
// after the mixer lock has been released.
func (m *Mixer) MixFrameWithActivity(dstStereo []float32, now time.Time, tracker *vproto.TalkTracker) (int, []vproto.TalkChange) {
	if len(dstStereo) < StereoFrameSamples {
		return 0, nil
	}
	dst := dstStereo[:StereoFrameSamples]
	clear(dst)

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.outputMuted {
		m.reclaimIdleLocked(now)
		return 0, nil
	}

	var changes []vproto.TalkChange
	record := func(id protocol.ClientId, pkt JitterPacket, pcm []float32) {
		if tracker == nil {
			return
		}
		if !pkt.EndOfStream {
			if rms, _ := ComputeAudioLevel(pcm); !HasVoiceSignal(rms) {
				return
			}
		}
		if ch, changed := tracker.OnPacket(id, pkt.Whisper, pkt.EndOfStream, now); changed {
			changes = append(changes, ch)
		}
	}
	activeCount := 0
	for _, s := range m.streams {
		res := s.jb.Pop()
		switch res.Kind {
		case PopSilence:
			continue

		case PopEndOfStream:
			record(s.clientID, res.Packet, nil)
			if s.dec != nil {
				s.dec.Reset()
			}
			continue

		case PopPacket:
			if !m.ensureDecoderLocked(s, res.Packet.Codec) {
				continue
			}
			chans := s.dec.Channels()
			n, err := s.dec.DecodeFloat32(res.Packet.Data, m.scratch[:codec.FrameSamplesPerChannel*chans])
			if err != nil {
				s.decodeErrors++
				continue
			}
			s.lastActive = now
			record(s.clientID, res.Packet, m.scratch[:n*chans])
			m.accumulateLocked(dst, m.scratch[:n*chans], n, chans, s.clientID)
			activeCount++

		case PopFEC:
			if !m.ensureDecoderLocked(s, res.NextPacket.Codec) {
				continue
			}
			chans := s.dec.Channels()
			n, err := s.dec.DecodeFEC(res.NextPacket.Data, m.scratch[:codec.FrameSamplesPerChannel*chans])
			if err != nil {
				s.decodeErrors++
				continue
			}
			s.lastActive = now
			record(s.clientID, res.NextPacket, m.scratch[:n*chans])
			m.accumulateLocked(dst, m.scratch[:n*chans], n, chans, s.clientID)
			activeCount++

		case PopPLC:
			if s.dec == nil {
				continue
			}
			chans := s.dec.Channels()
			n, err := s.dec.DecodePLC(m.scratch[:codec.FrameSamplesPerChannel*chans])
			if err != nil {
				s.decodeErrors++
				continue
			}
			s.lastActive = now
			m.accumulateLocked(dst, m.scratch[:n*chans], n, chans, s.clientID)
			activeCount++
		}
	}

	if activeCount > 0 {
		// Opus stateful soft-clipper prevents harsh digital clipping when multiple speakers overlap.
		codec.SoftClipFloat32(dst, 2, m.softClipState[:])
		for i, v := range dst {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				dst[i] = 0
			} else if v > 1.0 {
				dst[i] = 1.0
			} else if v < -1.0 {
				dst[i] = -1.0
			}
		}
	}

	m.reclaimIdleLocked(now)
	return activeCount, changes
}

// RemoveClient immediately closes and removes a speaker's decoder and jitter buffer.
func (m *Mixer) RemoveClient(clientID protocol.ClientId) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.streams[clientID]; ok {
		m.retireStreamLocked(s)
		delete(m.streams, clientID)
	}
}

// Reset removes all active decoders and resets limiter state (e.g. on disconnect or channel leave).
func (m *Mixer) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, s := range m.streams {
		m.retireStreamLocked(s)
		delete(m.streams, id)
	}
	m.softClipState = [2]float32{}
}

// Stats returns aggregated RX decoder/jitter metrics.
func (m *Mixer) Stats() MixerStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := m.retiredStats
	out.ActiveDecoders = len(m.streams)
	for _, s := range m.streams {
		js := s.jb.Stats()
		if s.jb.Active() {
			out.ActiveTalkers++
		}
		out.PacketsReceived += js.PacketsReceived
		out.PacketsPlayed += js.PacketsPlayed
		out.PacketsLost += js.PacketsLost
		out.FECRecovered += js.FECRecovered
		out.PLCCount += js.PLCCount
		out.DecodeErrors += s.decodeErrors
	}
	return out
}

func (m *Mixer) ensureDecoderLocked(s *rxStream, c protocol.Codec) bool {
	if s.dec != nil && s.codecType == c {
		return true
	}
	if s.dec != nil {
		_ = s.dec.Close()
		s.dec = nil
	}
	dec, err := codec.NewDecoder(c)
	if err != nil {
		s.decodeErrors++
		return false
	}
	s.dec = dec
	s.codecType = c
	return true
}

func (m *Mixer) effectiveGainLocked(clientID protocol.ClientId) float32 {
	userVol := 1.0
	if v, ok := m.clientVolumes[clientID]; ok {
		userVol = v
	} else if m.cfg.UIDResolver != nil {
		if uid := m.cfg.UIDResolver(clientID); uid != "" {
			if v, ok := m.uidVolumes[uid]; ok {
				userVol = v
			}
		}
	}
	return float32(m.masterVolume * userVol)
}

func (m *Mixer) accumulateLocked(dstStereo, src []float32, framesPerCh, srcChans int, clientID protocol.ClientId) {
	gain := m.effectiveGainLocked(clientID)
	if gain == 0 {
		return
	}
	if framesPerCh > codec.FrameSamplesPerChannel {
		framesPerCh = codec.FrameSamplesPerChannel
	}
	if srcChans == 1 {
		for i := 0; i < framesPerCh; i++ {
			v := src[i] * gain
			dstStereo[i*2] += v
			dstStereo[i*2+1] += v
		}
		return
	}
	for i := 0; i < framesPerCh; i++ {
		dstStereo[i*2] += src[i*2] * gain
		dstStereo[i*2+1] += src[i*2+1] * gain
	}
}

func (m *Mixer) reclaimIdleLocked(now time.Time) {
	for id, s := range m.streams {
		if !s.jb.Active() && now.Sub(s.lastActive) >= m.cfg.IdleTimeout {
			m.retireStreamLocked(s)
			delete(m.streams, id)
		}
	}
}

func (m *Mixer) retireStreamLocked(s *rxStream) {
	js := s.jb.Stats()
	m.retiredStats.PacketsReceived += js.PacketsReceived
	m.retiredStats.PacketsPlayed += js.PacketsPlayed
	m.retiredStats.PacketsLost += js.PacketsLost
	m.retiredStats.FECRecovered += js.FECRecovered
	m.retiredStats.PLCCount += js.PLCCount
	m.retiredStats.DecodeErrors += s.decodeErrors
	if s.dec != nil {
		_ = s.dec.Close()
		s.dec = nil
	}
}

func clampVolume(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 4.0 {
		return 4.0
	}
	return v
}
