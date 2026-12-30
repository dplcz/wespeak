//go:build !android && !ios

package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"ts3client/client"
	"ts3client/internal/packet"
	"ts3client/internal/screenshare"
	"ts3client/internal/vlan"
	"ts3client/protocol"
	"ts3client/transport"
	vproto "ts3client/voice/protocol"
)

// WhisperCoexistReport summarizes sustained WVS1 video + bidirectional speech coexistence.
// Intentionally excludes server address, passwords, and raw public IPs.
type WhisperCoexistReport struct {
	DurationSec       float64  `json:"durationSec"`
	TargetBitrateBps  int      `json:"targetBitrateBps"`
	TargetFPS         int      `json:"targetFps"`
	Viewers           int      `json:"viewers"`
	ChunkSize         int      `json:"chunkSize"`
	VideoFramesSent   uint64   `json:"videoFramesSent"`
	VideoPktsSent     uint64   `json:"videoPktsSent"`
	VideoBytesSent    uint64   `json:"videoBytesSent"`
	VideoSendErrors   uint64   `json:"videoSendErrors"`
	FirstSendError    string   `json:"firstSendError,omitempty"`
	VideoFlood524     uint64   `json:"videoFlood524"`
	VideoPPS          float64  `json:"videoPps"`
	VideoGoodputBps   int      `json:"videoGoodputBps"`
	VideoPktsRecvMin  uint64   `json:"videoPktsRecvMin"`
	VideoPktsRecvMax  uint64   `json:"videoPktsRecvMax"`
	VideoDecryptErrs  uint64   `json:"videoDecryptErrs"`
	VideoReplayDrops  uint64   `json:"videoReplayDrops"`
	VideoLossPctWorst float64  `json:"videoLossPctWorst"`
	VoiceFramesTXToRX uint64   `json:"voiceFramesTxToRx"`
	VoiceFramesRXToTX uint64   `json:"voiceFramesRxToTx"`
	VoiceErrors       uint64   `json:"voiceErrors"`
	PingRTTBeforeMs   float64  `json:"pingRttBeforeMs"`
	PingRTTAfterMs    float64  `json:"pingRttAfterMs"`
	Notes             []string `json:"notes,omitempty"`
}

