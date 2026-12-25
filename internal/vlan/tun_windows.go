//go:build windows && experimental_vlan && (amd64 || arm64)

package vlan

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wintunRingCapacity      = 0x400000 // 4 MiB ring buffer
	wintunTunnelType        = "Wintun"
	wintunMaxAdapterNameLen = 127
	ipHelperScopeLevelCount = 16
	ipDadStatePreferred     = 4
	ipInfiniteLifetime      = 0xFFFFFFFF
	tunInterfaceMetric      = 256
	// Windows 10/11 TCP/IP rejects SetIpInterfaceEntry(AF_INET) with NlMtu < 576 (ERROR_INVALID_PARAMETER).
	windowsMinIPv4MTU = 576
)

var (
	modIPHlpAPI                         = windows.NewLazySystemDLL("iphlpapi.dll")
	procInitializeUnicastIPAddressEntry = modIPHlpAPI.NewProc("InitializeUnicastIpAddressEntry")
	procCreateUnicastIPAddressEntry     = modIPHlpAPI.NewProc("CreateUnicastIpAddressEntry")
	procDeleteUnicastIPAddressEntry     = modIPHlpAPI.NewProc("DeleteUnicastIpAddressEntry")
	procGetIPInterfaceEntry             = modIPHlpAPI.NewProc("GetIpInterfaceEntry")
	procSetIPInterfaceEntry             = modIPHlpAPI.NewProc("SetIpInterfaceEntry")

	modNtdll          = windows.NewLazySystemDLL("ntdll.dll")
	procRtlMoveMemory = modNtdll.NewProc("RtlMoveMemory")
)

func copyFromUnmanaged(dst []byte, src uintptr, n int) {
	if n <= 0 || src == 0 {
		return
	}
	_, _, _ = procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&dst[0])), src, uintptr(n))
}

func copyToUnmanaged(dst uintptr, src []byte) {
	if len(src) == 0 || dst == 0 {
		return
	}
	_, _, _ = procRtlMoveMemory.Call(dst, uintptr(unsafe.Pointer(&src[0])), uintptr(len(src)))
}

// mibUnicastIPAddressRow matches Windows netioapi.h MIB_UNICASTIPADDRESS_ROW on amd64/arm64 (80 bytes).
type mibUnicastIPAddressRow struct {
	Address            [28]byte
	InterfaceLUID      uint64
	InterfaceIndex     uint32
	PrefixOrigin       int32
	SuffixOrigin       int32
	ValidLifetime      uint32
	PreferredLifetime  uint32
	OnLinkPrefixLength uint8
	SkipAsSource       uint8
	DadState           int32
	ScopeID            uint32
	CreationTimeStamp  int64
}

// mibIPInterfaceRow matches Windows netioapi.h MIB_IPINTERFACE_ROW on amd64/arm64 (176 bytes).
type mibIPInterfaceRow struct {
	Family                               uint16
	InterfaceLUID                        uint64
	InterfaceIndex                       uint32
	MaxReassemblySize                    uint32
	InterfaceIdentifier                  uint64
	MinRouterAdvertisementInterval       uint32
	MaxRouterAdvertisementInterval       uint32
	AdvertisingEnabled                   uint8
	ForwardingEnabled                    uint8
	WeakHostSend                         uint8
	WeakHostReceive                      uint8
	UseAutomaticMetric                   uint8
	UseNeighborUnreachabilityDetection   uint8
	ManagedAddressConfigurationSupported uint8
	OtherStatefulConfigurationSupported  uint8
	AdvertiseDefaultRoute                uint8
	RouterDiscoveryBehavior              int32
	DadTransmits                         uint32
	BaseReachableTime                    uint32
	RetransmitTime                       uint32
	PathMTUDiscoveryTimeout              uint32
	LinkLocalAddressBehavior             int32
	LinkLocalAddressTimeout              uint32
	ZoneIndices                          [ipHelperScopeLevelCount]uint32
	SitePrefixLength                     uint32
	Metric                               uint32
	NlMTU                                uint32
	Connected                            uint8
	SupportsWakeUpPatterns               uint8
	SupportsNeighborDiscovery            uint8
	SupportsRouterDiscovery              uint8
	ReachableTime                        uint32
	TransmitOffload                      uint32
	ReceiveOffload                       uint32
	DisableDefaultRoutes                 uint8
}

// TUNSupported reports that this binary includes Windows Wintun L3 TUN support.
func TUNSupported() bool { return true }

type wintunDevice struct {
	name      string
	lib       *wintunLib
	adapter   uintptr
	luid      uint64
	session   uintptr
	readEvent windows.Handle
	stopEvent windows.Handle
	onLog     func(format string, args ...any)

	closeMu sync.RWMutex
	closed  atomic.Bool
	readers sync.WaitGroup

	ioMu          sync.Mutex
	activeAddrRow *mibUnicastIPAddressRow
	closeOnce     sync.Once
}

