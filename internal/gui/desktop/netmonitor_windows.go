//go:build windows

package desktop

import (
	"log"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapiDLL                 = windows.NewLazySystemDLL("iphlpapi.dll")
	procNotifyIpInterfaceChange = iphlpapiDLL.NewProc("NotifyIpInterfaceChange")
	procNotifyRouteChange2      = iphlpapiDLL.NewProc("NotifyRouteChange2")
	procCancelMibChangeNotify2  = iphlpapiDLL.NewProc("CancelMibChangeNotify2")
	procGetBestInterfaceEx      = iphlpapiDLL.NewProc("GetBestInterfaceEx")

	winNetCallbackOnce sync.Once
	winNetCallbackPtr  uintptr
	winNetCallbackMu   sync.RWMutex
	winNetTargets      = make(map[uint64]chan struct{})
	winNetNextID       atomic.Uint64
)

func ensureWinNetCallback() uintptr {
	winNetCallbackOnce.Do(func() {
		winNetCallbackPtr = syscall.NewCallback(winNetworkChangeCallback)
	})
	return winNetCallbackPtr
}

// winNetworkChangeCallback runs on a Windows iphlpapi thread-pool thread.
// Per Win32 contract, never call CancelMibChangeNotify2 or do blocking I/O here.
func winNetworkChangeCallback(_, _, _ uintptr) uintptr {
	winNetCallbackMu.RLock()
	for _, ch := range winNetTargets {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	winNetCallbackMu.RUnlock()
	return 0
}

// NetworkMonitor watches Windows IP interface and routing table changes via
// iphlpapi.dll (zero CGO) and calls onChange when the active session's egress
// route or local IP changes.
type NetworkMonitor struct {
	filter *networkChangeFilter

	mu          sync.Mutex
	started     bool
	closed      bool
	cbID        uint64
	ifaceHandle windows.Handle
	routeHandle windows.Handle
	stopCh      chan struct{}
	doneCh      chan struct{}
}

// NewNetworkMonitor constructs a Windows network-change monitor bound to the
// provided endpoint reader and reconnect callback.
func NewNetworkMonitor(getEndpoints func() (local, remote netip.Addr, ok bool), onChange func()) *NetworkMonitor {
	return &NetworkMonitor{
		filter: newNetworkChangeFilter(getEndpoints, probeWindowsRoute, onChange),
	}
}

// Start registers iphlpapi interface/route notifications and starts the debounce loop.
func (m *NetworkMonitor) Start() {
	m.mu.Lock()
	if m.started || m.closed {
		m.mu.Unlock()
		return
	}
	notifyCh := make(chan struct{}, 1)
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	cbID := winNetNextID.Add(1)

	winNetCallbackMu.Lock()
	winNetTargets[cbID] = notifyCh
	winNetCallbackMu.Unlock()

	cb := ensureWinNetCallback()
	var ifaceHandle, routeHandle windows.Handle
	r1, _, _ := procNotifyIpInterfaceChange.Call(
		uintptr(windows.AF_UNSPEC),
		cb,
		0,
		0,
		uintptr(unsafe.Pointer(&ifaceHandle)),
	)
	if r1 != 0 {
		ifaceHandle = 0
		log.Printf("ts3gui: NotifyIpInterfaceChange failed: %d", r1)
	}
	r2, _, _ := procNotifyRouteChange2.Call(
		uintptr(windows.AF_UNSPEC),
		cb,
		0,
		0,
		uintptr(unsafe.Pointer(&routeHandle)),
	)
	if r2 != 0 {
		routeHandle = 0
		log.Printf("ts3gui: NotifyRouteChange2 failed: %d", r2)
	}
	if ifaceHandle == 0 && routeHandle == 0 {
		winNetCallbackMu.Lock()
		delete(winNetTargets, cbID)
		winNetCallbackMu.Unlock()
		m.mu.Unlock()
		return
	}

	m.started = true
	m.cbID = cbID
	m.ifaceHandle = ifaceHandle
	m.routeHandle = routeHandle
	m.stopCh = stopCh
	m.doneCh = doneCh
	m.mu.Unlock()

	go m.loop(notifyCh, stopCh, doneCh)
}

// Close cancels OS notifications and waits for the debounce goroutine to exit.
func (m *NetworkMonitor) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	started := m.started
	cbID := m.cbID
	ifaceHandle := m.ifaceHandle
	routeHandle := m.routeHandle
	stopCh := m.stopCh
	doneCh := m.doneCh
	m.started = false
	m.cbID = 0
	m.ifaceHandle = 0
	m.routeHandle = 0
	m.stopCh = nil
	m.doneCh = nil
	m.mu.Unlock()

	if !started {
		return
	}
	// CancelMibChangeNotify2 waits for in-flight callbacks, so call it without
	// holding winNetCallbackMu to prevent deadlocks.
	if ifaceHandle != 0 {
		_, _, _ = procCancelMibChangeNotify2.Call(uintptr(ifaceHandle))
	}
	if routeHandle != 0 {
		_, _, _ = procCancelMibChangeNotify2.Call(uintptr(routeHandle))
	}

	winNetCallbackMu.Lock()
	delete(winNetTargets, cbID)
	winNetCallbackMu.Unlock()

	close(stopCh)
	<-doneCh
}

func (m *NetworkMonitor) loop(notifyCh <-chan struct{}, stopCh <-chan struct{}, doneCh chan struct{}) {
	defer close(doneCh)

	var (
		timer  *time.Timer
		timerC <-chan time.Time
	)
	for {
		select {
		case <-stopCh:
			if timer != nil {
				timer.Stop()
			}
			return
		case <-notifyCh:
			if timer != nil {
				timer.Stop()
			}
			timer = time.NewTimer(defaultNetworkDebounce)
			timerC = timer.C
		case <-timerC:
			timer = nil
			timerC = nil
			m.filter.evaluate()
		}
	}
}

func probeWindowsRoute(remote netip.Addr) routeProbe {
	remote = remote.Unmap()
	localIP, ok := resolveRouteLocalIP(remote)
	if !ok {
		return routeProbe{}
	}
	ifIndex, _ := bestWindowsInterfaceIndex(remote)
	return routeProbe{
		localIP: localIP,
		ifIndex: ifIndex,
		ok:      true,
	}
}

func bestWindowsInterfaceIndex(remote netip.Addr) (uint32, bool) {
	remote = remote.Unmap()
	var ifIdx uint32
	if remote.Is4() {
		raw := windows.RawSockaddrInet4{
			Family: windows.AF_INET,
			Addr:   remote.As4(),
		}
		ret, _, _ := procGetBestInterfaceEx.Call(
			uintptr(unsafe.Pointer(&raw)),
			uintptr(unsafe.Pointer(&ifIdx)),
		)
		return ifIdx, ret == 0 && ifIdx != 0
	}
	if remote.Is6() {
		raw := windows.RawSockaddrInet6{
			Family: windows.AF_INET6,
			Addr:   remote.As16(),
		}
		if z := remote.Zone(); z != "" {
			if scope, err := strconv.ParseUint(z, 10, 32); err == nil {
				raw.Scope_id = uint32(scope)
			} else if iface, err := net.InterfaceByName(z); err == nil {
				raw.Scope_id = uint32(iface.Index)
			}
		}
		ret, _, _ := procGetBestInterfaceEx.Call(
			uintptr(unsafe.Pointer(&raw)),
			uintptr(unsafe.Pointer(&ifIdx)),
		)
		return ifIdx, ret == 0 && ifIdx != 0
	}
	return 0, false
}
