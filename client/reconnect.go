package client

import (
	"context"
	"errors"
	"time"

	"ts3client/protocol"
)

var errNetworkChanged = errors.New("ts3client: network changed")

// TriggerNetworkReconnect forces an immediate reconnect when the OS reports a
// primary network transition (e.g. Wi-Fi to cellular). No-op when closed,
// voluntarily disconnected, auto-reconnect disabled, or idle/disconnected.
func (c *Client) TriggerNetworkReconnect() {
	c.mu.Lock()
	if c.closed || c.voluntaryDisc || !c.cfg.Reconnect.isEnabled() {
		c.mu.Unlock()
		return
	}
	if c.reconnecting {
		select {
		case c.reconnectNowCh <- struct{}{}:
		default:
		}
		c.mu.Unlock()
		return
	}
	if c.state != StateConnected || c.tr == nil {
		c.mu.Unlock()
		return
	}
	gen := c.sessionGen
	c.mu.Unlock()

	go c.handleTransportLost(gen, protocol.ReasonLostConnection, "network changed", "", nil, errNetworkChanged)
}

// HandleNetworkChange attempts to migrate the active UDP session seamlessly
// (preserving the existing CId and crypto session keys) when the OS network
// route changes. Only if migration probes receive no valid server response
// does it fall back to an immediate reconnect.
func (c *Client) HandleNetworkChange() {
	c.mu.Lock()
	if c.closed || c.voluntaryDisc || !c.cfg.Reconnect.isEnabled() {
		c.mu.Unlock()
		return
	}
	if c.reconnecting {
		select {
		case c.reconnectNowCh <- struct{}{}:
		default:
		}
		c.mu.Unlock()
		return
	}
	if c.state != StateConnected || c.tr == nil || c.migrating {
		c.mu.Unlock()
		return
	}
	c.migrating = true
	gen := c.sessionGen
	tr := c.tr
	c.wg.Add(1)
	c.mu.Unlock()

	go func() {
		defer c.wg.Done()
		defer func() {
			c.mu.Lock()
			c.migrating = false
			c.mu.Unlock()
		}()
		probeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := tr.MigrateSession(probeCtx); err == nil {
			return
		}
		c.handleTransportLost(gen, protocol.ReasonLostConnection, "network changed", "", nil, errNetworkChanged)
	}()
}

func (c *Client) shouldReconnect(reason protocol.Reason) bool {
	if !c.cfg.Reconnect.isEnabled() {
		return false
	}
	switch reason {
	case protocol.ReasonKickServerBan, protocol.ReasonClientdisconnect:
		return false
	case protocol.ReasonKickServer:
		return c.cfg.Reconnect.ReconnectOnKick
	default:
		// Network errors, keepalive timeouts, ReasonLostConnection, ReasonServerstop,
		// and ReasonClientdisconnectServerShutdown are eligible for backoff reconnect.
		return true
	}
}

