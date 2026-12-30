//go:build !android && !ios

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ts3client/client"
	"ts3client/internal/packet"
	"ts3client/internal/screenshare"
	"ts3client/internal/ts3mock"
	"ts3client/protocol"
	vproto "ts3client/voice/protocol"
)

func TestWhisperCoexistSingleSessionMock(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	codec, err := screenshare.NewWVS1ProbeCodec([]byte("mock-wvs1-seed"), 1)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var rw screenshare.ReplayWindow256
	var rxPkts, decryptErrs, replayDrops, oversizeErrs uint64
	var rxBytes uint64
	var rxVoice atomic.Uint64

	srv.SetVoiceWhisperHandler(func(_ uint16, _ uint8, _ bool, payload []byte) {
		if len(payload)+packet.C2SHeaderSize > 500 {
			mu.Lock()
			oversizeErrs++
			mu.Unlock()
			return
		}
		pkt, err := vproto.DecodeC2SWhisper(payload, false)
		if err != nil {
			mu.Lock()
			decryptErrs++
			mu.Unlock()
			return
		}
		if len(pkt.Data) < screenshare.WVS1MinFrameSize {
			return
		}
		mu.Lock()
		_, chunk, oErr := codec.Open(pkt.Data, &rw)
		if oErr == nil {
			rxPkts++
			rxBytes += uint64(len(chunk))
		} else if oErr == screenshare.ErrReplay {
			replayDrops++
		} else {
			decryptErrs++
		}
		mu.Unlock()
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	c, err := client.New(client.Config{
		Address:                srv.Addr(),
		Nickname:               "MockScrTX",
		AllowCustomLicenseRoot: true,
		AutoSubscribeAll:       client.Bool(true),
		Reconnect:              client.ReconnectConfig{Enabled: client.Bool(false)},
		Voice: client.VoiceConfig{
			Enabled:         true,
			DisableCapture:  true,
			DisablePlayback: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer c.Disconnect("done")

	// Send 1 second of 750 kbps paced WVS1 frames concurrently with 20ms synthetic Opus speech.
	const (
		fps        = 15
		bitrateBps = 750_000
		chunkSize  = 436 // M=3 worst-case standard Whisper budget
	)
	frameInterval := time.Second / fps
	pBytes := bitrateBps / (8 * fps)
	dummy := make([]byte, pBytes)
	vseq := vproto.NewVoiceSequence(1)
	var wireBuf [packet.MaxC2SPayload]byte
	var sealBuf []byte

	var wg sync.WaitGroup
	stopVoice := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		pcm := make([]float32, 960)
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		phase := 0.0
		for {
			select {
			case <-stopVoice:
				_ = c.FlushVoiceTX()
				return
			case <-ticker.C:
				for i := range pcm {
					pcm[i] = float32(0.15 * math.Sin(phase))
					phase += 2 * math.Pi * 440.0 / 48000.0
				}
				if err := c.SendSyntheticVoiceFrame(pcm, 1); err == nil {
					rxVoice.Add(1)
				}
			}
		}
	}()

	var wvsSeq uint32 = 1
	var txPkts uint64
	start := time.Now()
	for frameSeq := uint32(1); frameSeq <= 15; frameSeq++ {
		fragCnt := (pBytes + chunkSize - 1) / chunkSize
		tick, batch := screenshare.ComputeFramePace(frameInterval, fragCnt)
		for fi := 0; fi < fragCnt; fi++ {
			off := fi * chunkSize
			end := min(off+chunkSize, pBytes)
			sealed, err := codec.Seal(sealBuf, screenshare.WVS1Header{
				StreamID:    1,
				Seq:         wvsSeq,
				FrameSeq:    frameSeq,
				TimestampMs: uint32(time.Since(start).Milliseconds()),
				FragIdx:     uint8(fi),
				FragCnt:     uint8(fragCnt),
				IsKeyFrame:  frameSeq == 1,
			}, dummy[off:end])
			if err != nil {
				t.Fatalf("seal: %v", err)
			}
			sealBuf = sealed
			wvsSeq++
			n, np, err := (vproto.C2SWhisperPacket{
				VoiceID: vseq.Next(),
				Codec:   protocol.CodecOpusVoice,
				Target:  vproto.WhisperTarget{GroupMode: false, ClientIDs: []protocol.ClientId{21, 22, 23}},
				Data:    sealed,
			}).EncodeInto(wireBuf[:])
			if err != nil {
				t.Fatalf("encode whisper: %v", err)
			}
			if _, err := c.SendRawWhisper(wireBuf[:n], np, false); err != nil {
				t.Fatalf("SendRawWhisper: %v", err)
			}
			txPkts++
			if tick > 0 && batch > 0 && (fi+1)%batch == 0 && fi+1 < fragCnt {
				time.Sleep(tick)
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	close(stopVoice)
	wg.Wait()
	time.Sleep(150 * time.Millisecond)

	mu.Lock()
	gotPkts, gotBytes, gotDecErr, gotRep, gotOver := rxPkts, rxBytes, decryptErrs, replayDrops, oversizeErrs
	mu.Unlock()
	t.Logf("single-session ts3mock: txPkts=%d rxPkts=%d rxBytes=%d decErr=%d replay=%d oversize=%d voiceSent=%d",
		txPkts, gotPkts, gotBytes, gotDecErr, gotRep, gotOver, rxVoice.Load())
	if gotPkts == 0 || gotPkts != txPkts {
		t.Fatalf("expected all %d WVS1 packets verified on mock server, got %d", txPkts, gotPkts)
	}
	if gotDecErr != 0 || gotRep != 0 || gotOver != 0 {
		t.Fatalf("unexpected errors: dec=%d replay=%d oversize=%d", gotDecErr, gotRep, gotOver)
	}
	if rxVoice.Load() == 0 {
		t.Fatal("expected synthetic voice frames sent concurrently")
	}
	// Quick sanity check on binary.BigEndian import usage (unused check).
	_ = binary.BigEndian.Uint16
}

func TestCLIHelpAndValidation(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"help"}, &stdout, &stderr); err != nil {
		t.Fatalf("help: %v", err)
	}
	for _, want := range []string{"capture", "codec", "yuv-render", "whisper-coexist", "all"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("help missing subcommand %q", want)
		}
	}
	if err := run(context.Background(), []string{"whisper-coexist"}, &stdout, &stderr); err == nil {
		t.Fatal("expected missing addr error for whisper-coexist")
	}
	if err := run(context.Background(), []string{"whisper-coexist", "-viewers=5", "-addr=127.0.0.1:9987"}, &stdout, &stderr); err == nil {
		t.Fatal("expected viewers range error")
	}
}
