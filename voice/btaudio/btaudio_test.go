package btaudio

import (
	"context"
	"errors"
	"runtime"
	"testing"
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
		{PID: 2002, DisplayName: "麦克风 (Test Phone A2DP SNK)", Identifier: `{0.0.0.00000000}|BTHENUM\A2DP`},
		{PID: 3003, DisplayName: "Other A2DP Device"},
	}

	// Priority 1: matches friendly phone name.
	got, ok := matchA2DPSession(sessions, "Test Phone", 1001)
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
	_, ok = matchA2DPSession([]AudioSessionInfo{{PID: 0, DisplayName: "Test Phone A2DP SNK"}}, "Test Phone", 0)
	if ok {
		t.Fatal("expected PID=0 session to be ignored")
	}
}

func TestSystemBackendCreationAndClose(t *testing.T) {
	b := NewSystemBackend()
	if b == nil {
		t.Fatal("NewSystemBackend() returned nil")
	}
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		if b.Supported() {
			t.Fatal("stub should report Supported() == false")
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
