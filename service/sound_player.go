package service

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"sync"
	"time"

	"ts3client/voice/audio"
	"ts3client/voice/codec"
)

const (
	soundSampleRate             = codec.SampleRate // 48000 Hz
	soundChannels               = 2
	soundFrameSamples           = codec.FrameSamplesPerChannel // 960 samples/ch (20ms)
	soundMaxConcurrent          = 8
	soundDrainTicks             = 6          // 120ms hardware buffer drain after final sample when Wait=true
	soundIdleCloseTicks         = 75         // ~1.5s of silence before auto-releasing playback stream
	soundCacheMaxItems          = 64         // hard entry cap
	soundCacheMaxBytes          = 512 * 1024 // 512 KB total decoded PCM16 cache budget
	soundIdleTrimThresholdBytes = 32 * 1024  // release long spoken cues (>32KB) when playback goes idle
)

// Keep inline data and lazy, app-scoped asset names in separate namespaces.
type soundCacheKey struct {
	name string
	hash uint64
}

type cachedSoundPCM struct {
	samples []int16 // 48kHz mono (when mono=true) or stereo interleaved (when mono=false)
	mono    bool
	lastUse time.Time
}

func (c cachedSoundPCM) sizeBytes() int {
	return len(c.samples) * 2
}

type activeSoundCue struct {
	samples    []int16
	mono       bool
	pos        int // current sample index in samples (always even when mono=false)
	gain       float32
	doneCh     chan struct{}
	drainTicks int
}

func closeCueDone(c *activeSoundCue) {
	if c.doneCh != nil {
		close(c.doneCh)
		c.doneCh = nil
	}
}

// soundPlayer mixes and plays short uncompressed PCM WAV notification cues through
// the user's selected audio playback endpoint using pure-Go audio streams (zero CGO).
type soundPlayer struct {
	app *App

	loadMu        sync.Mutex // serialize named cue loads without blocking the mixer
	mu            sync.Mutex
	closed        bool
	running       bool
	deviceDirty   bool
	cues          []activeSoundCue
	pcmCache      map[soundCacheKey]cachedSoundPCM
	pcmCacheBytes int
	cancelLoop    context.CancelFunc
	loopDone      chan struct{}
	wakeCh        chan struct{}
}

func newSoundPlayer(app *App) *soundPlayer {
	return &soundPlayer{
		app:      app,
		pcmCache: make(map[soundCacheKey]cachedSoundPCM, 16),
		wakeCh:   make(chan struct{}, 1),
	}
}

func (p *soundPlayer) Play(ctx context.Context, req PlaySoundReq) (PlaySoundResp, error) {
	hasData, hasName := len(req.WAVData) != 0, req.CueName != ""
	if hasData == hasName {
		return PlaySoundResp{}, invalidArg("provide exactly one of wavData or cueName")
	}
	if hasName && p.app.opts.LoadSound == nil {
		return PlaySoundResp{}, invalidArg("named sounds are not configured")
	}
	if p.app.opts.DisablePlayback {
		return PlaySoundResp{Played: false}, nil
	}

	vol := req.Volume
	if vol == 0 {
		vol = 1.0
	}
	if vol < 0 {
		vol = 0
	} else if vol > 2.0 {
		vol = 2.0
	}

	// Check active session mute state & master volume.
	masterVol := 1.0
	p.app.sessMu.RLock()
	sess := p.app.session
	p.app.sessMu.RUnlock()
	if sess != nil {
		vs := sess.cli.VoiceStatus()
		if vs.OutputMuted && !req.IgnoreOutputMute {
			return PlaySoundResp{Played: false}, nil
		}
		if vs.MasterVolume > 0 {
			masterVol = vs.MasterVolume
		}
	} else if cfg, err := p.app.store.Settings.Load(); err == nil {
		if cfg.Audio.MasterVolume > 0 {
			masterVol = cfg.Audio.MasterVolume
		}
	}

	gain := float32(math.Min(1.5, vol*math.Min(masterVol, 1.5)))
	if gain <= 0.001 {
		return PlaySoundResp{Played: false}, nil
	}

	pcm, err := p.decodeCached(req)
	if err != nil {
		return PlaySoundResp{Played: false}, invalidArg("invalid wav data: %v", err)
	}
	if len(pcm.samples) == 0 {
		return PlaySoundResp{Played: false}, nil
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return PlaySoundResp{Played: false}, nil
	}
	if len(p.cues) >= soundMaxConcurrent {
		// Drop oldest cue to stay bounded under rapid bursts.
		closeCueDone(&p.cues[0])
		p.cues = p.cues[1:]
	}
	var doneCh chan struct{}
	drain := 0
	if req.Wait {
		doneCh = make(chan struct{})
		drain = soundDrainTicks
	}
	p.cues = append(p.cues, activeSoundCue{
		samples:    pcm.samples,
		mono:       pcm.mono,
		pos:        0,
		gain:       gain,
		doneCh:     doneCh,
		drainTicks: drain,
	})
	if !p.running {
		loopCtx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		p.running = true
		p.cancelLoop = cancel
		p.loopDone = done
		go p.runLoop(loopCtx, done)
	}
	p.mu.Unlock()

	select {
	case p.wakeCh <- struct{}{}:
	default:
	}
	if doneCh != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		select {
		case <-doneCh:
		case <-ctx.Done():
		}
	}
	return PlaySoundResp{Played: true}, nil
}