func clampWindowsIPv4MTU(mtu int) int {
	if mtu < windowsMinIPv4MTU {
		return windowsMinIPv4MTU
	}
	return mtu
}

func deterministicAdapterGUID(name string) windows.GUID {
	sum := sha256.Sum256([]byte("wespeak-vlan-wintun:" + name))
	var g windows.GUID
	g.Data1 = binary.LittleEndian.Uint32(sum[0:4])
	g.Data2 = binary.LittleEndian.Uint16(sum[4:6])
	g.Data3 = (binary.LittleEndian.Uint16(sum[6:8]) & 0x0FFF) | 0x4000
	copy(g.Data4[:], sum[8:16])
	g.Data4[0] = (g.Data4[0] & 0x3F) | 0x80
	return g
}

// OpenTUN verifies elevation and wintun.dll trust, then creates an ephemeral Wintun L3 adapter.
func OpenTUN(cfg TUNConfig) (TUNDevice, error) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return nil, ErrTUNRequiresAdmin
	}
	cfg.applyDefaults(DefaultMTU, false, false)
	if len(cfg.AdapterName) > wintunMaxAdapterNameLen {
		return nil, fmt.Errorf("vlan: TUN adapter name %q exceeds %d characters", cfg.AdapterName, wintunMaxAdapterNameLen)
	}

	lib, err := loadWintun(cfg)
	if err != nil {
		return nil, err
	}

	guid := deterministicAdapterGUID(cfg.AdapterName)
	adapter, err := lib.create(cfg.AdapterName, wintunTunnelType, &guid)
	if err != nil {
		_ = lib.close()
		return nil, fmt.Errorf("vlan: create Wintun adapter %q: %w", cfg.AdapterName, err)
	}

	luid := lib.adapterLUID(adapter)
	session, err := lib.startSessionHandle(adapter, wintunRingCapacity)
	if err != nil {
		lib.closeAdapterHandle(adapter)
		_ = lib.close()
		return nil, fmt.Errorf("vlan: start Wintun session: %w", err)
	}

	readEvent := lib.readWaitEvent(session)
	if readEvent == 0 || readEvent == windows.InvalidHandle {
		lib.endSessionHandle(session)
		lib.closeAdapterHandle(adapter)
		_ = lib.close()
		return nil, errors.New("vlan: WintunGetReadWaitEvent returned invalid handle")
	}

	stopEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		lib.endSessionHandle(session)
		lib.closeAdapterHandle(adapter)
		_ = lib.close()
		return nil, fmt.Errorf("vlan: CreateEvent(stop): %w", err)
	}

	if cfg.OnLog != nil {
		ver := lib.runningDriverVersion()
		cfg.OnLog("[vlan-tun] opened Wintun adapter=%q driver=%d.%d dll=%s", cfg.AdapterName, ver>>16, ver&0xFFFF, lib.path)
	}

	return &wintunDevice{
		name:      cfg.AdapterName,
		lib:       lib,
		adapter:   adapter,
		luid:      luid,
		session:   session,
		readEvent: readEvent,
		stopEvent: stopEvent,
		onLog:     cfg.OnLog,
	}, nil
}

func (d *wintunDevice) Name() string { return d.name }

