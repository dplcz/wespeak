package service

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
)

// TestEventBusMultiSubscriberThrottleAndVolatileShedding verifies:
// 1. AudioLevelEvent is strictly throttled to ~20Hz (50ms) even when capture produces frames at 200Hz.
// 2. Slow subscribers never block fast subscribers or the voice/network loop.
// 3. Under buffer saturation, volatile AudioLevelEvent is shed instead of evicting critical events.
func TestEventBusMultiSubscriberThrottleAndVolatileShedding(t *testing.T) {
	bus := newEventBus()
	defer bus.close()

	// Slow subscriber with tiny buffer (size 2).
	slowCh, slowUnsub := bus.subscribe(2)
	defer slowUnsub()
	// Fast subscriber with generous buffer.
	fastCh, fastUnsub := bus.subscribe(64)
	defer fastUnsub()

	// Push 2 critical events to fill slowCh completely.
	bus.publish(Event{Name: EventTextMessage, Payload: TextMessageEvent{Message: "crit-1"}})
	bus.publish(Event{Name: EventTextMessage, Payload: TextMessageEvent{Message: "crit-2"}})

	// Flood 50 volatile AudioLevel events: slowCh must shed them without evicting crit-1/crit-2!
	for i := 0; i < 50; i++ {
		bus.publish(Event{Name: EventAudioLevel, Payload: AudioLevelEvent{Level: AudioLevelDTO{RMSDB: -30}}})
	}

	ev1 := <-slowCh
	ev2 := <-slowCh
	if ev1.Name != EventTextMessage || ev2.Name != EventTextMessage {
		t.Fatalf("expected volatile audio events to be shed preserving critical messages, got %q and %q", ev1.Name, ev2.Name)
	}

	fastCount := 0
	for len(fastCh) > 0 {
		<-fastCh
		fastCount++
	}
	if fastCount != 52 {
		t.Fatalf("expected fast subscriber to receive all 52 events, got %d", fastCount)
	}

	// Verify end-to-end 20Hz audio level throttling on live App with fast 5ms mock capture frames.
	srv := ts3mock.Start(t)
	defer srv.Close()
	mockAudio := ts3mock.NewAudioDeviceManager()
	mockAudio.SetFrameInterval(5 * time.Millisecond) // 200Hz raw frames

	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          mockAudio,
		AudioLevelInterval:     50 * time.Millisecond,
		AllowCustomLicenseRoot: true, // 20Hz cap
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	evCh, unsub := app.Subscribe(256)
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := app.Connection.Connect(ctx, ConnectReq{
		Address:       srv.Addr(),
		Ephemeral:     true,
		AutoReconnect: boolPtr(false),
	}); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// Collect AudioLevelEvent over 350ms -> at 20Hz cap, should see >= 3 and <= 9 events (far below 70 raw frames).
	levelCount := 0
	drainFor(evCh, 350*time.Millisecond, func(ev Event) {
		if ev.Name == EventAudioLevel {
			levelCount++
		}
	})
	if levelCount < 2 || levelCount > 10 {
		t.Fatalf("expected throttled AudioLevelEvent count in [2, 10] over 350ms, got %d", levelCount)
	}
}