func (p *soundPlayer) NotifyOutputDeviceChanged() {
	p.mu.Lock()
	p.deviceDirty = true
	p.mu.Unlock()
}

func (p *soundPlayer) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	for i := range p.cues {
		closeCueDone(&p.cues[i])
	}
	p.cues = nil
	clear(p.pcmCache)
	p.pcmCacheBytes = 0
	cancel := p.cancelLoop
	done := p.loopDone
	p.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// lookupPCM returns done on a cache hit or when playback has closed.
func (p *soundPlayer) lookupPCM(key soundCacheKey) (pcm cachedSoundPCM, done bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return cachedSoundPCM{}, true
	}
	pcm, ok := p.pcmCache[key]
	if ok {
		pcm.lastUse = time.Now()
		p.pcmCache[key] = pcm
	}
	return pcm, ok
}

func (p *soundPlayer) decodeCached(req PlaySoundReq) (cachedSoundPCM, error) {
	key := soundCacheKey{name: req.CueName}
	if key.name == "" {
		h := fnv.New64a()
		_, _ = h.Write(req.WAVData)
		key.hash = h.Sum64()
	}
	if cached, done := p.lookupPCM(key); done {
		return cached, nil
	}

	wav := req.WAVData
	if key.name != "" {
		// Serialize only cache misses. Another caller may have loaded this cue
		// or closed the player while we waited.
		p.loadMu.Lock()
		defer p.loadMu.Unlock()
		if cached, done := p.lookupPCM(key); done {
			return cached, nil
		}
		var err error
		wav, err = p.app.opts.LoadSound(key.name)
		if err != nil {
			return cachedSoundPCM{}, err
		}
	}
	decoded, err := decodeWAVToPCM16(wav)
	if err != nil {
		return cachedSoundPCM{}, err
	}
	decoded.lastUse = time.Now()
	entryBytes := decoded.sizeBytes()

	// Only cache cues that fit within the cache byte budget; oversized clips still play directly.
	if entryBytes > 0 && entryBytes <= soundCacheMaxBytes {
		p.mu.Lock()
		if !p.closed {
			if existing, ok := p.pcmCache[key]; ok {
				p.pcmCacheBytes -= existing.sizeBytes()
				delete(p.pcmCache, key)
			}
			for len(p.pcmCache) >= soundCacheMaxItems || (len(p.pcmCache) > 0 && p.pcmCacheBytes+entryBytes > soundCacheMaxBytes) {
				p.evictOldestCacheEntryLocked()
			}
			p.pcmCache[key] = decoded
			p.pcmCacheBytes += entryBytes
		}
		p.mu.Unlock()
	}
	return decoded, nil
}

func (p *soundPlayer) evictOldestCacheEntryLocked() {
	var (
		oldestKey soundCacheKey
		oldestAt  time.Time
		found     bool
	)
	for k, v := range p.pcmCache {
		if !found || v.lastUse.Before(oldestAt) {
			oldestKey = k
			oldestAt = v.lastUse
			found = true
		}
	}
	if found {
		p.pcmCacheBytes -= p.pcmCache[oldestKey].sizeBytes()
		delete(p.pcmCache, oldestKey)
	}
}

func (p *soundPlayer) trimLargeCacheEntriesLocked() {
	for k, v := range p.pcmCache {
		if v.sizeBytes() > soundIdleTrimThresholdBytes {
			p.pcmCacheBytes -= v.sizeBytes()
			delete(p.pcmCache, k)
		}
	}
}

func (p *soundPlayer) openStream() (audio.PlaybackStream, error) {
	mgr, err := p.app.ensureDeviceManager()
	if err != nil {
		return nil, err
	}
	devID := ""
	if cfg, lerr := p.app.store.Settings.Load(); lerr == nil {
		devID = cfg.Audio.OutputDevice
	}
	open := func(id string) (audio.PlaybackStream, error) {
		return mgr.OpenPlayback(audio.StreamConfig{
			DeviceID:       id,
			SampleRate:     soundSampleRate,
			Channels:       soundChannels,
			FrameSize:      soundFrameSamples,
			BufferDuration: audio.DefaultBufferDuration,
		})
	}
	stream, err := open(devID)
	if err != nil && devID != "" && devID != "default" {
		stream, err = open("")
	}
	return stream, err
}