func (d *wintunDevice) ConfigureIPv4(prefix netip.Prefix, mtu int) error {
	if !prefix.IsValid() || !prefix.Addr().Is4() {
		return fmt.Errorf("vlan: invalid IPv4 prefix %q", prefix)
	}
	if mtu < MinTUNMTU || mtu > FragMTU {
		return fmt.Errorf("vlan: MTU %d out of [%d, %d]", mtu, MinTUNMTU, FragMTU)
	}

	d.ioMu.Lock()
	defer d.ioMu.Unlock()
	if d.closed.Load() {
		return io.EOF
	}

	if d.activeAddrRow != nil {
		deleteUnicastIP(d.activeAddrRow)
		d.activeAddrRow = nil
	}

	var row mibUnicastIPAddressRow
	_, _, _ = procInitializeUnicastIPAddressEntry.Call(uintptr(unsafe.Pointer(&row)))
	row.InterfaceLUID = d.luid
	binary.LittleEndian.PutUint16(row.Address[0:2], windows.AF_INET)
	ip4 := prefix.Addr().As4()
	copy(row.Address[4:8], ip4[:])
	row.OnLinkPrefixLength = uint8(prefix.Bits())
	row.ValidLifetime = ipInfiniteLifetime
	row.PreferredLifetime = ipInfiniteLifetime
	row.DadState = ipDadStatePreferred

	r1, _, _ := procCreateUnicastIPAddressEntry.Call(uintptr(unsafe.Pointer(&row)))
	if r1 != 0 {
		if syscall.Errno(r1) == windows.ERROR_OBJECT_ALREADY_EXISTS {
			deleteUnicastIP(&row)
			r1, _, _ = procCreateUnicastIPAddressEntry.Call(uintptr(unsafe.Pointer(&row)))
		}
		if r1 != 0 {
			return fmt.Errorf("CreateUnicastIpAddressEntry(%s): %w", prefix, syscall.Errno(r1))
		}
	}
	rowCopy := row
	d.activeAddrRow = &rowCopy

	var ifRow mibIPInterfaceRow
	ifRow.Family = windows.AF_INET
	ifRow.InterfaceLUID = d.luid
	r1, _, _ = procGetIPInterfaceEntry.Call(uintptr(unsafe.Pointer(&ifRow)))
	if r1 != 0 {
		return fmt.Errorf("GetIpInterfaceEntry(AF_INET): %w", syscall.Errno(r1))
	}
	osMTU := clampWindowsIPv4MTU(mtu)
	if osMTU != mtu && d.onLog != nil {
		d.onLog("[vlan-tun] WARNING: Windows TCPIP.SYS enforces IPv4 NlMtu >= %d and may ignore peer TCP MSS < 536; setting OS MTU=%d while bridge enforces mtu=%d / TCP MSS clamp=%d (packets 441..576B will be dropped as oversized; prefer -mtu 1280 -allow-frag=true or -mtu 576 -allow-frag=true)",
			windowsMinIPv4MTU, osMTU, mtu, max(mtu-60, 216))
	}
	// Windows rejects SetIpInterfaceEntry on AF_INET if SitePrefixLength > 32 or NlMtu < 576.
	ifRow.SitePrefixLength = 0
	ifRow.UseAutomaticMetric = 0
	ifRow.Metric = tunInterfaceMetric
	ifRow.NlMTU = uint32(osMTU)
	r1, _, _ = procSetIPInterfaceEntry.Call(uintptr(unsafe.Pointer(&ifRow)))
	if r1 != 0 {
		return fmt.Errorf("SetIpInterfaceEntry(osMtu=%d, reqMtu=%d): %w", osMTU, mtu, syscall.Errno(r1))
	}
	return nil
}

func deleteUnicastIP(row *mibUnicastIPAddressRow) {
	if row == nil {
		return
	}
	_, _, _ = procDeleteUnicastIPAddressEntry.Call(uintptr(unsafe.Pointer(row)))
}

func (d *wintunDevice) ReadPacket(buf []byte) (int, error) {
	d.closeMu.RLock()
	if d.closed.Load() {
		d.closeMu.RUnlock()
		return 0, io.EOF
	}
	d.readers.Add(1)
	d.closeMu.RUnlock()
	defer d.readers.Done()

	waitHandles := []windows.Handle{d.readEvent, d.stopEvent}
	for {
		if d.closed.Load() {
			return 0, io.EOF
		}
		pktPtr, pktSize, err := d.lib.recvPacket(d.session)
		if pktPtr != 0 {
			size := int(pktSize)
			if size > 0 && size <= len(buf) {
				copyFromUnmanaged(buf[:size], pktPtr, size)
				d.lib.releasePacket(d.session, pktPtr)
				return size, nil
			}
			d.lib.releasePacket(d.session, pktPtr)
			continue
		}
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			ev, werr := windows.WaitForMultipleObjects(waitHandles, false, windows.INFINITE)
			if werr != nil {
				if d.closed.Load() {
					return 0, io.EOF
				}
				return 0, werr
			}
			if ev == windows.WAIT_OBJECT_0+1 || d.closed.Load() {
				return 0, io.EOF
			}
			continue
		}
		if d.closed.Load() {
			return 0, io.EOF
		}
		return 0, err
	}
}

func (d *wintunDevice) WritePacket(pkt []byte) error {
	if len(pkt) == 0 {
		return nil
	}
	d.ioMu.Lock()
	defer d.ioMu.Unlock()
	if d.closed.Load() {
		return io.EOF
	}
	pktPtr, err := d.lib.allocSendPacket(d.session, uint32(len(pkt)))
	if err != nil {
		return err
	}
	copyToUnmanaged(pktPtr, pkt)
	d.lib.submitSendPacket(d.session, pktPtr)
	return nil
}

func (d *wintunDevice) Close() error {
	d.closeOnce.Do(func() {
		d.closeMu.Lock()
		d.closed.Store(true)
		_ = windows.SetEvent(d.stopEvent)
		d.closeMu.Unlock()

		// Wait until ReadPacket exits WaitForMultipleObjects and stops touching session/readEvent.
		d.readers.Wait()

		d.ioMu.Lock()
		if d.activeAddrRow != nil {
			deleteUnicastIP(d.activeAddrRow)
			d.activeAddrRow = nil
		}
		if d.session != 0 {
			d.lib.endSessionHandle(d.session)
			d.session = 0
		}
		if d.adapter != 0 {
			d.lib.closeAdapterHandle(d.adapter)
			d.adapter = 0
		}
		if d.stopEvent != 0 {
			_ = windows.CloseHandle(d.stopEvent)
			d.stopEvent = 0
		}
		_ = d.lib.close()
		d.ioMu.Unlock()
	})
	return nil
}
