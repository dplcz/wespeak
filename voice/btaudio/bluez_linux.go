//go:build linux && !android

package btaudio

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// BlueZ Device1.ConnectProfile takes the remote service UUID. Adapter1 and
// MediaTransport1 describe the local endpoint, which must be an Audio Sink.
const (
	audioSourceUUID   = "0000110a-0000-1000-8000-00805f9b34fb"
	audioSinkUUID     = "0000110b-0000-1000-8000-00805f9b34fb"
	bluezQueryTimeout = 2 * time.Second
)

type bluezCall func(context.Context, ...string) ([]byte, error)

func busctl(path, bus string) bluezCall {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		flags := []string{bus, "--json=short", "--auto-start=no", "--allow-interactive-authorization=no", "call", "org.bluez"}
		cmd := exec.CommandContext(ctx, path, append(flags, args...)...)
		cmd.WaitDelay = time.Second
		out, err := cmd.Output()
		if err != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return out, err
	}
}

type bluezBackend struct {
	call      bluezCall
	supported atomic.Bool
	closed    atomic.Bool
	mu        sync.Mutex // serializes profile creation and teardown, never status queries
	session   *bluezSession
}

// NewSystemBackend defers all system bus queries until discovery. The desktop
// audio server must already provide an A2DP sink. Never start or configure it.
func NewSystemBackend() Backend {
	b := &bluezBackend{}
	if path, err := exec.LookPath("busctl"); err == nil {
		b.call = busctl(path, "--system")
	}
	return b
}

func (b *bluezBackend) Supported() bool { return !b.closed.Load() && b.supported.Load() }

// busctl encodes each variant as {"type": ..., "data": ...}. Ignore unrelated
// interfaces and only use the device IDs returned by ObjectManager.
type bluezProps map[string]struct{ Data any }
type bluezObjects map[string]map[string]bluezProps

func (p bluezProps) hasUUID(want string) bool {
	values, _ := p["UUIDs"].Data.([]any)
	for _, value := range values {
		if id, ok := value.(string); ok && strings.EqualFold(id, want) {
			return true
		}
	}
	return false
}

func (b *bluezBackend) objects(ctx context.Context) (bluezObjects, error) {
	if b.call == nil {
		return nil, ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, bluezQueryTimeout)
	defer cancel()
	raw, err := b.call(ctx, "/", "org.freedesktop.DBus.ObjectManager", "GetManagedObjects")
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		b.supported.Store(false)
		return nil, fmt.Errorf("%w: BlueZ unavailable: %v", ErrUnsupported, err)
	}
	var reply struct {
		Type string
		Data []bluezObjects
	}
	if json.Unmarshal(raw, &reply) != nil || reply.Type != "a{oa{sa{sv}}}" || len(reply.Data) != 1 {
		b.supported.Store(false)
		return nil, fmt.Errorf("%w: invalid BlueZ object list", ErrUnsupported)
	}
	for _, interfaces := range reply.Data[0] {
		if a := interfaces["org.bluez.Adapter1"]; a["Powered"].Data == true && a.hasUUID(audioSinkUUID) {
			b.supported.Store(true)
			return reply.Data[0], nil
		}
	}
	b.supported.Store(false)
	return nil, ErrUnsupported
}

func (objects bluezObjects) device(path string) (Device, bool) {
	p := objects[path]["org.bluez.Device1"]
	adapter, _ := p["Adapter"].Data.(string)
	a := objects[adapter]["org.bluez.Adapter1"]
	if !strings.HasPrefix(path, "/org/bluez/") || !strings.HasPrefix(path, adapter+"/dev_") ||
		a["Powered"].Data != true || !a.hasUUID(audioSinkUUID) ||
		p["Paired"].Data != true || p["Blocked"].Data == true || !p.hasUUID(audioSourceUUID) {
		return Device{}, false
	}
	name, _ := p["Alias"].Data.(string)
	if name == "" {
		name, _ = p["Name"].Data.(string)
	}
	if name == "" {
		name = path
	}
	return Device{ID: path, Name: name, IsEnabled: true}, true
}

func (objects bluezObjects) transport(id string) string {
	for path, interfaces := range objects {
		p := interfaces["org.bluez.MediaTransport1"]
		uuid, _ := p["UUID"].Data.(string)
		// An idle transport belongs to a connected phone with paused media.
		if p["Device"].Data == id && strings.EqualFold(uuid, audioSinkUUID) {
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
	owned  string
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
	d, ok := objects.device(id)
	if !ok {
		return nil, ErrDeviceNotFound
	}
	s := &bluezSession{backend: b, device: d}
	if !opts.Passive && objects.transport(id) == "" {
		_, err = b.call(ctx, id, "org.bluez.Device1", "ConnectProfile", "s", audioSourceUUID)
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
	_, err = b.call(ctx, s.device.ID, "org.bluez.Device1", "DisconnectProfile", "s", audioSourceUUID)
	if err != nil {
		return fmt.Errorf("%w: BlueZ DisconnectProfile: %v", ErrOpenFailed, err)
	}
	return nil
}

func (b *bluezBackend) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed.Store(true)
	if b.session != nil {
		return b.session.closeLocked()
	}
	return nil
}
