//go:build linux && !android && !ohos

package btaudio

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const testPhone = "/org/bluez/hci0/dev_02_00_00_00_00_01"

// Exercise real D-Bus marshalling without touching the host's system or session
// bus. WESPEAK_TEST_BLUEZ=1 requires only dbus-daemon.
func TestBlueZPrivateBus(t *testing.T) {
	if os.Getenv("WESPEAK_TEST_BLUEZ") != "1" {
		t.Skip("set WESPEAK_TEST_BLUEZ=1 for private D-Bus integration")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "dbus-daemon", "--session", "--nofork", "--nopidfile",
		"--address=unix:dir="+t.TempDir(), "--print-address=1")
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	addr, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || !strings.HasPrefix(addr, "unix:") {
		t.Fatalf("private D-Bus address: %q, %v", addr, err)
	}
	addr = strings.TrimSpace(addr)
	server, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	var f fakeBlueZ
	if err := server.ExportMethodTable(map[string]any{
		"GetManagedObjects": func() (bluezObjects, *dbus.Error) { return f.objects(), nil },
	}, "/", "org.freedesktop.DBus.ObjectManager"); err != nil {
		t.Fatal(err)
	}
	profile := func(method string) func(string) *dbus.Error {
		return func(uuid string) *dbus.Error {
			if err := f.profile(testPhone, method, uuid); err != nil {
				return dbus.MakeFailedError(err)
			}
			return nil
		}
	}
	if err := server.ExportMethodTable(map[string]any{
		"ConnectProfile":    profile("ConnectProfile"),
		"DisconnectProfile": profile("DisconnectProfile"),
	}, testPhone, "org.bluez.Device1"); err != nil {
		t.Fatal(err)
	}
	if reply, err := server.RequestName("org.bluez", dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("private BlueZ service: %v, %v", reply, err)
	}
	dials := 0
	bus := &bluezDBus{dial: func(opts ...dbus.ConnOption) (*dbus.Conn, error) {
		dials++
		return dbus.Dial(addr, opts...)
	}}
	b := &bluezBackend{bus: bus}
	defer b.Close()
	// Simulate a system bus restart, then verify that further operations
	// transparently reconnect once and reuse the new connection.
	initial, err := bus.connection(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := initial.Close(); err != nil {
		t.Fatal(err)
	}
	checkBlueZDuplex(t, b)
	if dials != 2 || bus.conn.Connected() {
		t.Fatalf("expected one reconnect and final shutdown, dials=%d", dials)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.transport != "" || !slices.Equal(f.methods, []string{"ConnectProfile", "DisconnectProfile"}) {
		t.Fatalf("profile calls %v", f.methods)
	}
}

func TestBlueZHandshakeTimeout(t *testing.T) {
	// The peer accepts the connection but never answers an auth request.
	client, peer := net.Pipe()
	defer peer.Close()
	conn, err := dbus.NewConn(client)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	bus := &bluezDBus{dial: func(...dbus.ConnOption) (*dbus.Conn, error) { return conn, nil }}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, err := bus.connection(ctx); !errors.Is(err, context.DeadlineExceeded) || conn.Connected() {
		t.Fatalf("handshake error %v, connected=%v", err, conn.Connected())
	}
	if err := bus.close(); err != nil {
		t.Fatal(err)
	}
	if _, err := bus.connection(t.Context()); !errors.Is(err, ErrClosed) {
		t.Fatalf("connection after shutdown: %v", err)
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
	mu                                   sync.Mutex
	transport                            dbus.ObjectPath
	methods                              []string
	fail, paused, invalid, stall, closed bool
}

func (f *fakeBlueZ) objects() bluezObjects {
	f.mu.Lock()
	defer f.mu.Unlock()
	adapter := dbus.ObjectPath("/org/bluez/hci0")
	v := dbus.MakeVariant
	phone := func(uuid string, paired, blocked bool) map[string]bluezProps {
		return map[string]bluezProps{"org.bluez.Device1": {
			"Adapter": v(adapter), "Alias": v("Test Phone"), "Paired": v(paired),
			"Blocked": v(blocked), "Connected": v(true), "UUIDs": v([]string{uuid}),
		}}
	}
	transport := func(uuid string) map[string]bluezProps {
		return map[string]bluezProps{"org.bluez.MediaTransport1": {
			"Device": v(dbus.ObjectPath(testPhone)), "UUID": v(uuid), "State": v("idle"),
		}}
	}
	objects := bluezObjects{
		adapter:         {"org.bluez.Adapter1": {"Powered": v(!f.paused), "UUIDs": v([]string{audioSinkUUID})}},
		testPhone:       phone(strings.ToUpper(audioSourceUUID), true, false),
		testPhone + "2": phone(audioSourceUUID, false, false),
		testPhone + "3": phone(audioSourceUUID, true, true),
		testPhone + "4": phone(audioSinkUUID, true, false),
		"/other":        transport(audioSourceUUID),
	}
	if f.transport != "" {
		objects[f.transport] = transport(audioSinkUUID)
	}
	return objects
}

func (f *fakeBlueZ) profile(path dbus.ObjectPath, method, uuid string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.methods = append(f.methods, method)
	if f.fail || path != testPhone || uuid != audioSourceUUID {
		return errors.New("profile rejected")
	}
	switch method {
	case "ConnectProfile":
		f.transport = testPhone + "/fd0"
	case "DisconnectProfile":
		f.transport = ""
	default:
		return fmt.Errorf("unexpected method %s", method)
	}
	return nil
}

func (f *fakeBlueZ) call(ctx context.Context, path dbus.ObjectPath, method string, args ...any) *dbus.Call {
	if err := ctx.Err(); err != nil {
		return &dbus.Call{Err: err}
	}
	if path == "/" && method == "org.freedesktop.DBus.ObjectManager.GetManagedObjects" {
		if f.invalid {
			return &dbus.Call{Body: []any{"malformed"}}
		}
		return &dbus.Call{Body: []any{f.objects()}}
	}
	if f.stall {
		<-ctx.Done()
		return &dbus.Call{Err: ctx.Err()}
	}
	if len(args) != 1 || !strings.HasPrefix(method, "org.bluez.Device1.") {
		return &dbus.Call{Err: errors.New("unexpected profile arguments")}
	}
	return &dbus.Call{Err: f.profile(path, strings.TrimPrefix(method, "org.bluez.Device1."), args[0].(string))}
}

func (f *fakeBlueZ) close() error {
	f.closed = true
	return nil
}

func TestBlueZProfileLifecycle(t *testing.T) {
	var f fakeBlueZ
	b := &bluezBackend{bus: &f}
	checkBlueZDuplex(t, b)
	if !f.closed || !slices.Equal(f.methods, []string{"ConnectProfile", "DisconnectProfile"}) {
		t.Fatalf("calls: %v", f.methods)
	}
}

func TestBlueZAvailabilityAndFiltering(t *testing.T) {
	ctx := t.Context()
	f := fakeBlueZ{paused: true}
	b := &bluezBackend{bus: &f}
	defer b.Close()
	if _, err := b.ListDevices(ctx); !errors.Is(err, ErrUnsupported) || b.Supported() {
		t.Fatalf("powered off: %v", err)
	}
	f.paused = false
	for _, id := range []string{testPhone + "2", testPhone + "3", testPhone + "4", "invalid path", testPhone + "/fd0"} {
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
	f.invalid = true
	if _, err := b.ListDevices(ctx); !errors.Is(err, ErrUnsupported) || b.Supported() {
		t.Fatalf("invalid reply: %v", err)
	}
}

func TestBlueZPreservesOtherConnections(t *testing.T) {
	for _, scenario := range []string{"passive", "existing", "replaced", "removed"} {
		t.Run(scenario, func(t *testing.T) {
			var f fakeBlueZ
			b := &bluezBackend{bus: &f}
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
	f := fakeBlueZ{stall: true}
	b := &bluezBackend{bus: &f}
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
