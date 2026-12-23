//go:build linux && !android && !ohos

package btaudio

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

// BlueZ Device1.ConnectProfile takes the remote service UUID. Adapter1 and
// MediaTransport1 describe the local endpoint, which must be an Audio Sink.
const (
	audioSourceUUID   = "0000110a-0000-1000-8000-00805f9b34fb"
	audioSinkUUID     = "0000110b-0000-1000-8000-00805f9b34fb"
	bluezQueryTimeout = 2 * time.Second
)

type bluezBus interface {
	call(context.Context, dbus.ObjectPath, string, ...any) *dbus.Call
	close() error
}

// Keep a private connection across status polls. It is never shared with the
// desktop session bus, and reconnects if the system bus was restarted.
type bluezDBus struct {
	mu     sync.Mutex
	dial   func(...dbus.ConnOption) (*dbus.Conn, error)
	conn   *dbus.Conn
	closed bool
}

func (bus *bluezDBus) connection(ctx context.Context) (*dbus.Conn, error) {
	bus.mu.Lock()
	defer bus.mu.Unlock()
	if bus.closed {
		return nil, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if bus.conn != nil && bus.conn.Connected() {
		return bus.conn, nil
	}
	conn, err := bus.dial()
	if err != nil {
		return nil, err
	}
	// Only the initial handshake should inherit this query's timeout.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	if err = conn.Auth(nil); err == nil {
		err = conn.Hello()
	}
	if !stop() || err != nil {
		_ = conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	bus.conn = conn
	return conn, nil
}

func (bus *bluezDBus) call(ctx context.Context, path dbus.ObjectPath, method string, args ...any) *dbus.Call {
	conn, err := bus.connection(ctx)
	if err != nil {
		return &dbus.Call{Err: err}
	}
	return conn.Object("org.bluez", path).CallWithContext(ctx, method, dbus.FlagNoAutoStart, args...)
}

func (bus *bluezDBus) close() error {
	bus.mu.Lock()
	defer bus.mu.Unlock()
	bus.closed = true
	if bus.conn != nil {
		return bus.conn.Close()
	}
	return nil
}

type bluezBackend struct {
	bus       bluezBus
	supported atomic.Bool
	closed    atomic.Bool
	mu        sync.Mutex // serializes profile creation and teardown, never status queries
	session   *bluezSession
}

// NewSystemBackend defers all system bus queries until discovery. The desktop
// audio server must already provide an A2DP sink. Never start or configure it.
func NewSystemBackend() Backend {
	return &bluezBackend{bus: &bluezDBus{dial: dbus.SystemBusPrivate}}
}

func (b *bluezBackend) Supported() bool { return !b.closed.Load() && b.supported.Load() }

// org.freedesktop.DBus.ObjectManager.GetManagedObjects returns a{oa{sa{sv}}}.
type bluezProps = map[string]dbus.Variant
type bluezObjects map[dbus.ObjectPath]map[string]bluezProps

func hasUUID(p bluezProps, want string) bool {
	values, _ := p["UUIDs"].Value().([]string)
	for _, id := range values {
		if strings.EqualFold(id, want) {
			return true
		}
	}
	return false
}

func (b *bluezBackend) objects(ctx context.Context) (bluezObjects, error) {
	ctx, cancel := context.WithTimeout(ctx, bluezQueryTimeout)
	defer cancel()
	var objects bluezObjects
	err := b.bus.call(ctx, "/", "org.freedesktop.DBus.ObjectManager.GetManagedObjects").Store(&objects)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if b.closed.Load() {
			return nil, ErrClosed
		}
		b.supported.Store(false)
		return nil, fmt.Errorf("%w: BlueZ unavailable: %v", ErrUnsupported, err)
	}
	for _, interfaces := range objects {
		if a := interfaces["org.bluez.Adapter1"]; a["Powered"].Value() == true && hasUUID(a, audioSinkUUID) {
			b.supported.Store(true)
			return objects, nil
		}
	}
	b.supported.Store(false)
	return nil, ErrUnsupported
}

func (objects bluezObjects) device(path dbus.ObjectPath) (Device, bool) {
	p := objects[path]["org.bluez.Device1"]
	adapter, _ := p["Adapter"].Value().(dbus.ObjectPath)
	a := objects[adapter]["org.bluez.Adapter1"]
	if !strings.HasPrefix(string(path), "/org/bluez/") || !strings.HasPrefix(string(path), string(adapter)+"/dev_") ||
		a["Powered"].Value() != true || !hasUUID(a, audioSinkUUID) ||
		p["Paired"].Value() != true || p["Blocked"].Value() == true || !hasUUID(p, audioSourceUUID) {
		return Device{}, false
	}
	name, _ := p["Alias"].Value().(string)
	if name == "" {
		name, _ = p["Name"].Value().(string)
	}
	if name == "" {
		name = string(path)
	}
	return Device{ID: string(path), Name: name, IsEnabled: true}, true
}