// TestAutoReconnectRebuildsBookVoiceAndMuteState exercises unexpected server shutdown,
// exponential-backoff automatic reconnect, complete Book & Voice state rebuild, and
// post-reconnect InputMuted/OutputMuted alignment with the new server session.
func TestAutoReconnectRebuildsBookVoiceAndMuteState(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	mockAudio := ts3mock.NewAudioDeviceManager()
	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          mockAudio,
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	evCh, unsub := app.Subscribe(256)
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if _, err := app.Connection.Connect(ctx, ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "ReconnectBot",
		Ephemeral:     true,
		AutoReconnect: boolPtr(true),
	}); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// Verify Session 1 contains temporary channel #99 ("Session1Only").
	tree1, err := app.Channel.GetTree(ctx, GetChannelTreeReq{})
	if err != nil {
		t.Fatal(err)
	}
	if !treeContainsChannel(tree1.Tree, 99) {
		t.Fatal("expected Session 1 to include temporary channel #99")
	}

	// Mute microphone BEFORE disconnect so we verify post-reconnect mute re-sync.
	if _, err := app.Voice.SetInputMuted(ctx, SetMuteReq{Muted: boolPtr(true)}); err != nil {
		t.Fatalf("SetInputMuted: %v", err)
	}

	// Trigger unexpected server restart disconnect.
	srv.SimulateServerShutdown()

	var sawDisc, sawReconnecting, sawReconnectedReady, sawReconnectedSnap bool
	waitForEvent(t, evCh, 10*time.Second, func(ev Event) bool {
		switch p := ev.Payload.(type) {
		case DisconnectedEvent:
			if !p.Voluntary && p.WillReconnect {
				sawDisc = true
			}
		case ReconnectingEvent:
			sawReconnecting = true
		case ReadyEvent:
			if p.Reconnected {
				sawReconnectedReady = true
			}
		case ChannelTreeSnapshotEvent:
			if sawReconnectedReady && !treeContainsChannel(p.Snapshot.Tree, 99) {
				sawReconnectedSnap = true
			}
		}
		return sawDisc && sawReconnecting && sawReconnectedReady && sawReconnectedSnap
	})

	// Verify Book was completely rebuilt for Session 2 (no stale channel #99, server name updated).
	info, err := app.Connection.GetServerInfo(ctx, GetServerInfoReq{})
	if err != nil || info.Server.Name != "Mock TS3 #2" {
		t.Fatalf("expected rebuilt Session 2 server info, got %+v err=%v", info, err)
	}
	tree2, err := app.Channel.GetTree(ctx, GetChannelTreeReq{})
	if err != nil || treeContainsChannel(tree2.Tree, 99) {
		t.Fatalf("expected stale channel #99 purged after reconnect, got tree=%+v err=%v", tree2.Tree, err)
	}

	// Verify local InputMuted=true was reconciled back to the new server session.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		inMuted, _ := srv.LastMuteFlags()
		if inMuted {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("expected post-reconnect InputMuted=true to be re-synchronized to server session #2")
}

