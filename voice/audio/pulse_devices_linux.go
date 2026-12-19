//go:build linux && !android && (amd64 || arm64)

package audio

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

type pulseManager struct{}

func newPlatformDeviceManager() (DeviceManager, error) { return pulseManager{}, nil }
func (pulseManager) Close() error                      { return nil }
func (pulseManager) ListCaptureDevices() ([]DeviceInfo, error) {
	return pulseDevices(DeviceKindCapture)
}
func (pulseManager) ListPlaybackDevices() ([]DeviceInfo, error) {
	return pulseDevices(DeviceKindPlayback)
}
func (m pulseManager) DefaultCaptureDevice() (DeviceInfo, error) {
	devices, err := m.ListCaptureDevices()
	if err != nil {
		return DeviceInfo{}, err
	}
	return matchAudioDevice(devices, "")
}
func (m pulseManager) DefaultPlaybackDevice() (DeviceInfo, error) {
	devices, err := m.ListPlaybackDevices()
	if err != nil {
		return DeviceInfo{}, err
	}
	return matchAudioDevice(devices, "")
}

func pulseDevices(kind DeviceKind) ([]DeviceInfo, error) {
	c, err := connectPulse()
	if err != nil {
		return nil, err
	}
	defer c.close()
	return c.devices(kind, "")
}

// A context and its event loop have a single owner. Enumeration uses a
// temporary connection, while opening a stream hands its connection to
// the queue worker. No shared client lock can stall both audio directions.
type pulseClient struct {
	loop, ctx uintptr
}

const pulseContextReady = 4

func connectPulse() (*pulseClient, error) {
	if err := loadPulse(); err != nil {
		return nil, err
	}
	c := &pulseClient{loop: pa.mainloopNew()}
	if c.loop == 0 {
		return nil, fmt.Errorf("voice/audio: cannot allocate PulseAudio mainloop")
	}
	c.ctx = pa.contextNew(pa.mainloopAPI(c.loop), "WeSpeak")
	if c.ctx == 0 {
		c.close()
		return nil, fmt.Errorf("voice/audio: cannot allocate PulseAudio context")
	}
	// Connect to the session's configured server. Do not spawn a daemon.
	const noAutospawn = 1
	if pa.contextConnect(c.ctx, 0, noAutospawn, 0) < 0 {
		err := c.failure("connect")
		c.close()
		return nil, err
	}
	if err := c.await(pa.contextState, c.ctx, pulseContextReady); err != nil {
		c.close()
		return nil, err
	}
	return c, nil
}

func (c *pulseClient) close() {
	if c.ctx != 0 {
		pa.contextDisconnect(c.ctx)
		pa.contextUnref(c.ctx)
	}
	pa.mainloopFree(c.loop)
}

func (c *pulseClient) failure(action string) error {
	return fmt.Errorf("voice/audio: PulseAudio %s: %s", action, pa.strerror(pa.contextErrno(c.ctx)))
}

func (c *pulseClient) poll() error {
	// Upper bound in microseconds. The worker wakes immediately on I/O,
	// and still checks for a stalled server if no events arrive.
	if pa.mainloopPrepare(c.loop, 50_000) < 0 || pa.mainloopPoll(c.loop) < 0 || pa.mainloopDispatch(c.loop) < 0 {
		return c.failure("mainloop")
	}
	if pa.contextState(c.ctx) > pulseContextReady {
		return c.failure("connection")
	}
	return nil
}

// Context, stream and operation states all progress from a lower initial
// value to the desired state, or a larger failure/cancellation value.
func (c *pulseClient) await(state func(uintptr) int32, handle uintptr, want int32) error {
	deadline := time.Now().Add(3 * time.Second)
	for {
		got := state(handle)
		if got == want {
			return nil
		}
		if got > want {
			return c.failure("initialization")
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("voice/audio: PulseAudio initialization timed out")
		}
		if err := c.poll(); err != nil {
			return err
		}
	}
}

func (c *pulseClient) query(op uintptr) error {
	if op == 0 {
		return c.failure("device query")
	}
	defer pa.opUnref(op)
	const operationDone = 1
	return c.await(pa.opState, op, operationDone)
}

// Only dispatch invokes these callbacks, synchronously. Key by the native
// context so no Go pointers have to be retained by libpulse.
var pulseQueries sync.Map

type pulseQuery struct {
	kind       DeviceKind
	defaultID  string
	explicitID string
	devices    []DeviceInfo
	failed     bool
}

func pulseServerCallback(ctx uintptr, info *pulseServerInfo, _ uintptr) {
	value, ok := pulseQueries.Load(ctx)
	if !ok {
		return
	}
	q := value.(*pulseQuery)
	if info == nil {
		q.failed = true
		return
	}
	if q.kind == DeviceKindCapture {
		q.defaultID = unix.BytePtrToString(info.source)
	} else {
		q.defaultID = unix.BytePtrToString(info.sink)
	}
}

func pulseDeviceCallback(ctx uintptr, info *pulseDeviceInfo, end int32, _ uintptr) {
	value, ok := pulseQueries.Load(ctx)
	if !ok {
		return
	}
	q := value.(*pulseQuery)
	if end < 0 {
		q.failed = true
	}
	if end != 0 || info == nil {
		return
	}
	id := unix.BytePtrToString(info.name)
	if id == "" {
		return
	}
	isDefault := id == q.defaultID
	// A system with no microphone may make the speaker monitor its default
	// source. Never offer desktop output as a mic or select it on recovery.
	// Only a caller that explicitly requested its exact ID can open it.
	if q.kind == DeviceKindCapture && (info.monitorOfSink != ^uint32(0) || strings.HasSuffix(id, ".monitor")) {
		if id != q.explicitID || strings.EqualFold(id, "default") {
			return
		}
		isDefault = false
	}
	name := unix.BytePtrToString(info.description)
	if name == "" {
		name = id
	}
	q.devices = append(q.devices, DeviceInfo{ID: id, Name: name, Kind: q.kind, IsDefault: isDefault})
}

func (c *pulseClient) devices(kind DeviceKind, requested string) ([]DeviceInfo, error) {
	q := &pulseQuery{kind: kind, explicitID: strings.TrimSpace(requested)}
	pulseQueries.Store(c.ctx, q)
	defer pulseQueries.Delete(c.ctx)
	if err := c.query(pa.serverInfo(c.ctx, pa.serverCallback, 0)); err != nil {
		return nil, err
	}
	if q.failed {
		return nil, c.failure("server info")
	}
	list := pa.sinks
	if kind == DeviceKindCapture {
		list = pa.sources
	}
	if err := c.query(list(c.ctx, pa.deviceCallback, 0)); err != nil {
		return nil, err
	}
	if q.failed {
		return nil, c.failure("device list")
	}
	return q.devices, nil
}