func runWhisperCoexistCmd(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("whisper-coexist", flag.ContinueOnError)
	fs.SetOutput(stderr)

	envFile := fs.String("env", "", "Optional local env file (e.g. .env.local) supplying TS3_TEST_* defaults (never printed)")
	addr := fs.String("addr", "", "Self-hosted TS3 test server address (host:port)")
	password := fs.String("password", "", "Server password (optional)")
	channel := fs.String("channel", "", "Target _vlan channel name/path")
	channelPass := fs.String("channel-password", "", "Target channel password (optional)")
	nickPrefix := fs.String("nick-prefix", "WeSpeakScr", "Nickname prefix for ephemeral test clients")
	secLevel := fs.Int("security-level", 8, "Minimum Hashcash security level")
	allowCustomRoot := fs.Bool("allow-custom-license-root", false, "Allow custom/test license root key (self-hosted only)")
	dur := fs.Duration("duration", 5*time.Minute, "Sustained coexistence test duration")
	bitrate := fs.Int("bitrate", 750_000, "Target WVS1 video bitrate in bps")
	fps := fs.Int("fps", 15, "Target synthetic video frame rate")
	viewers := fs.Int("viewers", 1, "Number of simultaneous viewer clients (1..3)")
	withVoice := fs.Bool("voice", true, "Simultaneously send bidirectional synthetic 20ms Opus speech")
	jsonOut := fs.String("json", "", "Write JSON report to path, or '-' for stdout")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if *viewers < 1 || *viewers > 3 {
		return fmt.Errorf("-viewers must be in [1, 3], got %d", *viewers)
	}
	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	envVals, err := vlan.MergeLiveEnv(*envFile)
	if err != nil {
		return fmt.Errorf("load env: %w", err)
	}
	pick := func(flagVal, flagName, envKey string) string {
		if visited[flagName] || flagVal != "" {
			return flagVal
		}
		return envVals[envKey]
	}

	resolvedAddr := pick(*addr, "addr", "TS3_TEST_ADDR")
	if resolvedAddr == "" {
		return errors.New("server address is required (-addr, -env, or TS3_TEST_ADDR)")
	}
	ch := pick(*channel, "channel", "TS3_TEST_ENCRYPTED_CHANNEL")
	if ch == "" && !visited["channel"] {
		ch = envVals["TS3_TEST_CHANNEL"]
	}

	rep, err := runWhisperCoexist(ctx, whisperCoexistOpts{
		addr:                   resolvedAddr,
		serverPassword:         pick(*password, "password", "TS3_TEST_PASSWORD"),
		channel:                ch,
		channelPassword:        pick(*channelPass, "channel-password", "TS3_TEST_CHANNEL_PASSWORD"),
		nickPrefix:             *nickPrefix,
		secLevel:               *secLevel,
		allowCustomLicenseRoot: *allowCustomRoot,
		duration:               *dur,
		bitrateBps:             *bitrate,
		fps:                    *fps,
		viewers:                *viewers,
		withVoice:              *withVoice,
	})
	if rep != nil {
		if *jsonOut == "-" {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(rep)
		}
		if *jsonOut != "" {
			if data, mErr := json.MarshalIndent(rep, "", "  "); mErr == nil {
				_ = os.WriteFile(*jsonOut, data, 0o600)
			}
		}
		fmt.Fprintln(stdout, "=== FEAT-030 Phase 0 Whisper Coexistence Report ===")
		fmt.Fprintf(stdout, "  dur=%.1fs viewers=%d target=%dbps @%dfps chunk=%dB\n",
			rep.DurationSec, rep.Viewers, rep.TargetBitrateBps, rep.TargetFPS, rep.ChunkSize)
		fmt.Fprintf(stdout, "  videoTX: frames=%d pkts=%d bytes=%d pps=%.1f goodput=%dbps errs=%d f524=%d\n",
			rep.VideoFramesSent, rep.VideoPktsSent, rep.VideoBytesSent, rep.VideoPPS, rep.VideoGoodputBps, rep.VideoSendErrors, rep.VideoFlood524)
		fmt.Fprintf(stdout, "  videoRX: min=%d max=%d worstLoss=%.2f%% decryptErrs=%d replayDrops=%d\n",
			rep.VideoPktsRecvMin, rep.VideoPktsRecvMax, rep.VideoLossPctWorst, rep.VideoDecryptErrs, rep.VideoReplayDrops)
		fmt.Fprintf(stdout, "  voice:   txFrames=%d rxFrames=%d errs=%d\n",
			rep.VoiceFramesTXToRX, rep.VoiceFramesRXToTX, rep.VoiceErrors)
		fmt.Fprintf(stdout, "  pingRTT: before=%.1fms after=%.1fms\n",
			rep.PingRTTBeforeMs, rep.PingRTTAfterMs)
		for _, n := range rep.Notes {
			fmt.Fprintf(stdout, "  note: %s\n", n)
		}
	}
	return err
}

type whisperCoexistOpts struct {
	addr                   string
	serverPassword         string
	channel                string
	channelPassword        string
	nickPrefix             string
	secLevel               int
	allowCustomLicenseRoot bool
	duration               time.Duration
	bitrateBps             int
	fps                    int
	viewers                int
	withVoice              bool
}