// TestHighConcurrencyStressAndGoroutineLeakCheck hammers all 7 services concurrently while
// rapidly switching channels (OpusVoice 1ch <-> OpusMusic 2ch <-> Encrypted), toggling voice
// Start/Stop, invalidating capture/playback audio devices mid-stream, and churning subscribers.
// After App.Close(), it verifies no deadlocks, no panics, and no unbounded goroutine leaks.
func TestHighConcurrencyStressAndGoroutineLeakCheck(t *testing.T) {
	// Stabilize baseline goroutine count before running the stress workload.
	runtime.GC()
	time.Sleep(30 * time.Millisecond)
	baseGoroutines := runtime.NumGoroutine()

	srv := ts3mock.Start(t)
	defer srv.Close()

	mockAudio := ts3mock.NewAudioDeviceManager()
	mockAudio.SetFrameInterval(10 * time.Millisecond)

	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          mockAudio,
		AudioLevelInterval:     50 * time.Millisecond,
		AllowCustomLicenseRoot: true,
		ServerStatsTTL:     200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if _, err := app.Connection.Connect(ctx, ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "StressBot",
		Ephemeral:     true,
		AutoReconnect: boolPtr(false),
	}); err != nil {
		_ = app.Close()
		t.Fatalf("Connect: %v", err)
	}

	var stopFlag atomic.Bool
	var wg sync.WaitGroup

	// Worker 1: Rapid channel switching across unencrypted 1ch, encrypted 1ch, and stereo OpusMusic 2ch.
	wg.Add(1)
	go func() {
		defer wg.Done()
		channels := []uint64{1, 2, 4, 2, 1}
		for i := 0; i < 15 && !stopFlag.Load(); i++ {
			_, _ = app.Channel.Join(ctx, JoinChannelReq{ChannelID: channels[i%len(channels)]})
			time.Sleep(10 * time.Millisecond)
		}
	}()

	// Worker 2: Concurrent Voice Start/Stop, DSP/NS/Gain/VAD/Volume mutations, and device switches.
	wg.Add(1)
	go func() {
		defer wg.Done()
		levels := []string{NoiseSuppressionOff, NoiseSuppressionLow, NoiseSuppressionMedium, NoiseSuppressionHigh}
		for i := 0; i < 12 && !stopFlag.Load(); i++ {
			_, _ = app.Voice.SetNoiseSuppression(ctx, SetNoiseSuppressionReq{Level: levels[i%len(levels)], Persist: boolPtr(false)})
			_, _ = app.Voice.SetInputGain(ctx, SetInputGainReq{GainDB: float64(i%6) - 2.0, Persist: boolPtr(false)})
			if i%3 == 0 {
				_, _ = app.Voice.Stop(ctx, StopVoiceReq{})
				_, _ = app.Voice.Start(ctx, StartVoiceReq{})
			}
			if i%4 == 1 {
				_, _ = app.AudioDevice.SetInputDevice(ctx, SetAudioDeviceReq{DeviceID: "mic-usb", Persist: boolPtr(false)})
				_, _ = app.AudioDevice.SetOutputDevice(ctx, SetAudioDeviceReq{DeviceID: "spk-headset", Persist: boolPtr(false)})
			}
			time.Sleep(15 * time.Millisecond)
		}
	}()

	// Worker 3: Simulate audio device invalidation mid-stream to exercise tracked recovery loops.
	wg.Add(1)
	go func() {
		defer wg.Done()
		time.Sleep(40 * time.Millisecond)
		mockAudio.InvalidateActiveCapture()
		mockAudio.InvalidateActivePlayback()
		time.Sleep(80 * time.Millisecond)
		mockAudio.InvalidateActiveCapture()
	}()

	// Workers 4..7: Concurrent readers (GetTree, GetState, GetStats, Voice.GetStatus, ListDevices, Bookmark/Settings).
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for i := 0; i < 20 && !stopFlag.Load(); i++ {
				_, _ = app.Channel.GetTree(ctx, GetChannelTreeReq{})
				_, _ = app.Connection.GetState(ctx, GetStateReq{})
				_, _ = app.Connection.GetStats(ctx, GetConnectionStatsReq{RefreshServerStats: i%5 == 0, IncludeServer: i%10 == 0})
				_, _ = app.Voice.GetStatus(ctx, GetVoiceStatusReq{})
				_, _ = app.AudioDevice.ListDevices(ctx, ListAudioDevicesReq{})
				if idx == 0 && i%4 == 0 {
					_, _ = app.Chat.SendChannelMessage(ctx, SendChannelMessageReq{Message: "stress ping"})
				}
				time.Sleep(5 * time.Millisecond)
			}
		}(w)
	}

	// Worker 8: Dynamic subscriber & OnEvent churn.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 15 && !stopFlag.Load(); i++ {
			ch, unsub := app.Subscribe(16)
			cancelCB := app.OnEvent(func(Event) {})
			select {
			case <-ch:
			case <-time.After(10 * time.Millisecond):
			}
			cancelCB()
			unsub()
		}
	}()

	wg.Wait()
	stopFlag.Store(true)

	// Shut down App cleanly and verify goroutines return close to baseline (no leaks).
	if err := app.Close(); err != nil {
		t.Fatalf("App.Close: %v", err)
	}

	// Allow brief GC/scheduler settlement for exited goroutines.
	var afterGoroutines int
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		afterGoroutines = runtime.NumGoroutine()
		// Account for mock server's single serve goroutine (+1) and tiny runtime jitter (+3).
		if afterGoroutines <= baseGoroutines+4 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("potential goroutine leak after App.Close(): before=%d after=%d", baseGoroutines, afterGoroutines)
}

func treeContainsChannel(nodes []ChannelTreeNodeDTO, id uint64) bool {
	for _, n := range nodes {
		if n.Channel.ID == id || treeContainsChannel(n.Children, id) {
			return true
		}
	}
	return false
}
