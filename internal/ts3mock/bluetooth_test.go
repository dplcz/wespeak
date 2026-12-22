package ts3mock

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"ts3client/voice/btaudio"
)

func TestFakeBackendLifecycle(t *testing.T) {
	ctx := context.Background()
	fb := NewFakeBackend(
		btaudio.Device{ID: "bt-1", Name: "Test Phone", IsEnabled: true},
		btaudio.Device{ID: "bt-2", Name: "Secondary Phone", IsEnabled: true},
	)
	if !fb.Supported() {
		t.Fatal("FakeBackend.Supported() = false, want true")
	}

	devs, err := fb.ListDevices(ctx)
	if err != nil || len(devs) != 2 {
		t.Fatalf("ListDevices() = (%v, %v), want 2 devices", devs, err)
	}

	sess, err := fb.Connect(ctx, "bt-1", btaudio.ConnectOptions{DeviceName: "Test Phone"})
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if sess.DeviceID() != "bt-1" || sess.DeviceName() != "Test Phone" {
		t.Fatalf("unexpected session metadata: id=%q name=%q", sess.DeviceID(), sess.DeviceName())
	}

	st, err := sess.State(ctx)
	if err != nil || st != btaudio.StateOpened {
		t.Fatalf("State() = (%v, %v), want Opened", st, err)
	}

	// Simulate remote disconnect.
	sess.(*FakeSession).SetState(btaudio.StateClosed)
	st, err = sess.State(ctx)
	if err != nil || st != btaudio.StateClosed {
		t.Fatalf("State() after SetState(Closed) = (%v, %v), want Closed", st, err)
	}

	res, err := sess.WakeAudioRoute(ctx, btaudio.RouteBounceSession, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("WakeAudioRoute() error = %v", err)
	}
	if res.Mode != btaudio.RouteBounceSession || res.MatchedSession.PID == 0 {
		t.Fatalf("unexpected WakeAudioRoute result: %+v", res)
	}
	if fb.WakeCalls() != 1 {
		t.Fatalf("WakeCalls() = %d, want 1", fb.WakeCalls())
	}

	// Backend.Close() must cascade to open sessions and be idempotent.
	if err := fb.Close(); err != nil {
		t.Fatalf("Backend.Close() error = %v", err)
	}
	if !sess.(*FakeSession).IsClosed() {
		t.Fatal("expected Backend.Close() to close active FakeSession")
	}
	if err := sess.Close(); err != nil {
		t.Fatalf("idempotent Session.Close() error = %v", err)
	}
	if _, err := sess.State(ctx); !errors.Is(err, btaudio.ErrClosed) {
		t.Fatalf("State() after close err = %v, want btaudio.ErrClosed", err)
	}
	if _, err := fb.ListDevices(ctx); !errors.Is(err, btaudio.ErrClosed) {
		t.Fatalf("ListDevices() after close err = %v, want btaudio.ErrClosed", err)
	}
}

func TestFakeBackendErrorsAndCancellation(t *testing.T) {
	fb := NewFakeBackend(btaudio.Device{ID: "bt-1", Name: "Phone", IsEnabled: true})
	defer fb.Close()

	if _, err := fb.Connect(context.Background(), "missing", btaudio.ConnectOptions{}); !errors.Is(err, btaudio.ErrDeviceNotFound) {
		t.Fatalf("Connect(missing) err = %v, want btaudio.ErrDeviceNotFound", err)
	}

	fb.SetDelays(200*time.Millisecond, 200*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := fb.Connect(ctx, "bt-1", btaudio.ConnectOptions{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Connect() with short timeout err = %v, want DeadlineExceeded", err)
	}

	fb.SetDelays(0, 0)
	fb.SetWakeErr(btaudio.ErrRouteBounceSkipped)
	sess, err := fb.Connect(context.Background(), "bt-1", btaudio.ConnectOptions{})
	if err != nil {
		t.Fatalf("Connect() err = %v", err)
	}
	if _, err := sess.WakeAudioRoute(context.Background(), btaudio.RouteBounceSession, 0); !errors.Is(err, btaudio.ErrRouteBounceSkipped) {
		t.Fatalf("WakeAudioRoute() err = %v, want btaudio.ErrRouteBounceSkipped", err)
	}
}

func TestFakeBackendConcurrency(t *testing.T) {
	fb := NewFakeBackend(btaudio.Device{ID: "bt-1", Name: "Phone", IsEnabled: true})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.Background()
			_, _ = fb.ListDevices(ctx)
			sess, err := fb.Connect(ctx, "bt-1", btaudio.ConnectOptions{})
			if err != nil {
				return
			}
			_, _ = sess.State(ctx)
			_, _ = sess.WakeAudioRoute(ctx, btaudio.RouteBounceSession, 0)
			_ = sess.Close()
		}()
	}
	wg.Wait()
	if err := fb.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
}