func runWhisperCoexist(ctx context.Context, opts whisperCoexistOpts) (*WhisperCoexistReport, error) {
	ctx, cancel := context.WithTimeout(ctx, opts.duration+45*time.Second)
	defer cancel()

	makeClient := func(nick string) (*client.Client, error) {
		return client.New(client.Config{
			Address:                opts.addr,
			Nickname:               nick,
			ServerPassword:         opts.serverPassword,
			DefaultChannel:         opts.channel,
			ChannelPassword:        opts.channelPassword,
			MinSecurityLevel:       opts.secLevel,
			AllowCustomLicenseRoot: opts.allowCustomLicenseRoot,
			ConnectTimeout:         15 * time.Second,
			Logger:                 log.New(io.Discard, "", 0),
			AutoSubscribeAll:       client.Bool(true),
			Reconnect:              client.ReconnectConfig{Enabled: client.Bool(false)},
			Voice: client.VoiceConfig{
				Enabled:         true,
				DisableCapture:  true,
				DisablePlayback: true,
			},
		})
	}

	tx, err := makeClient(opts.nickPrefix + "_TX")
	if err != nil {
		return nil, err
	}
	if err := tx.Connect(ctx); err != nil {
		return nil, fmt.Errorf("TX connect failed: %w", err)
	}
	defer tx.Disconnect("ts3screen-probe done")

	rxs := make([]*client.Client, opts.viewers)
	rxIDs := make([]protocol.ClientId, opts.viewers)
	for i := 0; i < opts.viewers; i++ {
		c, err := makeClient(fmt.Sprintf("%s_RX%d", opts.nickPrefix, i+1))
		if err != nil {
			return nil, err
		}
		if err := c.Connect(ctx); err != nil {
			return nil, fmt.Errorf("RX%d connect failed: %w", i+1, err)
		}
		defer c.Disconnect("ts3screen-probe done")
		rxs[i] = c
	}

	if opts.channel != "" {
		if _, err := tx.JoinChannelByName(ctx, opts.channel, opts.channelPassword); err == nil {
			for _, rx := range rxs {
				_, _ = rx.JoinChannelByName(ctx, opts.channel, opts.channelPassword)
			}
		}
	}

	// FEAT-031 hw-probe proved client_*_hardware=0 causes ts3server to drop VoiceWhisper.
	_ = tx.SetAudioHardware(ctx, true, true)
	for i, rx := range rxs {
		_ = rx.SetAudioHardware(ctx, true, true)
		rxIDs[i] = rx.OwnClientID()
	}

	// Wait briefly for Book mirror visibility.
	visDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(visDeadline) {
		allOK := true
		for _, rx := range rxs {
			if _, ok := rx.Book().Client(tx.OwnClientID()); !ok {
				allOK = false
			}
		}
		if allOK {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	seed := make([]byte, 32)
	_, _ = rand.Read(seed)
	wvsCodec, err := screenshare.NewWVS1ProbeCodec(seed, 1)
	if err != nil {
		return nil, err
	}
	var streamIDBytes [4]byte
	_, _ = rand.Read(streamIDBytes[:])
	streamID := binary.BigEndian.Uint32(streamIDBytes[:])
	if streamID == 0 {
		streamID = 1
	}

	chEncrypted := false
	chCodec := protocol.CodecOpusVoice
	if me, ok := tx.Book().OwnClient(); ok {
		if ch, ok := tx.Book().Channel(me.Channel); ok {
			chCodec = ch.Codec
			chEncrypted, _ = tx.Book().IsChannelVoiceEncrypted(ch.Id)
		}
	}
	if chCodec != protocol.CodecOpusVoice && chCodec != protocol.CodecOpusMusic {
		chCodec = protocol.CodecOpusVoice
	}

	// Per-viewer WVS1 receiver with 256-bit replay window and AEAD verification.
	type rxStat struct {
		mu          sync.Mutex
		rw          screenshare.ReplayWindow256
		pkts        uint64
		decryptErrs uint64
		replayDrops uint64
	}
	rxStats := make([]*rxStat, len(rxs))
	txID := tx.OwnClientID()
	for i, rx := range rxs {
		st := &rxStat{}
		rxStats[i] = st
		rx.SetRawWhisperHandler(func(pkt transport.IncomingVoicePacket) bool {
			if len(pkt.Payload) < vproto.S2CVoiceHeaderSize {
				return false
			}
			fromID := protocol.ClientId(binary.BigEndian.Uint16(pkt.Payload[2:4]))
			data := pkt.Payload[vproto.S2CVoiceHeaderSize:]
			if len(data) < screenshare.WVS1MinFrameSize || data[0] != 'W' || data[1] != 'V' || data[2] != 'S' || data[3] != '1' {
				return false
			}
			if fromID != txID {
				return true
			}
			st.mu.Lock()
			_, _, oErr := wvsCodec.Open(data, &st.rw)
			if oErr == nil {
				st.pkts++
			} else if errors.Is(oErr, screenshare.ErrReplay) {
				st.replayDrops++
			} else {
				st.decryptErrs++
			}
			st.mu.Unlock()
			return true
		})
		defer rx.SetRawWhisperHandler(nil)
	}

	pingBefore := float64(tx.PingRTT()) / float64(time.Millisecond)
	maxWVS1Wire := packet.MaxC2SPayload - (vproto.C2SWhisperDirectBaseHeaderSize + 2*len(rxIDs))
	chunkSize := maxWVS1Wire - screenshare.WVS1MinFrameSize
	if chunkSize < 64 {
		return nil, fmt.Errorf("chunkSize too small: %d", chunkSize)
	}

	var videoFrames, videoPkts, videoBytes, videoErrs, videoF524 atomic.Uint64
	var voiceTX, voiceRX, voiceErrs atomic.Uint64

	var firstSendErr atomic.Value
	firstSendErr.Store("")
	runCtx, stopRun := context.WithTimeout(ctx, opts.duration)
	defer stopRun()
	start := time.Now()

	var wg sync.WaitGroup
	// Optional bidirectional synthetic 20ms 48kHz mono Opus speech.
	if opts.withVoice {
		runVoice := func(c *client.Client, counter *atomic.Uint64) {
			defer wg.Done()
			pcm := make([]float32, 960) // 20ms @ 48kHz
			ticker := time.NewTicker(20 * time.Millisecond)
			defer ticker.Stop()
			phase := 0.0
			for {
				select {
				case <-runCtx.Done():
					_ = c.FlushVoiceTX()
					return
				case <-ticker.C:
					for i := range pcm {
						pcm[i] = float32(0.18 * math.Sin(phase))
						phase += 2 * math.Pi * 440.0 / 48000.0
					}
					if err := c.SendSyntheticVoiceFrame(pcm, 1); err != nil {
						voiceErrs.Add(1)
					} else {
						counter.Add(1)
					}
				}
			}
		}
		wg.Add(2)
		go runVoice(tx, &voiceTX)
		go runVoice(rxs[0], &voiceRX)
	}

	// Video sender loop with Pacer spread over min(frameInterval*3/4, 40ms).
	vseq := vproto.NewVoiceSequence(1)
	frameInterval := time.Second / time.Duration(max(opts.fps, 1))
	avgFrameBytes := opts.bitrateBps / (8 * max(opts.fps, 1))
	idrBytes := min(avgFrameBytes*3, 40*1024)
	if idrBytes < chunkSize {
		idrBytes = chunkSize
	}
	pBytes := max(avgFrameBytes, chunkSize)
	if pBytes*opts.fps > opts.bitrateBps/8 {
		pBytes = max((opts.bitrateBps/8)/max(opts.fps, 1), chunkSize)
	}
	gop := max(opts.fps*4, 15)
	dummy := make([]byte, max(idrBytes, pBytes))
	for i := range dummy {
		dummy[i] = byte(i * 31)
	}

	var wvsSeq uint32 = 1
	var frameSeq uint32 = 1
	var sealBuf []byte
	var wireBuf [packet.MaxC2SPayload]byte
	frameTicker := time.NewTicker(frameInterval)
	defer frameTicker.Stop()

sendLoop:
	for {
		select {
		case <-runCtx.Done():
			break sendLoop
		case <-frameTicker.C:
		}
		isKey := (frameSeq-1)%uint32(gop) == 0
		fLen := pBytes
		if isKey {
			fLen = idrBytes
		}
		fragCnt := (fLen + chunkSize - 1) / chunkSize
		if fragCnt > screenshare.WVS1MaxFragCount {
			fragCnt = screenshare.WVS1MaxFragCount
		}
		tick, batch := screenshare.ComputeFramePace(frameInterval, fragCnt)
		tsMs := uint32(time.Since(start).Milliseconds())

		for fi := 0; fi < fragCnt; fi++ {
			off := fi * chunkSize
			end := min(off+chunkSize, fLen)
			sealed, err := wvsCodec.Seal(sealBuf, screenshare.WVS1Header{
				StreamID:     streamID,
				Seq:          wvsSeq,
				FrameSeq:     frameSeq,
				TimestampMs:  tsMs,
				FragIdx:      uint8(fi),
				FragCnt:      uint8(fragCnt),
				IsKeyFrame:   isKey,
				HasParamSets: isKey,
			}, dummy[off:end])
			wvsSeq++
			if err != nil {
				videoErrs.Add(1)
				firstSendErr.CompareAndSwap("", err.Error())
				continue
			}
			sealBuf = sealed
			n, np, err := (vproto.C2SWhisperPacket{
				VoiceID: vseq.Next(),
				Codec:   chCodec,
				Target: vproto.WhisperTarget{
					GroupMode: false,
					ClientIDs: rxIDs,
				},
				Data: sealed,
			}).EncodeInto(wireBuf[:])
			if err != nil {
				videoErrs.Add(1)
				firstSendErr.CompareAndSwap("", err.Error())
				continue
			}
			if _, err := tx.SendRawWhisper(wireBuf[:n], np, chEncrypted); err != nil {
				videoErrs.Add(1)
				firstSendErr.CompareAndSwap("", err.Error())
				var tsErr *protocol.TS3Error
				if errors.As(err, &tsErr) && tsErr.Code == protocol.ErrClientIsFlooding {
					videoF524.Add(1)
				}
			} else {
				videoPkts.Add(1)
				videoBytes.Add(uint64(end - off))
			}
			if tick > 0 && batch > 0 && (fi+1)%batch == 0 && fi+1 < fragCnt {
				select {
				case <-runCtx.Done():
					break sendLoop
				case <-time.After(tick):
				}
			}
		}
		videoFrames.Add(1)
		frameSeq++
	}

	wg.Wait()
	time.Sleep(300 * time.Millisecond) // allow trailing UDP packets to arrive
	elapsed := time.Since(start)
	pingAfter := float64(tx.PingRTT()) / float64(time.Millisecond)

	txPkts := videoPkts.Load()
	var recvMin, recvMax uint64 = math.MaxUint64, 0
	var decErrTotal, repDropTotal uint64
	for _, st := range rxStats {
		st.mu.Lock()
		p := st.pkts
		decErrTotal += st.decryptErrs
		repDropTotal += st.replayDrops
		st.mu.Unlock()
		if p < recvMin {
			recvMin = p
		}
		if p > recvMax {
			recvMax = p
		}
	}
	if recvMin == math.MaxUint64 {
		recvMin = 0
	}
	worstLoss := 0.0
	if txPkts > 0 {
		worstLoss = float64(txPkts-min(txPkts, recvMin)) * 100.0 / float64(txPkts)
	}

	var fse string
	if v, ok := firstSendErr.Load().(string); ok {
		fse = v
	}
	rep := &WhisperCoexistReport{
		DurationSec:       elapsed.Seconds(),
		TargetBitrateBps:  opts.bitrateBps,
		TargetFPS:         opts.fps,
		Viewers:           opts.viewers,
		ChunkSize:         chunkSize,
		VideoFramesSent:   videoFrames.Load(),
		VideoPktsSent:     txPkts,
		VideoBytesSent:    videoBytes.Load(),
		VideoSendErrors:   videoErrs.Load(),
		FirstSendError:    fse,
		VideoFlood524:     videoF524.Load(),
		VideoPPS:          float64(txPkts) / max(elapsed.Seconds(), 0.001),
		VideoGoodputBps:   int(float64(videoBytes.Load()*8) / max(elapsed.Seconds(), 0.001)),
		VideoPktsRecvMin:  recvMin,
		VideoPktsRecvMax:  recvMax,
		VideoDecryptErrs:  decErrTotal,
		VideoReplayDrops:  repDropTotal,
		VideoLossPctWorst: worstLoss,
		VoiceFramesTXToRX: voiceTX.Load(),
		VoiceFramesRXToTX: voiceRX.Load(),
		VoiceErrors:       voiceErrs.Load(),
		PingRTTBeforeMs:   pingBefore,
		PingRTTAfterMs:    pingAfter,
	}
	rep.Notes = append(rep.Notes, "client_*_hardware=1 held active (FEAT-031 hw-probe already proved hardware=0 drops VoiceWhisper).")
	return rep, nil
}
