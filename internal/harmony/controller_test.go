package harmony

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
	"ts3client/voice/audio"
)

type testDevices struct {
	*ts3mock.AudioDeviceManager
	closed          atomic.Int32
	beforePlayback  func()
	openCapture     func() (audio.CaptureStream, error)
	captureAttempts atomic.Int32
}

func (d *testDevices) OpenCapture(cfg audio.StreamConfig) (audio.CaptureStream, error) {
	d.captureAttempts.Add(1)
	if d.openCapture != nil {
		return d.openCapture()
	}
	return d.AudioDeviceManager.OpenCapture(cfg)
}

func (d *testDevices) OpenPlayback(cfg audio.StreamConfig) (audio.PlaybackStream, error) {
	if d.beforePlayback != nil {
		d.beforePlayback()
	}
	return d.AudioDeviceManager.OpenPlayback(cfg)
}

func (d *testDevices) Close() error {
	d.closed.Add(1)
	return d.AudioDeviceManager.Close()
}

func encode(req request) string {
	b, _ := json.Marshal(req)
	return string(b)
}

func decode(t *testing.T, raw string) response {
	t.Helper()
	var got response
	if err := json.Unmarshal([]byte(raw), &got); err != nil || got.OK != (got.Error == "") || got.Members == nil || got.Channels == nil {
		t.Fatalf("invalid native response %q: %v", raw, err)
	}
	return got
}

func call(t *testing.T, c *Controller, req request) response {
	t.Helper()
	return decode(t, c.Call(encode(req)))
}