func (objects bluezObjects) transport(id string) dbus.ObjectPath {
	for path, interfaces := range objects {
		p := interfaces["org.bluez.MediaTransport1"]
		uuid, _ := p["UUID"].Value().(string)
		// An idle transport belongs to a connected phone with paused media.
		if p["Device"].Value() == dbus.ObjectPath(id) && strings.EqualFold(uuid, audioSinkUUID) {
			return path
		}
	}
	return ""
}

func (b *bluezBackend) ListDevices(ctx context.Context) ([]Device, error) {
	if b.closed.Load() {
		return nil, ErrClosed
	}
	objects, err := b.objects(ctx)
	if err != nil {
		return nil, err
	}
	var out []Device
	for path := range objects {
		if d, ok := objects.device(path); ok {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].ID < out[j].ID
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

type bluezSession struct {
	backend *bluezBackend
	device  Device
	// Only an explicitly opened transport belongs to us. Passive or existing
	// system connections may be observed but never disconnected by WeSpeak.
	owned  dbus.ObjectPath
	closed atomic.Bool
}

func (b *bluezBackend) Connect(ctx context.Context, id string, opts ConnectOptions) (Session, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return nil, ErrClosed
	}
	if b.session != nil {
		return nil, ErrOpenDenied
	}
	timeout := opts.OpTimeout
	if timeout <= 0 || timeout > DefaultOpTimeout {
		timeout = DefaultOpTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	objects, err := b.objects(ctx)
	if err != nil {
		return nil, err
	}
	d, ok := objects.device(dbus.ObjectPath(id))
	if !ok {
		return nil, ErrDeviceNotFound
	}
	s := &bluezSession{backend: b, device: d}
	if !opts.Passive && objects.transport(id) == "" {
		err = b.bus.call(ctx, dbus.ObjectPath(id), "org.bluez.Device1.ConnectProfile", audioSourceUUID).Err
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("%w: BlueZ ConnectProfile: %v", ErrOpenFailed, err)
		}
		// A generic Device1.Connected flag could just represent a keyboard or
		// tethering profile. Verify the actual incoming A2DP transport.
		for {
			objects, err = b.objects(ctx)
			if err != nil {
				return nil, err
			}
			if s.owned = objects.transport(id); s.owned != "" {
				break
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
		}
	}
	b.session = s
	return s, nil
}

func (s *bluezSession) DeviceID() string   { return s.device.ID }
func (s *bluezSession) DeviceName() string { return s.device.Name }
func (s *bluezSession) State(ctx context.Context) (ConnectionState, error) {
	if s.closed.Load() {
		return StateClosed, ErrClosed
	}
	objects, err := s.backend.objects(ctx)
	if err != nil {
		if !s.backend.Supported() {
			return StateClosed, nil
		}
		return StateClosed, err
	}
	if s.closed.Load() {
		return StateClosed, ErrClosed
	}
	if t := objects.transport(s.device.ID); t != "" && (s.owned == "" || t == s.owned) {
		return StateOpened, nil
	}
	return StateClosed, nil
}
func (*bluezSession) WakeAudioRoute(context.Context, RouteBounceMode, time.Duration) (RouteBounceResult, error) {
	return RouteBounceResult{}, ErrRouteBounceSkipped
}

func (s *bluezSession) Close() error {
	s.backend.mu.Lock()
	defer s.backend.mu.Unlock()
	return s.closeLocked()
}

func (s *bluezSession) closeLocked() error {
	if s.closed.Swap(true) {
		return nil
	}
	b := s.backend
	b.session = nil
	if s.owned == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	objects, err := b.objects(ctx)
	if err != nil {
		return err
	}
	if objects.transport(s.device.ID) != s.owned {
		return nil
	}
	err = b.bus.call(ctx, dbus.ObjectPath(s.device.ID), "org.bluez.Device1.DisconnectProfile", audioSourceUUID).Err
	if err != nil {
		return fmt.Errorf("%w: BlueZ DisconnectProfile: %v", ErrOpenFailed, err)
	}
	return nil
}

func (b *bluezBackend) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Swap(true) {
		return nil
	}
	var err error
	if b.session != nil {
		err = b.session.closeLocked()
	}
	if closeErr := b.bus.close(); err == nil {
		err = closeErr
	}
	return err
}