// handleTransportLost cleans up a lost session generation and optionally starts exponential backoff reconnect.
// Always called in its own goroutine (never synchronously from transport's readLoop/backgroundLoop).
func (c *Client) handleTransportLost(gen uint64, reason protocol.Reason, reasonMsg, invokerName string, banTime *time.Duration, cause error) {
	c.mu.Lock()
	if c.closed || c.voluntaryDisc || c.sessionGen != gen {
		c.mu.Unlock()
		return
	}
	// If we are still inside connectOnce (initial connect or a reconnect attempt), abort it
	// directly instead of spawning a competing reconnectLoop.
	if c.connectLostCh != nil {
		lostCh := c.connectLostCh
		c.connectLostCh = nil
		c.sessionGen++
		tr := c.tr
		c.tr = nil
		c.mu.Unlock()
		select {
		case lostCh <- cause:
		default:
		}
		if tr != nil {
			_ = tr.Close()
		}
		return
	}

	// Snapshot the channel we occupied before disconnecting so auto-reconnect returns to it.
	if c.state == StateConnected {
		if me, ok := c.book.OwnClient(); ok && me.Channel != 0 {
			c.lastChannelID = me.Channel
		}
	}

	// Advance sessionGen immediately so duplicate signals (e.g. kick + socket close) are ignored.
	c.sessionGen++
	tr := c.tr
	c.tr = nil
	willReconnect := c.shouldReconnect(reason)
	if willReconnect && c.reconnecting {
		// Another reconnect loop is already active.
		c.mu.Unlock()
		c.notifyVLANDisconnected()
		if tr != nil {
			_ = tr.Close()
		}
		return
	}
	if willReconnect {
		c.reconnecting = true
	}
	c.mu.Unlock()
	c.notifyVLANDisconnected()
	c.mu.Lock()
	c.mu.Unlock()

	if c.voice != nil {
		c.voice.DetachSession(false)
	}
	if tr != nil {
		_ = tr.Close()
	}

	c.bus.publish(DisconnectedEvent{
		BaseEvent:     nowBase(),
		Reason:        reason,
		ReasonMessage: reasonMsg,
		InvokerName:   invokerName,
		BanTime:       banTime,
		Err:           cause,
		Voluntary:     false,
		WillReconnect: willReconnect,
	})

	if !willReconnect {
		c.setState(StateDisconnected, cause)
		return
	}

	c.setState(StateReconnecting, cause)
	c.wg.Add(1)
	go c.reconnectLoop(cause)
}

func (c *Client) reconnectLoop(initialErr error) {
	defer c.wg.Done()
	defer func() {
		c.mu.Lock()
		c.reconnecting = false
		c.mu.Unlock()
	}()

	delay := c.cfg.Reconnect.InitialBackoff
	lastErr := initialErr

	for attempt := 1; ; attempt++ {
		if c.cfg.Reconnect.MaxRetries > 0 && attempt > c.cfg.Reconnect.MaxRetries {
			c.cfg.Logger.Printf("[client] reconnect exhausted after %d attempts (last err: %v)", c.cfg.Reconnect.MaxRetries, lastErr)
			c.setState(StateDisconnected, lastErr)
			return
		}

		c.bus.publish(ReconnectingEvent{
			BaseEvent: nowBase(),
			Attempt:   attempt,
			Delay:     delay,
			Err:       lastErr,
		})

		waitDelay := delay
		if errors.Is(initialErr, errNetworkChanged) && attempt == 1 {
			waitDelay = 0
		}
		timer := time.NewTimer(waitDelay)
		select {
		case <-c.stopCh:
			timer.Stop()
			return
		case <-c.reconnectNowCh:
			timer.Stop()
			delay = c.cfg.Reconnect.InitialBackoff
		case <-timer.C:
		}

		c.mu.Lock()
		if c.closed || c.voluntaryDisc {
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()

		attemptCtx, cancel := context.WithTimeout(context.Background(), c.cfg.ConnectTimeout+c.cfg.ChannelListTimeout)
		stopWatch := make(chan struct{})
		go func() {
			select {
			case <-c.stopCh:
				cancel()
			case <-stopWatch:
			}
		}()

		err := c.connectOnce(attemptCtx, true)
		close(stopWatch)
		cancel()

		if err == nil {
			c.cfg.Logger.Printf("[client] reconnected on attempt %d", attempt)
			return
		}
		var quitErr *HostMessageQuitError
		if errors.As(err, &quitErr) {
			c.bus.publish(DisconnectedEvent{
				BaseEvent:       nowBase(),
				Reason:          protocol.ReasonClientdisconnect,
				ReasonMessage:   quitErr.HostMessage,
				ServerName:      quitErr.ServerName,
				HostMessageQuit: true,
				Err:             quitErr,
				Voluntary:       false,
				WillReconnect:   false,
			})
			c.setState(StateDisconnected, quitErr)
			return
		}
		lastErr = err
		c.cfg.Logger.Printf("[client] reconnect attempt %d failed: %v", attempt, err)

		delay *= 2
		if delay > c.cfg.Reconnect.MaxBackoff {
			delay = c.cfg.Reconnect.MaxBackoff
		}
	}
}
