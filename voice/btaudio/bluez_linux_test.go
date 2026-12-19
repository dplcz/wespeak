//go:build linux && !android

package btaudio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

const testPhone = "/org/bluez/hci0/dev_02_00_00_00_00_01"

// Exercises real busctl JSON encoding and profile calls on a private D-Bus.
// WESPEAK_TEST_BLUEZ=1 requires dbus-run-session, busctl, python3-dbus and python3-gi.
func TestBlueZPrivateBus(t *testing.T) {
	switch os.Getenv("WESPEAK_TEST_BLUEZ") {
	case "1":
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "dbus-run-session", "--", "/usr/bin/python3", "testdata/bluez.py", exe)
		cmd.WaitDelay = time.Second
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("isolated bus: %v\n%s", err, out)
		}
		return
	case "private":
		addr := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
		if !strings.HasPrefix(addr, "unix:") {
			t.Fatal("missing private bus")
		}
		b := &bluezBackend{call: busctl("busctl", "--address="+addr)}
		defer b.Close()
		checkBlueZDuplex(t, b)
	default:
		t.Skip("set WESPEAK_TEST_BLUEZ=1 for private D-Bus integration")
	}
}

func checkBlueZDuplex(t *testing.T, b *bluezBackend) {
	t.Helper()
	ctx := t.Context()
	if b.Supported() {
		t.Fatal("no capability before discovery")
	}
	devices, err := b.ListDevices(ctx)
	if err != nil || !b.Supported() || len(devices) != 1 || devices[0] != (Device{ID: testPhone, Name: "Test Phone", IsEnabled: true}) {
		t.Fatalf("devices %v, err %v", devices, err)
	}
	s, err := b.Connect(ctx, testPhone, ConnectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if s.DeviceID() != testPhone || s.DeviceName() != "Test Phone" {
		t.Fatal("wrong metadata")
	}
	if st, err := s.State(ctx); st != StateOpened || err != nil {
		t.Errorf("state %v, %v", st, err)
	}
	if _, err := s.WakeAudioRoute(ctx, RouteBounceGlobal, 0); !errors.Is(err, ErrRouteBounceSkipped) {
		t.Errorf("route changed: %v", err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.State(ctx); !errors.Is(err, ErrClosed) {
		t.Errorf("session left open: %v", err)
	}
	if _, err := b.ListDevices(ctx); !errors.Is(err, ErrClosed) || b.Supported() {
		t.Errorf("backend left open: %v", err)
	}
}

type fakeBlueZ struct {
	transport string
	methods   []string
	fail      bool
	paused    bool
}

func (f *fakeBlueZ) call(ctx context.Context, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if slices.Equal(args, []string{"/", "org.freedesktop.DBus.ObjectManager", "GetManagedObjects"}) {
		adapter := "/org/bluez/hci0"
		phone := func(id, uuid string, paired, blocked bool) string {
			return fmt.Sprintf(`"%s":{"org.bluez.Device1":{"Adapter":{"data":"%s"},"Alias":{"data":"Test Phone"},"Paired":{"data":%t},"Blocked":{"data":%t},"Connected":{"data":true},"UUIDs":{"data":["%s"]}}}`, id, adapter, paired, blocked, uuid)
		}
		parts := []string{
			fmt.Sprintf(`"%s":{"org.bluez.Adapter1":{"Powered":{"data":%t},"UUIDs":{"data":["%s"]}}}`, adapter, !f.paused, audioSinkUUID),
			phone(testPhone, strings.ToUpper(audioSourceUUID), true, false),
			phone(testPhone+"2", audioSourceUUID, false, false),
			phone(testPhone+"3", audioSourceUUID, true, true),
			phone(testPhone+"4", audioSinkUUID, true, false),
			fmt.Sprintf(`"/other":{"org.bluez.MediaTransport1":{"Device":{"data":"%s"},"UUID":{"data":"%s"}}}`, testPhone, audioSourceUUID),
		}
		if f.transport != "" {
			parts = append(parts, fmt.Sprintf(`"%s":{"org.bluez.MediaTransport1":{"Device":{"data":"%s"},"UUID":{"data":"%s"}}}`, f.transport, testPhone, audioSinkUUID))
		}
		return []byte(`{"type":"a{oa{sa{sv}}}","data":[{` + strings.Join(parts, ",") + `}]}`), nil
	}
	if len(args) != 5 || !slices.Equal(args, []string{testPhone, "org.bluez.Device1", args[2], "s", audioSourceUUID}) {
		return nil, fmt.Errorf("unexpected call: %v", args)
	}
	f.methods = append(f.methods, args[2])
	if f.fail {
		return nil, errors.New("profile rejected")
	}
	switch args[2] {
	case "ConnectProfile":
		f.transport = testPhone + "/fd0"
	case "DisconnectProfile":
		f.transport = ""
	default:
		return nil, errors.New("not a profile method")
	}
	return nil, nil
}

func TestBlueZProfileLifecycle(t *testing.T) {
	var f fakeBlueZ
	b := &bluezBackend{call: f.call}
	checkBlueZDuplex(t, b)
	if !slices.Equal(f.methods, []string{"ConnectProfile", "DisconnectProfile"}) {
		t.Fatalf("calls: %v", f.methods)
	}
}

func TestBlueZAvailabilityAndFiltering(t *testing.T) {
	ctx := t.Context()
	f := fakeBlueZ{paused: true}
	b := &bluezBackend{call: f.call}
	defer b.Close()
	if _, err := b.ListDevices(ctx); !errors.Is(err, ErrUnsupported) || b.Supported() {
		t.Fatalf("powered off: %v", err)
	}
	f.paused = false
	for _, id := range []string{testPhone + "2", testPhone + "3", testPhone + "4", "--system", testPhone + "/fd0"} {
		if _, err := b.Connect(ctx, id, ConnectOptions{}); !errors.Is(err, ErrDeviceNotFound) {
			t.Fatalf("accepted %s: %v", id, err)
		}
	}
	if !b.Supported() || len(f.methods) != 0 {
		t.Fatalf("unexpected methods %v", f.methods)
	}
	f.fail = true
	if _, err := b.Connect(ctx, testPhone, ConnectOptions{}); !errors.Is(err, ErrOpenFailed) {
		t.Fatalf("open error %v", err)
	}
	b.call = func(context.Context, ...string) ([]byte, error) { return []byte("malformed"), nil }
	if _, err := b.ListDevices(ctx); !errors.Is(err, ErrUnsupported) || b.Supported() {
		t.Fatalf("invalid JSON: %v", err)
	}
}

func TestBlueZPreservesOtherConnections(t *testing.T) {
	for _, scenario := range []string{"passive", "existing", "replaced", "removed"} {
		t.Run(scenario, func(t *testing.T) {
			var f fakeBlueZ
			b := &bluezBackend{call: f.call}
			defer b.Close()
			if scenario == "existing" {
				f.transport = testPhone + "/fd5"
			}
			s, err := b.Connect(t.Context(), testPhone, ConnectOptions{Passive: scenario == "passive"})
			if err != nil {
				t.Fatal(err)
			}
			want := StateOpened
			switch scenario {
			case "passive":
				if st, err := s.State(t.Context()); st != StateClosed || err != nil {
					t.Fatalf("passive initially %v, %v", st, err)
				}
				f.transport = testPhone + "/fd2"
			case "replaced":
				f.transport = testPhone + "/fd9"
				want = StateClosed
			case "removed":
				f.transport = ""
				want = StateClosed
			}
			if st, err := s.State(t.Context()); st != want || err != nil {
				t.Fatalf("state %v, %v", st, err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if slices.Contains(f.methods, "DisconnectProfile") || (want == StateOpened && len(f.methods) != 0) {
				t.Fatalf("altered external session %v", f.methods)
			}
		})
	}
}

func TestBlueZBoundsConnection(t *testing.T) {
	var f fakeBlueZ
	b := &bluezBackend{call: func(ctx context.Context, args ...string) ([]byte, error) {
		if args[2] == "ConnectProfile" {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return f.call(ctx, args...)
	}}
	defer b.Close()
	if _, err := b.Connect(t.Context(), testPhone, ConnectOptions{OpTimeout: 20 * time.Millisecond}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := b.Connect(ctx, testPhone, ConnectOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}