func waitIdle(t *testing.T, c *Controller) {
	t.Helper()
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		c.mu.Lock()
		idle := c.current == nil
		c.mu.Unlock()
		if idle {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("session still active")
}

func uid(t *testing.T, c *Controller) string {
	t.Helper()
	c.mu.Lock()
	s := c.current
	c.mu.Unlock()
	if s == nil {
		t.Fatal("no session")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state, err := s.app.Connection.GetState(s.ctx, service.GetStateReq{})
	if err != nil || state.Identity == nil || state.Identity.UID == "" {
		t.Fatalf("no identity: %v", err)
	}
	return state.Identity.UID
}

func TestForegroundSession(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	var devices *testDevices
	var allowed bool
	c := New(func(mic bool) (audio.DeviceManager, error) {
		allowed = mic
		devices = &testDevices{AudioDeviceManager: ts3mock.NewAudioDeviceManager()}
		return devices, nil
	})
	defer func() {
		c.Call(`{"op":"stop"}`)
		waitIdle(t, c)
	}()
	connect := request{Op: "connect", ConfigDir: t.TempDir(), Address: srv.Addr(), Nickname: "WeSpeak"}
	listen := call(t, c, connect)
	if !listen.OK || !listen.Connected || listen.SessionID == "" || allowed || listen.Microphone || !listen.InputMuted || !listen.Output {
		t.Fatalf("listen-only: %+v", listen)
	}
	identity := uid(t, c)
	unmute := false
	if got := call(t, c, request{Op: "mute", SessionID: listen.SessionID, Muted: &unmute}); got.OK || !got.Connected || !got.InputMuted {
		t.Fatalf("unmuted without permission: %+v", got)
	}
	if in, out := devices.OpenCounts(); in != 0 || out == 0 {
		t.Fatalf("listen-only opened %d input, %d output", in, out)
	}
	disconnect := request{Op: "disconnect", SessionID: listen.SessionID}
	if got := call(t, c, disconnect); !got.OK || got.Connected || devices.closed.Load() != 1 {
		t.Fatalf("disconnect: %+v", got)
	}
	connect.Microphone = true
	live := call(t, c, connect)
	if !live.OK || !live.Connected || live.SessionID == listen.SessionID || !allowed || !live.Microphone || !live.Output ||
		live.Server == "" || live.ChannelName != "Lobby" || len(live.Members) == 0 || !live.Members[0].Self {
		t.Fatalf("duplex: %+v", live)
	}
	if identity != uid(t, c) {
		t.Fatal("identity changed on reconnect")
	}
	if in, out := devices.OpenCounts(); in == 0 || out == 0 {
		t.Fatalf("duplex opened %d input, %d output", in, out)
	}
	for deadline := time.Now().Add(2 * time.Second); srv.VoiceRxCount() == 0; {
		if time.Now().After(deadline) {
			t.Fatal("no voice frames from authorized mock microphone")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := call(t, c, disconnect); got.OK || devices.closed.Load() != 0 {
		t.Fatal("stale disconnect affected new session")
	}
	if len(live.Channels) < 4 || live.Channels[2].ID != "3" || !live.Channels[2].Locked {
		t.Fatalf("channel list: %+v", live.Channels)
	}
	join := request{Op: "join", SessionID: live.SessionID, ChannelID: "3", Password: "wrong-password"}
	if got := call(t, c, join); got.OK || !got.Connected || got.ChannelID != "1" || strings.Contains(got.Error, join.Password) {
		t.Fatalf("wrong password: %+v", got)
	}
	join.Password = "secret"
	if got := call(t, c, join); !got.OK || got.ChannelID != "3" || got.ChannelName != "Locked" || len(got.Members) == 0 {
		t.Fatalf("join: %+v", got)
	}
	for _, muted := range []bool{true, false} {
		got := call(t, c, request{Op: "mute", SessionID: live.SessionID, Muted: &muted})
		if !got.OK || got.InputMuted != muted || len(got.Members) == 0 || got.Members[0].Muted != muted {
			t.Fatalf("mute: %+v", got)
		}
	}
	if got := call(t, c, request{Op: "state", SessionID: live.SessionID}); !got.OK || got.ChannelID != "3" || got.InputMuted {
		t.Fatalf("state: %+v", got)
	}
	srv.SimulateServerShutdown()
	waitIdle(t, c)
	if devices.closed.Load() != 1 || srv.Sessions() != 2 {
		t.Fatal("server disconnect did not close exactly once")
	}
}

func TestStopWhilePolling(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	devices := &testDevices{AudioDeviceManager: ts3mock.NewAudioDeviceManager()}
	c := New(func(bool) (audio.DeviceManager, error) { return devices, nil })
	stale := c.Epoch()
	c.Call(`{"op":"stop"}`)
	live := call(t, c, request{Op: "connect", ConfigDir: t.TempDir(), Address: srv.Addr(), Nickname: "WeSpeak", Microphone: true})
	if !live.OK {
		t.Fatalf("connect: %+v", live)
	}
	poll := encode(request{Op: "state", SessionID: live.SessionID})
	epoch := c.Epoch()
	if decode(t, c.CallAt(`{"op":"stop"}`, stale)).OK || c.Epoch() != epoch || !decode(t, c.CallAt(poll, epoch)).Connected {
		t.Fatal("stale stop affected a replacement session")
	}
	result := make(chan string, 4)
	for range cap(result) {
		go func() { result <- c.CallAt(poll, epoch) }()
	}
	c.Call(`{"op":"stop"}`)
	c.Call(`{"op":"stop"}`)
	for range cap(result) {
		decode(t, <-result) // A poll may finish before either stop.
	}
	waitIdle(t, c)
	if got := decode(t, c.CallAt(poll, epoch)); got.OK || got.Connected || devices.closed.Load() != 1 {
		t.Fatalf("stale poll: %+v, closes: %d", got, devices.closed.Load())
	}
}

func TestCapturePermissionRevokedDuringConnect(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	devices := &testDevices{
		AudioDeviceManager: ts3mock.NewAudioDeviceManager(),
		openCapture:        func() (audio.CaptureStream, error) { return nil, audio.ErrMicrophonePermission },
	}
	c := New(func(bool) (audio.DeviceManager, error) { return devices, nil })
	defer func() {
		c.Call(`{"op":"stop"}`)
		waitIdle(t, c)
	}()
	live := call(t, c, request{Op: "connect", ConfigDir: t.TempDir(), Address: srv.Addr(), Nickname: "WeSpeak", Microphone: true})
	if !live.OK || !live.Connected || !live.Output || !live.InputMuted || live.Microphone || devices.captureAttempts.Load() != 1 {
		t.Fatalf("permission failure should preserve playback: %+v", live)
	}
	unmute := false
	if got := call(t, c, request{Op: "mute", SessionID: live.SessionID, Muted: &unmute}); got.OK || !got.Connected || !got.InputMuted {
		t.Fatalf("unmuted without hardware: %+v", got)
	}
}

// Simulate a hardware callback completing successfully while the mic closes.
type pendingCapture struct {
	audio.CaptureStream
	onRead context.CancelFunc
	closed chan struct{}
	closes atomic.Int32
}

func (p *pendingCapture) ReadFrame(ctx context.Context, dst []float32) error {
	p.onRead()
	select {
	case <-p.closed:
		dst[0] = 1
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *pendingCapture) Close() error {
	if p.closes.Add(1) == 1 {
		close(p.closed)
	}
	return nil
}

func TestStopDuringCaptureOpen(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	mic := &pendingCapture{closed: make(chan struct{})}
	devices := &testDevices{openCapture: func() (audio.CaptureStream, error) {
		cancel()
		return mic, nil
	}}
	d := &foregroundDevices{ctx: ctx, DeviceManager: devices}
	stream, err := d.OpenCapture(audio.StreamConfig{})
	if err != context.Canceled || stream != nil || mic.closes.Load() != 1 {
		t.Fatalf("canceled open: stream=%v, err=%v, closes=%d", stream, err, mic.closes.Load())
	}
}

func TestStopDiscardsInFlightCapture(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	mic := &pendingCapture{onRead: cancel, closed: make(chan struct{})}
	devices := &testDevices{openCapture: func() (audio.CaptureStream, error) { return mic, nil }}
	d := &foregroundDevices{ctx: ctx, DeviceManager: devices}
	stream, err := d.OpenCapture(audio.StreamConfig{})
	if err != nil {
		t.Fatal(err)
	}
	// The engine's capture context is independent of the session.
	readCtx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if err := stream.ReadFrame(readCtx, make([]float32, 1)); err != audio.ErrStreamClosed || mic.closes.Load() != 1 {
		t.Fatalf("late frame: err=%v, closes=%d", err, mic.closes.Load())
	}
	_ = stream.Close()
	if mic.closes.Load() != 1 {
		t.Fatal("service teardown closed the microphone again")
	}
}

func TestStopDuringPlaybackOpenSkipsMicrophone(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	entered, resume := make(chan struct{}), make(chan struct{})
	devices := &testDevices{
		AudioDeviceManager: ts3mock.NewAudioDeviceManager(),
		beforePlayback: func() {
			close(entered)
			<-resume
		},
	}
	c := New(func(bool) (audio.DeviceManager, error) { return devices, nil })
	req := encode(request{Op: "connect", ConfigDir: t.TempDir(), Address: srv.Addr(), Nickname: "WeSpeak", Microphone: true})
	result := make(chan string, 1)
	go func() { result <- c.Call(req) }()
	select {
	case <-entered:
	case <-time.After(4 * time.Second):
		close(resume)
		t.Fatal("playback did not open")
	}
	c.Call(`{"op":"stop"}`)
	close(resume)
	waitIdle(t, c)
	if got := decode(t, <-result); got.OK || got.Connected || devices.closed.Load() != 1 || devices.captureAttempts.Load() != 0 {
		t.Fatalf("canceled connect: %+v, closed=%d, mic attempts=%d", got, devices.closed.Load(), devices.captureAttempts.Load())
	}
}

func TestStopInvalidatesQueuedAndRunningConnect(t *testing.T) {
	devices := &testDevices{AudioDeviceManager: ts3mock.NewAudioDeviceManager()}
	entered, resume := make(chan struct{}), make(chan struct{})
	c := New(func(bool) (audio.DeviceManager, error) {
		close(entered)
		<-resume
		return devices, nil
	})
	connect := encode(request{Op: "connect", ConfigDir: t.TempDir(), Address: "127.0.0.1", Nickname: "WeSpeak", Microphone: true})
	epoch := c.Epoch()
	c.Call(`{"op":"stop"}`)
	if got := decode(t, c.CallAt(connect, epoch)); got.OK || got.Connected {
		t.Fatalf("stale queued connect: %+v", got)
	}
	out := make(chan string, 1)
	go func() { out <- c.Call(connect) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("factory never entered")
	}
	done := make(chan string, 1)
	go func() { done <- c.Call(`{"op":"stop"}`) }()
	select {
	case raw := <-done:
		close(resume)
		if !decode(t, raw).OK {
			t.Fatal("stop failed")
		}
	case <-time.After(time.Second):
		close(resume)
		t.Fatal("stop blocked on audio")
	}
	if got := decode(t, <-out); got.OK || got.Connected {
		t.Fatalf("resurrected session: %+v", got)
	}
	c.Call(`{"op":"stop"}`)
	waitIdle(t, c)
	if in, out := devices.OpenCounts(); in != 0 || out != 0 || devices.closed.Load() != 1 {
		t.Fatalf("canceled device leak: in=%d out=%d closed=%d", in, out, devices.closed.Load())
	}
}

func TestConnectErrorRedactedAndReleased(t *testing.T) {
	devices := &testDevices{AudioDeviceManager: ts3mock.NewAudioDeviceManager()}
	c := New(func(bool) (audio.DeviceManager, error) { return devices, nil })
	req := request{Op: "connect", ConfigDir: t.TempDir(), Address: "127.0.0.1:private-input", Nickname: "WeSpeak", Password: "private-password"}
	got := call(t, c, req)
	if got.OK || got.Connected || strings.Contains(got.Error, "private") || devices.closed.Load() != 1 {
		t.Fatalf("failed connect: %+v", got)
	}
	waitIdle(t, c)
	if decode(t, c.Call(`{"op":"connect"`)).OK {
		t.Fatal("accepted malformed request")
	}
}

func TestStopCancelsHandshake(t *testing.T) {
	// Receive but never answer the initial UDP packet.
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	devices := &testDevices{AudioDeviceManager: ts3mock.NewAudioDeviceManager()}
	c := New(func(bool) (audio.DeviceManager, error) { return devices, nil })
	connect := encode(request{Op: "connect", ConfigDir: t.TempDir(), Address: conn.LocalAddr().String(), Nickname: "WeSpeak", Microphone: true})
	out := make(chan string, 1)
	go func() { out <- c.Call(connect) }()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err = conn.ReadFrom(make([]byte, 4096)); err != nil {
		t.Fatal(err)
	}
	c.Call(`{"op":"stop"}`)
	waitIdle(t, c)
	if got := decode(t, <-out); got.OK || got.Connected || devices.closed.Load() != 1 {
		t.Fatalf("late connect: %+v", got)
	}
}

func TestChannelIdentifiersStayExact(t *testing.T) {
	var got response
	got.appendTree([]service.ChannelTreeNodeDTO{{Channel: service.ChannelDTO{ID: 1}, Children: []service.ChannelTreeNodeDTO{
		{Depth: 1, Channel: service.ChannelDTO{ID: 1<<53 + 1}, Clients: []service.ClientDTO{{ID: 2, IsTalking: true}, {ID: 1}}},
	}}}, 1, false)
	if got.ChannelID != "9007199254740993" || len(got.Channels) != 2 || got.Channels[1].Depth != 1 || got.Channels[1].Count != 2 ||
		len(got.Members) != 2 || !got.Members[0].Talking || !got.Members[1].Self {
		t.Fatalf("tree: %+v", got)
	}
}