func (p *soundPlayer) runLoop(ctx context.Context, done chan struct{}) {
	defer func() {
		p.mu.Lock()
		for i := range p.cues {
			closeCueDone(&p.cues[i])
		}
		p.cues = nil
		p.trimLargeCacheEntriesLocked()
		p.running = false
		p.cancelLoop = nil
		p.loopDone = nil
		p.mu.Unlock()
		close(done)
	}()

	stream, err := p.openStream()
	if err != nil {
		p.mu.Lock()
		for i := range p.cues {
			closeCueDone(&p.cues[i])
		}
		p.cues = nil
		p.mu.Unlock()
		return
	}
	defer func() {
		if stream != nil {
			_ = stream.Close()
		}
	}()

	const invInt16 = float32(1.0 / 32768.0)
	mixBuf := make([]float32, soundFrameSamples*soundChannels)
	ticker := time.NewTicker(codec.FrameDuration)
	defer ticker.Stop()
	idleTicks := 0

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		reopen := p.deviceDirty
		p.deviceDirty = false
		hasAudio := false
		if len(p.cues) > 0 {
			clear(mixBuf)
			n := 0
			for _, cue := range p.cues {
				avail := len(cue.samples) - cue.pos
				if avail > 0 {
					hasAudio = true
					scale := cue.gain * invInt16
					if cue.mono {
						frames := soundFrameSamples
						if avail < frames {
							frames = avail
						}
						for i := 0; i < frames; i++ {
							s := float32(cue.samples[cue.pos+i]) * scale
							mixBuf[i*2] += s
							mixBuf[i*2+1] += s
						}
						cue.pos += frames
					} else {
						toCopy := len(mixBuf)
						if avail < toCopy {
							toCopy = avail
						}
						for i := 0; i < toCopy; i++ {
							mixBuf[i] += float32(cue.samples[cue.pos+i]) * scale
						}
						cue.pos += toCopy
					}
					if cue.pos < len(cue.samples) || cue.drainTicks > 0 {
						p.cues[n] = cue
						n++
					} else {
						closeCueDone(&cue)
					}
					continue
				}
				if cue.drainTicks > 0 {
					cue.drainTicks--
					if cue.drainTicks > 0 {
						p.cues[n] = cue
						n++
					} else {
						closeCueDone(&cue)
					}
				} else {
					closeCueDone(&cue)
				}
			}
			p.cues = p.cues[:n]
		}
		p.mu.Unlock()

		if reopen {
			if stream != nil {
				_ = stream.Close()
			}
			stream, err = p.openStream()
			if err != nil {
				p.mu.Lock()
				p.cues = nil
				p.mu.Unlock()
				return
			}
		}

		if hasAudio {
			idleTicks = 0
			for i, v := range mixBuf {
				if v > 0.98 {
					mixBuf[i] = 0.98
				} else if v < -0.98 {
					mixBuf[i] = -0.98
				}
			}
			if err := stream.WriteFrame(mixBuf); err != nil {
				return
			}
			continue
		}

		// Write brief trailing silence to let hardware buffer drain cleanly before auto-closing.
		idleTicks++
		if idleTicks > soundIdleCloseTicks {
			return
		}
		clear(mixBuf)
		if err := stream.WriteFrame(mixBuf); err != nil {
			return
		}
	}
}

