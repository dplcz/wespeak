package harmonyvoice

import (
	"context"
	"encoding/binary"
	"errors"
	"testing"
	"time"

	"ts3client/voice/audio"
)

type fakeDevice struct {
	onFrame func([]byte) (bool, error)
	closes  int
}

func (d *fakeDevice) frame(data []byte) (bool, error) { return d.onFrame(data) }
func (*fakeDevice) glitches() uint64                  { return 3 }
func (d *fakeDevice) close() error                    { d.closes++; return nil }

func TestListenOnly(t *testing.T) {
	var writes int
	d := &fakeDevice{onFrame: func(buf []byte) (bool, error) {
		if len(buf) != 3840 {
			t.Fatalf("native stereo bytes %d", len(buf))
		}
		left, right := binary.LittleEndian.Uint16(buf), binary.LittleEndian.Uint16(buf[2:])
		if left != 32767 || left != right {
			t.Fatalf("mono playback not expanded: %d %d", left, right)
		}
		writes++
		return true, nil
	}}
	m := &manager{openDevice: func(capture bool) (deviceIO, error) {
		if capture {
			t.Fatal("native microphone opened without user permission")
		}
		return d, nil
	}}
	defer m.Close()
	p, err := m.OpenPlayback(audio.StreamConfig{Channels: 1})
	if err != nil {
		t.Fatal(err)
	}
	if mic, err := m.OpenCapture(audio.StreamConfig{}); mic != nil || !errors.Is(err, audio.ErrMicrophonePermission) {
		t.Fatalf("capture permission: %v", err)
	}
	if err := p.WriteFrame(make([]float32, 1)); err == nil {
		t.Fatal("accepted short frame")
	}
	frame := make([]float32, p.FrameSize())
	frame[0] = 1
	if err := p.WriteFrame(frame); err != nil || writes != 1 {
		t.Fatalf("playback after denial: %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil || d.closes != 1 || p.Underflows() != 3 {
		t.Fatal("close should release once and preserve counters")
	}
	if !errors.Is(p.WriteFrame(frame), audio.ErrStreamClosed) {
		t.Fatal("wrote after close")
	}
	if _, err := m.OpenPlayback(audio.StreamConfig{}); !errors.Is(err, audio.ErrStreamClosed) {
		t.Fatal("opened on closed manager")
	}
}

func TestCaptureFrameAndLoss(t *testing.T) {
	calls := 0
	d := &fakeDevice{onFrame: func(buf []byte) (bool, error) {
		calls++
		if len(buf) != 1920 {
			t.Fatalf("native mono bytes %d", len(buf))
		}
		switch calls {
		case 1:
			return false, nil
		case 2:
			binary.LittleEndian.PutUint16(buf, 0xc000)
			binary.LittleEndian.PutUint16(buf[2:], 0x4000)
			return true, nil
		default:
			return false, audio.ErrDeviceInvalidated
		}
	}}
	m := &manager{allowMic: true, openDevice: func(capture bool) (deviceIO, error) {
		if !capture {
			t.Fatal("expected capture")
		}
		return d, nil
	}}
	defer m.Close()
	lost := make(chan error, 1)
	mic, err := m.OpenCapture(audio.StreamConfig{Channels: 2, OnDeviceLost: func(err error) { lost <- err }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	buf := make([]float32, 1920)
	if err := mic.ReadFrame(ctx, buf); err != nil {
		t.Fatal(err)
	}
	if buf[0] != -0.5 || buf[1] != -0.5 || buf[2] != 0.5 || buf[3] != 0.5 {
		t.Fatalf("bad PCM conversion %v", buf[:4])
	}
	if err := mic.ReadFrame(ctx, buf); !errors.Is(err, audio.ErrDeviceInvalidated) {
		t.Fatalf("device loss: %v", err)
	}
	select {
	case err := <-lost:
		if !errors.Is(err, audio.ErrDeviceInvalidated) {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("no device loss callback")
	}
}

func TestCaptureCancelAndConcurrentClose(t *testing.T) {
	waiting := make(chan struct{}, 1)
	m := &manager{allowMic: true, openDevice: func(bool) (deviceIO, error) {
		return &fakeDevice{onFrame: func([]byte) (bool, error) {
			select {
			case waiting <- struct{}{}:
			default:
			}
			return false, nil
		}}, nil
	}}
	defer m.Close()
	mic, err := m.OpenCapture(audio.StreamConfig{})
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]float32, 960)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := mic.ReadFrame(ctx, buf); !errors.Is(err, context.Canceled) {
		t.Fatalf("read after cancel: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- mic.ReadFrame(t.Context(), buf) }()
	select {
	case <-waiting:
	case <-time.After(time.Second):
		t.Fatal("microphone did not poll")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, audio.ErrStreamClosed) {
			t.Fatalf("read after close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("close did not wake reader")
	}
}
