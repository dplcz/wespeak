//go:build !android && !ios

package vlan

import (
	"errors"
	"net"
	"net/netip"
	"sync"
)

// P2PPacketConn abstracts a UDP socket so tests can inject mockNATRouter loopback endpoints.
type P2PPacketConn interface {
	ReadFromAddrPort(b []byte) (int, netip.AddrPort, error)
	WriteToAddrPort(b []byte, addr netip.AddrPort) (int, error)
	LocalAddrPort() netip.AddrPort
	SetDF(enabled bool) error
	Close() error
}

type udpPacketConn struct {
	conn      *net.UDPConn
	isV6      bool
	dualStack bool
}

func (u *udpPacketConn) ReadFromAddrPort(b []byte) (int, netip.AddrPort, error) {
	n, ap, err := u.conn.ReadFromUDPAddrPort(b)
	if err != nil {
		return 0, netip.AddrPort{}, err
	}
	if ap.Addr().Is4In6() {
		ap = netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
	}
	return n, ap, nil
}

func (u *udpPacketConn) WriteToAddrPort(b []byte, addr netip.AddrPort) (int, error) {
	ap := addr
	if u.isV6 && ap.Addr().Is4() {
		// Dual-stack IPv6 sockets accept IPv4-mapped IPv6 addresses.
		ap = netip.AddrPortFrom(netip.AddrFrom16(ap.Addr().As16()), ap.Port())
	}
	return u.conn.WriteToUDPAddrPort(b, ap)
}

func (u *udpPacketConn) LocalAddrPort() netip.AddrPort {
	return u.conn.LocalAddr().(*net.UDPAddr).AddrPort()
}

func (u *udpPacketConn) SetDF(enabled bool) error {
	return setUDPDontFragment(u.conn, u.isV6, enabled)
}

func (u *udpPacketConn) Close() error { return u.conn.Close() }

// P2PSocket owns the single dual-stack UDP socket (with dual-socket/udp4 fallback)
// and demultiplexes STUN, WVP1, WVL1, and WVS1 inbound frames without per-peer sockets.
type P2PSocket struct {
	conns []P2PPacketConn
	mu    sync.RWMutex

	onSTUN func(pkt []byte, from netip.AddrPort)
	onWVP1 func(pkt []byte, from netip.AddrPort)
	onWVL1 func(pkt []byte, from netip.AddrPort)
	onWVS1 func(pkt []byte, from netip.AddrPort)

	done chan struct{}
	wg   sync.WaitGroup
	once sync.Once
}

func tuneUDPBuffers(c *net.UDPConn) {
	// Best-effort larger OS buffers to avoid Windows default 64 KiB SO_RCVBUF drops on video IDR bursts.
	_ = c.SetReadBuffer(2 << 20)
	_ = c.SetWriteBuffer(1 << 20)
}

// OpenP2PSocket binds a single dual-stack UDP socket (Windows IPV6_V6ONLY=0 by default),
// falling back to udp4+udp6 or single udp4 if dual-stack is unavailable.
func OpenP2PSocket() (*P2PSocket, error) {
	if c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv6unspecified, Port: 0}); err == nil {
		tuneUDPBuffers(c)
		return NewP2PSocketFromConns(&udpPacketConn{conn: c, isV6: true, dualStack: true}), nil
	}
	var conns []P2PPacketConn
	if c4, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0}); err == nil {
		tuneUDPBuffers(c4)
		conns = append(conns, &udpPacketConn{conn: c4, isV6: false, dualStack: false})
	}
	if c6, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6unspecified, Port: 0}); err == nil {
		tuneUDPBuffers(c6)
		conns = append(conns, &udpPacketConn{conn: c6, isV6: true, dualStack: false})
	}
	if len(conns) == 0 {
		return nil, errors.New("p2p: failed to bind any UDP socket")
	}
	return NewP2PSocketFromConns(conns...), nil
}

// NewP2PSocketFromConns wraps one or more P2PPacketConns (used by mockNATRouter tests).
func NewP2PSocketFromConns(conns ...P2PPacketConn) *P2PSocket {
	return &P2PSocket{
		conns: append([]P2PPacketConn(nil), conns...),
		done:  make(chan struct{}),
	}
}