// decodeWAVToPCM16 parses an uncompressed 16-bit PCM RIFF/WAVE file (1ch or 2ch, any sample rate)
// and linearly resamples it to 48000 Hz int16 while preserving mono layout (75% smaller than stereo float32).
func decodeWAVToPCM16(wav []byte) (cachedSoundPCM, error) {
	if len(wav) < 44 {
		return cachedSoundPCM{}, errors.New("wav shorter than 44 bytes")
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return cachedSoundPCM{}, errors.New("missing RIFF/WAVE header")
	}

	var (
		hasFmt        bool
		audioFormat   uint16
		numChannels   uint16
		sampleRate    uint32
		bitsPerSample uint16
		pcmData       []byte
	)

	off := 12
	for off+8 <= len(wav) {
		chunkID := string(wav[off : off+4])
		chunkSize := int(binary.LittleEndian.Uint32(wav[off+4 : off+8]))
		off += 8
		if chunkSize < 0 || off+chunkSize > len(wav) {
			if chunkID == "data" && off < len(wav) {
				chunkSize = len(wav) - off
			} else {
				break
			}
		}
		chunk := wav[off : off+chunkSize]
		switch chunkID {
		case "fmt ":
			if len(chunk) < 16 {
				return cachedSoundPCM{}, errors.New("truncated fmt chunk")
			}
			audioFormat = binary.LittleEndian.Uint16(chunk[0:2])
			numChannels = binary.LittleEndian.Uint16(chunk[2:4])
			sampleRate = binary.LittleEndian.Uint32(chunk[4:8])
			bitsPerSample = binary.LittleEndian.Uint16(chunk[14:16])
			hasFmt = true
		case "data":
			pcmData = chunk
		}
		off += chunkSize
		if chunkSize%2 == 1 {
			off++ // RIFF word-alignment padding
		}
	}

	if !hasFmt || len(pcmData) == 0 {
		return cachedSoundPCM{}, errors.New("missing fmt or data chunk")
	}
	if audioFormat != 1 || bitsPerSample != 16 {
		return cachedSoundPCM{}, fmt.Errorf("unsupported wav format=%d bits=%d (want PCM 16-bit)", audioFormat, bitsPerSample)
	}
	if numChannels != 1 && numChannels != 2 {
		return cachedSoundPCM{}, fmt.Errorf("unsupported wav channels=%d", numChannels)
	}
	if sampleRate == 0 {
		return cachedSoundPCM{}, errors.New("zero sample rate")
	}

	chans := int(numChannels)
	bytesPerFrame := chans * 2
	srcFrames := len(pcmData) / bytesPerFrame
	if srcFrames == 0 {
		return cachedSoundPCM{mono: chans == 1}, nil
	}

	readSample := func(sampleIdx int) int16 {
		o := sampleIdx * 2
		return int16(binary.LittleEndian.Uint16(pcmData[o : o+2]))
	}

	if sampleRate == soundSampleRate {
		out := make([]int16, srcFrames*chans)
		for i := range out {
			out[i] = readSample(i)
		}
		return cachedSoundPCM{samples: out, mono: chans == 1}, nil
	}

	// Linear resample directly to 48000 Hz int16 preserving mono/stereo channel count.
	ratio := float64(sampleRate) / float64(soundSampleRate)
	outFrames := int(math.Round(float64(srcFrames) / ratio))
	if outFrames <= 0 {
		return cachedSoundPCM{mono: chans == 1}, nil
	}
	out := make([]int16, outFrames*chans)
	if chans == 1 {
		for i := 0; i < outFrames; i++ {
			srcPos := float64(i) * ratio
			idx := int(srcPos)
			frac := float32(srcPos - float64(idx))
			if idx >= srcFrames-1 {
				out[i] = readSample(srcFrames - 1)
				continue
			}
			s0 := float32(readSample(idx))
			s1 := float32(readSample(idx + 1))
			out[i] = clampInt16(s0 + (s1-s0)*frac)
		}
		return cachedSoundPCM{samples: out, mono: true}, nil
	}

	for i := 0; i < outFrames; i++ {
		srcPos := float64(i) * ratio
		idx := int(srcPos)
		frac := float32(srcPos - float64(idx))
		if idx >= srcFrames-1 {
			base := (srcFrames - 1) * 2
			out[i*2] = readSample(base)
			out[i*2+1] = readSample(base + 1)
			continue
		}
		b0 := idx * 2
		b1 := (idx + 1) * 2
		l0, r0 := float32(readSample(b0)), float32(readSample(b0+1))
		l1, r1 := float32(readSample(b1)), float32(readSample(b1+1))
		out[i*2] = clampInt16(l0 + (l1-l0)*frac)
		out[i*2+1] = clampInt16(r0 + (r1-r0)*frac)
	}
	return cachedSoundPCM{samples: out, mono: false}, nil
}

func clampInt16(v float32) int16 {
	if v > 32767 {
		return 32767
	}
	if v < -32768 {
		return -32768
	}
	return int16(math.Round(float64(v)))
}

// decodeWAVToStereo48k parses an uncompressed 16-bit PCM RIFF/WAVE file (1ch or 2ch, any sample rate)
// and linearly resamples it to 48000 Hz stereo interleaved float32 samples in [-1, 1].
func decodeWAVToStereo48k(wav []byte) ([]float32, error) {
	pcm, err := decodeWAVToPCM16(wav)
	if err != nil {
		return nil, err
	}
	if len(pcm.samples) == 0 {
		return nil, nil
	}
	const invInt16 = float32(1.0 / 32768.0)
	if pcm.mono {
		out := make([]float32, len(pcm.samples)*2)
		for i, s := range pcm.samples {
			v := float32(s) * invInt16
			out[i*2] = v
			out[i*2+1] = v
		}
		return out, nil
	}
	out := make([]float32, len(pcm.samples))
	for i, s := range pcm.samples {
		out[i] = float32(s) * invInt16
	}
	return out, nil
}
