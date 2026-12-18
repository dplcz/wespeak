package btaudio

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

func TestEnumsAndHelpers(t *testing.T) {
	if got := StateDisconnected.String(); got != "disconnected" {
		t.Fatalf("StateDisconnected.String() = %q, want disconnected", got)
	}
	if got := StateConnected.String(); got != "connected" {
		t.Fatalf("StateConnected.String() = %q, want connected", got)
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

	if got := ParseRouteBounceMode("SESSION"); got != RouteBounceSession {
		t.Fatalf("ParseRouteBounceMode(SESSION) = %q, want session", got)
	}
	if got := ParseRouteBounceMode(" global "); got != RouteBounceGlobal {
		t.Fatalf("ParseRouteBounceMode(global) = %q, want global", got)
	}
	if got := ParseRouteBounceMode("none"); got != RouteBounceNone {
		t.Fatalf("ParseRouteBounceMode(none) = %q, want none", got)
	}
	if got := ParseRouteBounceMode("invalid"); got != RouteBounceSession {
		t.Fatalf("ParseRouteBounceMode(invalid) = %q, want default session", got)
	}

	if got := formatHRESULT(0); got != "0x00000000" {
		t.Fatalf("formatHRESULT(0) = %q, want 0x00000000", got)
	}
	var classNotReg int32 = -2147221164
	if got := formatHRESULT(classNotReg); got != "0x80040154" {
		t.Fatalf("formatHRESULT(-2147221164) = %q, want 0x80040154", got)
	}
}

func TestFakeBackendLifecycle(t *testing.T) {
	dev := Device{
		ID:        `\\?\BTHENUM#DEV_AABBCCDDEEFF#1`,
		Name:      "Mate 90 Pro Max",
		IsEnabled: true,
	}
	fb := NewFakeBackend(dev)
	defer fb.Close()

	if !fb.Supported() {
		t.Fatal("FakeBackend.Supported() = false, want true")
	}

	ctx := context.Background()
	devices, err := fb.ListDevices(ctx)
	if err != nil {
		t.Fatalf("ListDevices failed: %v", err)
	}
	if len(devices) != 1 || devices[0].ID != dev.ID {
		t.Fatalf("ListDevices = %+v, want [%+v]", devices, dev)
	}

	sess, err := fb.Connect(ctx, dev.ID, ConnectOptions{
		AutoWakeRoute: true,
		WakeRouteMode: RouteBounceSession,
	})
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	if sess.DeviceID() != dev.ID || sess.DeviceName() != dev.Name {
		t.Fatalf("Session identity mismatch: id=%q name=%q", sess.DeviceID(), sess.DeviceName())
	}
	if sess.WakeWarning() != nil {
		t.Fatalf("WakeWarning = %v, want nil", sess.WakeWarning())
	}
	if fb.WakeCalls != 1 || fb.LastWakeMode != RouteBounceSession || fb.LastWakeWait != DefaultWakeDelay {
		t.Fatalf("unexpected wake stats: calls=%d mode=%q wait=%v", fb.WakeCalls, fb.LastWakeMode, fb.LastWakeWait)
	}

	st, err := sess.State(ctx)
	if err != nil || st != StateConnected {
		t.Fatalf("State = (%v, %v), want (connected, nil)", st, err)
	}

	fb.SimulateDisconnect(dev.ID)
	st, err = sess.State(ctx)
	if err != nil || st != StateDisconnected {
		t.Fatalf("State after SimulateDisconnect = (%v, %v), want (disconnected, nil)", st, err)
	}

	if err := sess.Close(); err != nil {
		t.Fatalf("first Close failed: %v", err)
	}
	// Idempotent second close.
	if err := sess.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}
	if _, err := sess.State(ctx); !errors.Is(err, ErrClosed) {
		t.Fatalf("State after Close error = %v, want ErrClosed", err)
	}
}

func TestFakeBackendNonFatalWakeWarning(t *testing.T) {
	dev := Device{ID: "dev-1", Name: "Phone", IsEnabled: true}
	fb := NewFakeBackend(dev)
	fb.WakeErr = ErrRouteBounceSkipped
	defer fb.Close()

	sess, err := fb.Connect(context.Background(), dev.ID, ConnectOptions{
		AutoWakeRoute: true,
		WakeRouteMode: RouteBounceSession,
	})
	if err != nil {
		t.Fatalf("Connect should not fail on ErrRouteBounceSkipped, got: %v", err)
	}
	if !errors.Is(sess.WakeWarning(), ErrRouteBounceSkipped) {
		t.Fatalf("WakeWarning = %v, want ErrRouteBounceSkipped", sess.WakeWarning())
	}
}

func TestFakeBackendErrorsAndCancellation(t *testing.T) {
	fb := NewFakeBackend(Device{ID: "dev-1", Name: "Phone", IsEnabled: true})
	fb.ConnectDelay = 200 * time.Millisecond
	defer fb.Close()

	if _, err := fb.Connect(context.Background(), "missing", ConnectOptions{}); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("Connect(missing) = %v, want ErrDeviceNotFound", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := fb.Connect(ctx, "dev-1", ConnectOptions{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Connect(timeout) = %v, want DeadlineExceeded", err)
	}

	fb.Unsupported = true
	if fb.Supported() {
		t.Fatal("Supported() = true when Unsupported=true")
	}
	if _, err := fb.ListDevices(context.Background()); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("ListDevices(unsupported) = %v, want ErrUnsupported", err)
	}
}

func TestNewBackendSmoke(t *testing.T) {
	b := NewBackend()
	defer func() {
		if err := b.Close(); err != nil {
			t.Fatalf("Backend.Close() failed: %v", err)
		}
	}()

	if runtime.GOOS != "windows" {
		if b.Supported() {
			t.Fatal("non-Windows stub backend should report Supported() == false")
		}
		if _, err := b.ListDevices(context.Background()); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("non-Windows ListDevices = %v, want ErrUnsupported", err)
		}
	}
}
