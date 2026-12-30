package transport

import (
	"context"
	"net"
	"net/netip"
	"time"
)

type migrateOptions struct {
	cmdDelay     time.Duration
	rebindDelay  time.Duration
	retryPingAt  time.Duration
	totalTimeout time.Duration
	pollInterval time.Duration
	forceRebind  bool
}

func defaultMigrateOptions() migrateOptions {
	return migrateOptions{
		cmdDelay:     250 * time.Millisecond,
		rebindDelay:  600 * time.Millisecond,
		retryPingAt:  1100 * time.Millisecond,
		totalTimeout: 1800 * time.Millisecond,
		pollInterval: 30 * time.Millisecond,
	}
}

func normalizeAddrPort(ap netip.AddrPort) netip.AddrPort {
	if !ap.IsValid() {
		return ap
	}
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}

func sameUDPPeer(a, b netip.AddrPort) bool {
	if a.Port() != b.Port() {
		return false
	}
	aa, ba := a.Addr().Unmap(), b.Addr().Unmap()
	if aa.WithZone("") != ba.WithZone("") {
		return false
	}
	if az, bz := aa.Zone(), ba.Zone(); az != "" && bz != "" && az != bz {
		return false
	}
	return true
}

func openUnconnectedUDP(remote netip.AddrPort) (*net.UDPConn, error) {
	network := "udp4"
	if remote.IsValid() && remote.Addr().Unmap().Is6() {
		network = "udp6"
	}
	conn, err := net.ListenUDP(network, nil)
	if err != nil {
		return nil, err
	}
	// Best-effort larger OS buffers to avoid Windows default 64 KiB SO_RCVBUF drops on Whisper bursts.
	_ = conn.SetReadBuffer(2 << 20)
	_ = conn.SetWriteBuffer(1 << 20)
	return conn, nil
}

// probeRouteLocalIP asks the OS routing table which local source IP would be
// chosen to reach remote without sending any packets on the wire.
func probeRouteLocalIP(remote netip.AddrPort) netip.Addr {
	if !remote.IsValid() {
		return netip.Addr{}
	}
	addr := remote.Addr().Unmap()
	dst := &net.UDPAddr{
		IP:   addr.AsSlice(),
		Port: int(remote.Port()),
		Zone: addr.Zone(),
	}
	conn, err := net.DialUDP("udp", nil, dst)
	if err != nil {
		return netip.Addr{}
	}
	defer conn.Close()
	la, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || la == nil {
		return netip.Addr{}
	}
	ip, ok := netip.AddrFromSlice(la.IP)
	if !ok {
		return netip.Addr{}
	}
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsUnspecified() {
		return netip.Addr{}
	}
	return ip
}

func (c *Client) rebindSocket() error {
	c.mu.Lock()
	remote := c.remoteAddrPort
	if c.closed || c.disconnecting {
		c.mu.Unlock()
		return ErrConnectionClosed
	}
	c.mu.Unlock()

	newConn, err := openUnconnectedUDP(remote)
	if err != nil {
		return err
	}

	c.mu.Lock()
	if c.closed || c.disconnecting {
		c.mu.Unlock()
		_ = newConn.Close()
		return ErrConnectionClosed
	}
	oldConn := c.conn
	c.conn = newConn
	c.sockGen++
	c.mu.Unlock()

	if oldConn != nil {
		_ = oldConn.Close()
	}
	return nil
}

// MigrateSession probes whether the server continues the existing TS3 session
// (same CId and crypto keys) across a network transition. It first probes on
// the existing unconnected wildcard UDP socket (Ping, then EAX-encrypted
// setconnectioninfo), and if needed rebinds a fresh unconnected UDP socket
// before probing again. Returns nil once any valid S2C packet arrives after
// the probe starts, or ErrMigrationFailed if no response arrives in time.
func (c *Client) MigrateSession(ctx context.Context) error {
	return c.migrateSessionWithOptions(ctx, defaultMigrateOptions())
}

func (c *Client) migrateSessionWithOptions(ctx context.Context, opts migrateOptions) error {
	c.mu.Lock()
	if c.closed || c.disconnecting || !c.connected {
		c.mu.Unlock()
		return ErrConnectionClosed
	}
	seqBefore := c.serverPacketSeq
	cid := c.clientID
	remote := c.remoteAddrPort
	c.mu.Unlock()

	start := time.Now()
	deadline := start.Add(opts.totalTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}

	hasMigratedReply := func() bool {
		c.mu.Lock()
		ok := c.serverPacketSeq > seqBefore
		c.mu.Unlock()
		return ok
	}

	var (
		rebound       bool
		sentCmdPhase1 bool
		sentCmdPhase2 bool
		sentRetryPing bool
	)

	doRebind := func() error {
		if rebound {
			return nil
		}
		if err := c.rebindSocket(); err != nil {
			return err
		}
		rebound = true
		if err := c.sendPing(); err == nil {
			// Also send an EAX-encrypted Command on the new socket in case the server
			// only updates client endpoint mappings for encrypted authenticated frames.
			if cerr := c.sendConnectionInfo(); cerr == nil {
				sentCmdPhase2 = true
			}
		}
		return nil
	}

	if opts.forceRebind {
		if err := doRebind(); err != nil {
			return ErrMigrationFailed
		}
	} else {
		// Phase 1: probe on the existing unconnected wildcard socket first.
		if err := c.sendPing(); err != nil {
			// Existing socket errored on write; jump straight to Phase 2 rebind.
			if rerr := doRebind(); rerr != nil && c.cfg.DebugPackets {
				c.cfg.Logger.Printf("[net] socket rebind failed: %v", rerr)
			}
		}
	}

	ticker := time.NewTicker(opts.pollInterval)
	defer ticker.Stop()

	for {
		if hasMigratedReply() {
			localIP := probeRouteLocalIP(remote)
			if localIP.IsValid() {
				c.mu.Lock()
				c.localIP = localIP
				c.mu.Unlock()
			}
			c.cfg.Logger.Printf("[net] session migrated seamlessly (cid=%d, local=%s, rebound=%v)", cid, localIP, rebound)
			return nil
		}

		c.mu.Lock()
		closed := c.closed || c.disconnecting
		c.mu.Unlock()
		if closed {
			return ErrConnectionClosed
		}

		now := time.Now()
		if !now.Before(deadline) {
			return ErrMigrationFailed
		}

		elapsed := now.Sub(start)
		if !rebound && !sentCmdPhase1 && elapsed >= opts.cmdDelay {
			sentCmdPhase1 = true
			if err := c.sendConnectionInfo(); err != nil {
				if rerr := doRebind(); rerr != nil && c.cfg.DebugPackets {
					c.cfg.Logger.Printf("[net] socket rebind failed: %v", rerr)
				}
			}
		}
		if !rebound && elapsed >= opts.rebindDelay {
			if rerr := doRebind(); rerr != nil && c.cfg.DebugPackets {
				c.cfg.Logger.Printf("[net] socket rebind failed: %v", rerr)
			}
		}
		if rebound && !sentRetryPing && elapsed >= opts.retryPingAt {
			sentRetryPing = true
			_ = c.sendPing()
			if !sentCmdPhase2 {
				sentCmdPhase2 = true
				_ = c.sendConnectionInfo()
			}
		}

		select {
		case <-c.stopCh:
			return ErrConnectionClosed
		case <-ctx.Done():
			if hasMigratedReply() {
				continue
			}
			return ErrMigrationFailed
		case <-ticker.C:
		}
	}
}
