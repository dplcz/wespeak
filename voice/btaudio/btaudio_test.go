package btaudio

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestEnumStringsAndParse(t *testing.T) {
	if got := StateClosed.String(); got != "Closed" {
		t.Fatalf("StateClosed.String() = %q, want Closed", got)
	}
	if got := StateOpened.String(); got != "Opened" {
		t.Fatalf("StateOpened.String() = %q, want Opened", got)
	}
	if got := ConnectionState(99).String(); got != "Unknown(99)" {
		t.Fatalf("ConnectionState(99).String() = %q, want Unknown(99)", got)
	}

	if got := OpenStatusSuccess.String(); got != "Success" {
		t.Fatalf("OpenStatusSuccess.String() = %q, want Success", got)
	}
	if got := OpenStatusRequestTimedOut.String(); got != "RequestTimedOut" {
		t.Fatalf("OpenStatusRequestTimedOut.String() = %q, want RequestTimedOut", got)
	}
	if got := OpenStatusDeniedBySystem.String(); got != "DeniedBySystem" {
		t.Fatalf("OpenStatusDeniedBySystem.String() = %q, want DeniedBySystem", got)
	}
	if got := OpenStatusUnknownFailure.String(); got != "UnknownFailure" {
		t.Fatalf("OpenStatusUnknownFailure.String() = %q, want UnknownFailure", got)
	}

	if got := formatHRESULT(-2147221164); got != "0x80040154" {
		t.Fatalf("formatHRESULT(-2147221164) = %q, want 0x80040154", got)
	}

	cases := []struct {
		in      string
		want    RouteBounceMode
		wantErr bool
	}{
		{"", RouteBounceSession, false},
		{"session", RouteBounceSession, false},
		{" SESSION ", RouteBounceSession, false},
		{"global", RouteBounceGlobal, false},
		{"none", RouteBounceNone, false},
		{"invalid", "", true},
	}
	for _, tc := range cases {
		got, err := ParseRouteBounceMode(tc.in)
		if (err != nil) != tc.wantErr {
			t.Fatalf("ParseRouteBounceMode(%q) err=%v, wantErr=%v", tc.in, err, tc.wantErr)
		}
		if got != tc.want {
			t.Fatalf("ParseRouteBounceMode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestOpenErrorUnwrap(t *testing.T) {
	if !errors.Is(&OpenError{Status: OpenStatusRequestTimedOut}, ErrOpenTimedOut) {
		t.Fatal("OpenStatusRequestTimedOut should unwrap to ErrOpenTimedOut")
	}
	if !errors.Is(&OpenError{Status: OpenStatusDeniedBySystem}, ErrOpenDenied) {
		t.Fatal("OpenStatusDeniedBySystem should unwrap to ErrOpenDenied")
	}
	if !errors.Is(&OpenError{Status: OpenStatusUnknownFailure}, ErrOpenFailed) {
		t.Fatal("OpenStatusUnknownFailure should unwrap to ErrOpenFailed")
	}
}

func TestMatchA2DPSession(t *testing.T) {
	sessions := []AudioSessionInfo{
		{PID: 0, DisplayName: "System Sounds", IsSystem: true},
		{PID: 1001, DisplayName: "WeSpeak"},
		{PID: 2002, DisplayName: "麦克风 (nunuking的Mate 90 Pro Max A2DP SNK)", Identifier: `{0.0.0.00000000}|BTHENUM\A2DP`},
		{PID: 3003, DisplayName: "Other A2DP Device"},
	}

	// Priority 1: matches friendly phone name.
	got, ok := matchA2DPSession(sessions, "Mate 90 Pro Max", 1001)
	if !ok || got.PID != 2002 {
		t.Fatalf("expected PID 2002 for friendly name match, got ok=%v info=%+v", ok, got)
	}

	// Priority 2: raw \\?\ ID is ignored for name match, falls back to A2DP/SNK keyword.
	got, ok = matchA2DPSession(sessions, `\\?\BTHENUM#{0000110a}`, 1001)
	if !ok || got.PID != 2002 {
		t.Fatalf("expected PID 2002 for A2DP keyword fallback, got ok=%v info=%+v", ok, got)
	}

	// Priority 3: falls back to selfPID when no name or A2DP markers match.
	onlySelf := []AudioSessionInfo{
		{PID: 0, DisplayName: "System Sounds", IsSystem: true},
		{PID: 7777, DisplayName: "WeSpeak"},
	}
	got, ok = matchA2DPSession(onlySelf, "iPhone", 7777)
	if !ok || got.PID != 7777 {
		t.Fatalf("expected selfPID 7777 fallback, got ok=%v info=%+v", ok, got)
	}

	// Never matches PID == 0.
	_, ok = matchA2DPSession([]AudioSessionInfo{{PID: 0, DisplayName: "Mate 90 Pro Max A2DP SNK"}}, "Mate 90 Pro Max", 0)
	if ok {
		t.Fatal("expected PID=0 session to be ignored")
	}
}

func TestFakeBackendLifecycle(t *testing.T) {
	ctx := context.Background()
	fb := NewFakeBackend(
		Device{ID: "bt-1", Name: "Mate 90 Pro Max", IsEnabled: true},
		Device{ID: "bt-2", Name: "iPhone 16", IsEnabled: true},
	)
	if !fb.Supported() {
		t.Fatal("FakeBackend.Supported() = false, want true")
	}

	devs, err := fb.ListDevices(ctx)
	if err != nil || len(devs) != 2 {
		t.Fatalf("ListDevices() = (%v, %v), want 2 devices", devs, err)
	}

	sess, err := fb.Connect(ctx, "bt-1", ConnectOptions{DeviceName: "Mate 90 Pro Max"})
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	if sess.DeviceID() != "bt-1" || sess.DeviceName() != "Mate 90 Pro Max" {
		t.Fatalf("unexpected session metadata: id=%q name=%q", sess.DeviceID(), sess.DeviceName())
	}

	st, err := sess.State(ctx)
	if err != nil || st != StateOpened {
		t.Fatalf("State() = (%v, %v), want Opened", st, err)
	}

	// Simulate remote disconnect.
	sess.(*FakeSession).SetState(StateClosed)
	st, err = sess.State(ctx)
	if err != nil || st != StateClosed {
		t.Fatalf("State() after SetState(Closed) = (%v, %v), want Closed", st, err)
	}

	res, err := sess.WakeAudioRoute(ctx, RouteBounceSession, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("WakeAudioRoute() error = %v", err)
	}
	if res.Mode != RouteBounceSession || res.MatchedSession.PID == 0 {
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
	if _, err := sess.State(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("State() after close err = %v, want ErrClosed", err)
	}
	if _, err := fb.ListDevices(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("ListDevices() after close err = %v, want ErrClosed", err)
	}
}

func TestFakeBackendErrorsAndCancellation(t *testing.T) {
	fb := NewFakeBackend(Device{ID: "bt-1", Name: "Phone", IsEnabled: true})
	defer fb.Close()

	if _, err := fb.Connect(context.Background(), "missing", ConnectOptions{}); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("Connect(missing) err = %v, want ErrDeviceNotFound", err)
	}

	fb.SetDelays(200*time.Millisecond, 200*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := fb.Connect(ctx, "bt-1", ConnectOptions{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Connect() with short timeout err = %v, want DeadlineExceeded", err)
	}

	fb.SetDelays(0, 0)
	fb.SetWakeErr(ErrRouteBounceSkipped)
	sess, err := fb.Connect(context.Background(), "bt-1", ConnectOptions{})
	if err != nil {
		t.Fatalf("Connect() err = %v", err)
	}
	if _, err := sess.WakeAudioRoute(context.Background(), RouteBounceSession, 0); !errors.Is(err, ErrRouteBounceSkipped) {
		t.Fatalf("WakeAudioRoute() err = %v, want ErrRouteBounceSkipped", err)
	}
}

func TestFakeBackendConcurrency(t *testing.T) {
	fb := NewFakeBackend(Device{ID: "bt-1", Name: "Phone", IsEnabled: true})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.Background()
			_, _ = fb.ListDevices(ctx)
			sess, err := fb.Connect(ctx, "bt-1", ConnectOptions{})
			if err != nil {
				return
			}
			_, _ = sess.State(ctx)
			_, _ = sess.WakeAudioRoute(ctx, RouteBounceSession, 0)
			_ = sess.Close()
		}()
	}
	wg.Wait()
	if err := fb.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
}

func TestSystemBackendCreationAndClose(t *testing.T) {
	b := NewSystemBackend()
	if b == nil {
		t.Fatal("NewSystemBackend() returned nil")
	}
	if runtime.GOOS != "windows" {
		if b.Supported() {
			t.Fatal("non-Windows stub should report Supported() == false")
		}
		if _, err := b.ListDevices(context.Background()); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("non-Windows ListDevices() err = %v, want ErrUnsupported", err)
		}
		if _, err := b.Connect(context.Background(), "any", ConnectOptions{}); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("non-Windows Connect() err = %v, want ErrUnsupported", err)
		}
	}
	if err := b.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	// Second Close() must be idempotent.
	if err := b.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
}
