//go:build linux && !android && !ohos && (amd64 || arm64)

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

const (
	pulseContextReady = 4
	pulseInitTimeout  = 8 * time.Second
)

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
	if err := c.await("context", "context", pa.contextState, c.ctx, pulseContextReady); err != nil {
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

func pulseStateLabel(stateKind string, state int32) string {
	switch stateKind {
	case "context":
		switch state {
		case 0:
			return "UNCONNECTED(0)"
		case 1:
			return "CONNECTING(1)"
		case 2:
			return "AUTHORIZING(2)"
		case 3:
			return "SETTING_NAME(3)"
		case 4:
			return "READY(4)"
		case 5:
			return "FAILED(5)"
		case 6:
			return "TERMINATED(6)"
		}
	case "operation":
		switch state {
		case 0:
			return "RUNNING(0)"
		case 1:
			return "DONE(1)"
		case 2:
			return "CANCELLED(2)"
		}
	case "stream":
		switch state {
		case 0:
			return "UNCONNECTED(0)"
		case 1:
			return "CREATING(1)"
		case 2:
			return "READY(2)"
		case 3:
			return "FAILED(3)"
		case 4:
			return "TERMINATED(4)"
		}
	}
	return fmt.Sprintf("UNKNOWN(%d)", state)
}

func awaitPulseState(stage, stateKind string, timeout time.Duration, state func() int32, want int32, poll func() error, diag func() string) error {
	start := time.Now()
	deadline := start.Add(timeout)
	for {
		got := state()
		if got == want {
			return nil
		}
		if got > want {
			return fmt.Errorf("voice/audio: PulseAudio %s failed (state=%s, want=%s%s)", stage, pulseStateLabel(stateKind, got), pulseStateLabel(stateKind, want), diag())
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("voice/audio: PulseAudio %s timed out after %s (state=%s, want=%s%s)", stage, time.Since(start).Round(time.Millisecond), pulseStateLabel(stateKind, got), pulseStateLabel(stateKind, want), diag())
		}
		if err := poll(); err != nil {
			return fmt.Errorf("voice/audio: PulseAudio %s failed while waiting (state=%s, want=%s%s): %w", stage, pulseStateLabel(stateKind, state()), pulseStateLabel(stateKind, want), diag(), err)
		}
	}
}

func (c *pulseClient) stateDiag(stateKind string) string {
	errMsg := pa.strerror(pa.contextErrno(c.ctx))
	if stateKind == "context" {
		return fmt.Sprintf(", err=%s", errMsg)
	}
	return fmt.Sprintf(", ctx=%s, err=%s", pulseStateLabel("context", pa.contextState(c.ctx)), errMsg)
}

// Context, stream and operation states all progress from a lower initial
// value to the desired state, or a larger failure/cancellation value.
func (c *pulseClient) await(stage, stateKind string, state func(uintptr) int32, handle uintptr, want int32) error {
	return awaitPulseState(
		stage,
		stateKind,
		pulseInitTimeout,
		func() int32 { return state(handle) },
		want,
		c.poll,
		func() string { return c.stateDiag(stateKind) },
	)
}

func (c *pulseClient) query(stage string, op uintptr) error {
	if op == 0 {
		return c.failure(stage + " query")
	}
	defer pa.opUnref(op)
	const operationDone = 1
	return c.await(stage, "operation", pa.opState, op, operationDone)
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
	if err := c.query("server info", pa.serverInfo(c.ctx, pa.serverCallback, 0)); err != nil {
		return nil, err
	}
	if q.failed {
		return nil, c.failure("server info")
	}
	listStage, list := "sink list", pa.sinks
	if kind == DeviceKindCapture {
		listStage, list = "source list", pa.sources
	}
	if err := c.query(listStage, list(c.ctx, pa.deviceCallback, 0)); err != nil {
		return nil, err
	}
	if q.failed {
		return nil, c.failure("device list")
	}
	return q.devices, nil
}
