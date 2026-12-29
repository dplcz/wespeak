package client

import (
	"context"
	"sync"
	"time"
)

// PluginCmdPriority orders cross-module TS3 plugincmd traffic under the shared rate gate.
type PluginCmdPriority uint8

const (
	PluginCmdPrioScreen PluginCmdPriority = 1
	PluginCmdPrioP2P    PluginCmdPriority = 2
	PluginCmdPrioVLAN   PluginCmdPriority = 3
)

const (
	pluginCmdGateRate  = 4.0
	pluginCmdGateBurst = 8.0
)

type pluginCmdWaiter struct {
	prio  PluginCmdPriority
	seq   uint64
	ready chan struct{}
}

// pluginCmdGate enforces a shared <=4/s (burst 8) token bucket across VLAN, P2P, and
// screen-share plugincmd senders, with priority ordering and unified 524 flood cooldown.
type pluginCmdGate struct {
	mu            sync.Mutex
	rate          float64
	burst         float64
	tokens        float64
	last          time.Time
	cooldownUntil time.Time
	seq           uint64
	waiters       []*pluginCmdWaiter
	timer         *time.Timer
	nowFn         func() time.Time
}

func (g *pluginCmdGate) initLocked(now time.Time) {
	if g.rate == 0 {
		g.rate = pluginCmdGateRate
		g.burst = pluginCmdGateBurst
		g.tokens = pluginCmdGateBurst
		g.last = now
	}
	if g.nowFn == nil {
		g.nowFn = time.Now
	}
}

func (g *pluginCmdGate) refillLocked(now time.Time) {
	if g.last.IsZero() {
		g.last = now
		return
	}
	if elapsed := now.Sub(g.last).Seconds(); elapsed > 0 {
		g.tokens += elapsed * g.rate
		if g.tokens > g.burst {
			g.tokens = g.burst
		}
		g.last = now
	}
}

// RecordFlood extends the unified cross-module cooldown after receiving TS3 error 524.
func (g *pluginCmdGate) RecordFlood(retryAfter time.Duration) {
	if retryAfter < 500*time.Millisecond {
		retryAfter = 500 * time.Millisecond
	}
	if retryAfter > 3*time.Second {
		retryAfter = 3 * time.Second
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	if g.nowFn != nil {
		now = g.nowFn()
	}
	g.initLocked(now)
	until := now.Add(retryAfter)
	if until.After(g.cooldownUntil) {
		g.cooldownUntil = until
	}
	g.scheduleWakeLocked(now)
}

func (g *pluginCmdGate) nextDelayLocked(now time.Time) time.Duration {
	var delay time.Duration
	if now.Before(g.cooldownUntil) {
		delay = g.cooldownUntil.Sub(now)
	}
	if g.tokens < 1.0 {
		need := (1.0 - g.tokens) / g.rate
		tokenDelay := time.Duration(need * float64(time.Second))
		if tokenDelay < time.Millisecond {
			tokenDelay = time.Millisecond
		}
		if tokenDelay > delay {
			delay = tokenDelay
		}
	}
	return delay
}

func (g *pluginCmdGate) scheduleWakeLocked(now time.Time) {
	if len(g.waiters) == 0 {
		if g.timer != nil {
			g.timer.Stop()
			g.timer = nil
		}
		return
	}
	delay := g.nextDelayLocked(now)
	if delay == 0 {
		g.dispatchLocked(now)
		return
	}
	if g.timer != nil {
		g.timer.Stop()
	}
	g.timer = time.AfterFunc(delay, func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.timer = nil
		now := g.nowFn()
		g.refillLocked(now)
		g.dispatchLocked(now)
		g.scheduleWakeLocked(now)
	})
}

func (g *pluginCmdGate) pickBestWaiterLocked() int {
	best := 0
	for i := 1; i < len(g.waiters); i++ {
		if g.waiters[i].prio > g.waiters[best].prio ||
			(g.waiters[i].prio == g.waiters[best].prio && g.waiters[i].seq < g.waiters[best].seq) {
			best = i
		}
	}
	return best
}

func (g *pluginCmdGate) dispatchLocked(now time.Time) {
	for len(g.waiters) > 0 && !now.Before(g.cooldownUntil) && g.tokens >= 1.0 {
		idx := g.pickBestWaiterLocked()
		w := g.waiters[idx]
		g.waiters = append(g.waiters[:idx], g.waiters[idx+1:]...)
		g.tokens -= 1.0
		close(w.ready)
	}
}

// Acquire waits until a shared token is available and any 524 cooldown has elapsed,
// honoring priority ordering (vlan > p2p > screen) and ctx cancellation.
func (g *pluginCmdGate) Acquire(ctx context.Context, prio PluginCmdPriority) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	g.mu.Lock()
	now := time.Now()
	if g.nowFn != nil {
		now = g.nowFn()
	}
	g.initLocked(now)
	g.refillLocked(now)
	if len(g.waiters) == 0 && !now.Before(g.cooldownUntil) && g.tokens >= 1.0 {
		g.tokens -= 1.0
		g.mu.Unlock()
		return nil
	}
	g.seq++
	w := &pluginCmdWaiter{
		prio:  prio,
		seq:   g.seq,
		ready: make(chan struct{}),
	}
	g.waiters = append(g.waiters, w)
	g.scheduleWakeLocked(now)
	g.mu.Unlock()

	select {
	case <-w.ready:
		return nil
	case <-ctx.Done():
		g.mu.Lock()
		for i, cur := range g.waiters {
			if cur == w {
				g.waiters = append(g.waiters[:i], g.waiters[i+1:]...)
				break
			}
		}
		g.scheduleWakeLocked(g.nowFn())
		g.mu.Unlock()
		select {
		case <-w.ready:
			return nil
		default:
			return ctx.Err()
		}
	}
}
