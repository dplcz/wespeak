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
	soundSampleRate     = codec.SampleRate // 48000 Hz
	soundChannels       = 2
	soundFrameSamples   = codec.FrameSamplesPerChannel // 960 samples/ch (20ms)
	soundMaxConcurrent  = 8
	soundDrainTicks     = 6  // 120ms hardware buffer drain after final sample when Wait=true
	soundIdleCloseTicks = 75 // ~1.5s of silence before auto-releasing playback stream
	soundCacheMaxItems  = 64
)

type activeSoundCue struct {
	samples    []float32 // 48kHz stereo interleaved
	pos        int       // current float index (always even)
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

	mu             sync.Mutex
	closed         bool
	running        bool
	deviceDirty    bool
	cues           []activeSoundCue
	pcmCache       map[uint64][]float32
	cancelLoop     context.CancelFunc
	loopDone       chan struct{}
	wakeCh         chan struct{}
}

func newSoundPlayer(app *App) *soundPlayer {
	return &soundPlayer{
		app:      app,
		pcmCache: make(map[uint64][]float32, 32),
		wakeCh:   make(chan struct{}, 1),
	}
}

func (p *soundPlayer) Play(ctx context.Context, req PlaySoundReq) (PlaySoundResp, error) {
	if len(req.WAVData) == 0 {
		return PlaySoundResp{Played: false}, invalidArg("wavData is required")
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

	samples, err := p.decodeCached(req.WAVData)
	if err != nil {
		return PlaySoundResp{Played: false}, invalidArg("invalid wav data: %v", err)
	}
	if len(samples) == 0 {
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
		samples:    samples,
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

func (p *soundPlayer) decodeCached(wav []byte) ([]float32, error) {
	h := fnv.New64a()
	_, _ = h.Write(wav)
	key := h.Sum64()

	p.mu.Lock()
	if cached, ok := p.pcmCache[key]; ok {
		p.mu.Unlock()
		return cached, nil
	}
	p.mu.Unlock()

	samples, err := decodeWAVToStereo48k(wav)
	if err != nil {
		return nil, err
	}

	p.mu.Lock()
	if len(p.pcmCache) >= soundCacheMaxItems {
		clear(p.pcmCache)
	}
	p.pcmCache[key] = samples
	p.mu.Unlock()
	return samples, nil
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
					toCopy := len(mixBuf)
					if avail < toCopy {
						toCopy = avail
					}
					for i := 0; i < toCopy; i++ {
						mixBuf[i] += cue.samples[cue.pos+i] * cue.gain
					}
					cue.pos += toCopy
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

// decodeWAVToStereo48k parses an uncompressed 16-bit PCM RIFF/WAVE file (1ch or 2ch, any sample rate)
// and linearly resamples it to 48000 Hz stereo interleaved float32 samples in [-1, 1].
func decodeWAVToStereo48k(wav []byte) ([]float32, error) {
	if len(wav) < 44 {
		return nil, errors.New("wav shorter than 44 bytes")
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return nil, errors.New("missing RIFF/WAVE header")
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
				return nil, errors.New("truncated fmt chunk")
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
		return nil, errors.New("missing fmt or data chunk")
	}
	if audioFormat != 1 || bitsPerSample != 16 {
		return nil, fmt.Errorf("unsupported wav format=%d bits=%d (want PCM 16-bit)", audioFormat, bitsPerSample)
	}
	if numChannels != 1 && numChannels != 2 {
		return nil, fmt.Errorf("unsupported wav channels=%d", numChannels)
	}
	if sampleRate == 0 {
		return nil, errors.New("zero sample rate")
	}

	bytesPerFrame := int(numChannels) * 2
	srcFrames := len(pcmData) / bytesPerFrame
	if srcFrames == 0 {
		return nil, nil
	}

	// Read source frames into normalized float32 stereo [L, R, ...].
	srcStereo := make([]float32, srcFrames*2)
	const invInt16 = float32(1.0 / 32768.0)
	if numChannels == 1 {
		for i := 0; i < srcFrames; i++ {
			s := float32(int16(binary.LittleEndian.Uint16(pcmData[i*2:i*2+2]))) * invInt16
			srcStereo[i*2] = s
			srcStereo[i*2+1] = s
		}
	} else {
		for i := 0; i < srcFrames; i++ {
			l := float32(int16(binary.LittleEndian.Uint16(pcmData[i*4:i*4+2]))) * invInt16
			r := float32(int16(binary.LittleEndian.Uint16(pcmData[i*4+2:i*4+4]))) * invInt16
			srcStereo[i*2] = l
			srcStereo[i*2+1] = r
		}
	}

	if sampleRate == soundSampleRate {
		return srcStereo, nil
	}

	// Linear resample to 48000 Hz stereo.
	ratio := float64(sampleRate) / float64(soundSampleRate)
	outFrames := int(math.Round(float64(srcFrames) / ratio))
	if outFrames <= 0 {
		return nil, nil
	}
	out := make([]float32, outFrames*2)
	for i := 0; i < outFrames; i++ {
		srcPos := float64(i) * ratio
		idx := int(srcPos)
		frac := float32(srcPos - float64(idx))
		if idx >= srcFrames-1 {
			out[i*2] = srcStereo[(srcFrames-1)*2]
			out[i*2+1] = srcStereo[(srcFrames-1)*2+1]
			continue
		}
		l0, r0 := srcStereo[idx*2], srcStereo[idx*2+1]
		l1, r1 := srcStereo[(idx+1)*2], srcStereo[(idx+1)*2+1]
		out[i*2] = l0 + (l1-l0)*frac
		out[i*2+1] = r0 + (r1-r0)*frac
	}
	return out, nil
}