// SetHandlers registers zero-copy demux handlers before Start().
func (s *P2PSocket) SetHandlers(onSTUN, onWVP1, onWVL1, onWVS1 func(pkt []byte, from netip.AddrPort)) {
	s.mu.Lock()
	s.onSTUN = onSTUN
	s.onWVP1 = onWVP1
	s.onWVL1 = onWVL1
	s.onWVS1 = onWVS1
	s.mu.Unlock()
}

// LocalPort returns the primary bound UDP port.
func (s *P2PSocket) LocalPort() uint16 {
	if s == nil || len(s.conns) == 0 {
		return 0
	}
	return s.conns[0].LocalAddrPort().Port()
}

// SupportsIPv4 reports whether the socket can send and receive IPv4 UDP datagrams.
func (s *P2PSocket) SupportsIPv4() bool {
	if s == nil {
		return false
	}
	for _, c := range s.conns {
		if u, ok := c.(*udpPacketConn); ok {
			if !u.isV6 || u.dualStack {
				return true
			}
			continue
		}
		if c.LocalAddrPort().Addr().Unmap().Is4() {
			return true
		}
	}
	return false
}

// SupportsIPv6 reports whether the socket can send and receive IPv6 UDP datagrams.
func (s *P2PSocket) SupportsIPv6() bool {
	if s == nil {
		return false
	}
	for _, c := range s.conns {
		if u, ok := c.(*udpPacketConn); ok {
			if u.isV6 {
				return true
			}
			continue
		}
		if c.LocalAddrPort().Addr().Unmap().Is6() {
			return true
		}
	}
	return false
}

// Start spawns one reader goroutine per underlying socket (typically 1).
func (s *P2PSocket) Start() {
	for _, c := range s.conns {
		s.wg.Add(1)
		go s.readLoop(c)
	}
}

func (s *P2PSocket) readLoop(c P2PPacketConn) {
	defer s.wg.Done()
	var buf [2048]byte
	for {
		n, from, err := c.ReadFromAddrPort(buf[:])
		if err != nil {
			select {
			case <-s.done:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		pkt := buf[:n]
		if n < 4 {
			continue
		}
		s.mu.RLock()
		switch {
		case pkt[0] == 'W' && pkt[1] == 'V':
			switch {
			case pkt[2] == 'P' && pkt[3] == '1':
				fn := s.onWVP1
				s.mu.RUnlock()
				if fn != nil && n >= WVP1MinSize {
					fn(pkt, from)
				}
				continue
			case pkt[2] == 'L' && pkt[3] == '1':
				fn := s.onWVL1
				s.mu.RUnlock()
				if fn != nil && n >= MinFrameSize {
					fn(pkt, from)
				}
				continue
			case pkt[2] == 'S' && pkt[3] == '1':
				fn := s.onWVS1
				s.mu.RUnlock()
				if fn != nil && n >= WVP1MinWVS1Size {
					fn(pkt, from)
				}
				continue
			}
		case IsSTUNPacket(pkt):
			fn := s.onSTUN
			s.mu.RUnlock()
			if fn != nil {
				fn(pkt, from)
			}
			continue
		}
		s.mu.RUnlock()
		// Unknown datagrams are silently dropped with zero-byte reply.
	}
}

// WriteTo selects a compatible underlying socket and transmits pkt to dst.
func (s *P2PSocket) WriteTo(pkt []byte, dst netip.AddrPort) error {
	if s == nil || len(s.conns) == 0 {
		return errors.New("p2p: socket closed")
	}
	if len(s.conns) == 1 {
		_, err := s.conns[0].WriteToAddrPort(pkt, dst)
		return err
	}
	wantV6 := dst.Addr().Unmap().Is6()
	for _, c := range s.conns {
		localV6 := c.LocalAddrPort().Addr().Is6()
		if localV6 == wantV6 {
			_, err := c.WriteToAddrPort(pkt, dst)
			return err
		}
	}
	_, err := s.conns[0].WriteToAddrPort(pkt, dst)
	return err
}

// SetDF enables or disables Don't Fragment on underlying socket(s) for PLPMTUD probing.
func (s *P2PSocket) SetDF(enabled bool) error {
	var firstErr error
	for _, c := range s.conns {
		if err := c.SetDF(enabled); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Close closes all sockets and waits for reader goroutines to exit.
func (s *P2PSocket) Close() error {
	if s == nil {
		return nil
	}
	s.once.Do(func() {
		close(s.done)
		for _, c := range s.conns {
			_ = c.Close()
		}
		s.wg.Wait()
	})
	return nil
}
