//go:build !android && !ios

package vlan

import (
	"sync"
	"time"

	"ts3client/protocol"
)

// TokenBucket is a thread-safe drop-excess token bucket (never blocks hot paths).
type TokenBucket struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
}

// NewTokenBucket creates a bucket refilling at rate tokens/sec up to burst.
// When rate <= 0, the bucket allows unlimited traffic.
func NewTokenBucket(rate, burst float64, now time.Time) *TokenBucket {
	if burst < 1 && rate > 0 {
		burst = 1
	}
	return &TokenBucket{
		rate:   rate,
		burst:  burst,
		tokens: burst,
		last:   now,
	}
}

// refillLocked refills tokens up to burst at now; caller must hold b.mu.
func (b *TokenBucket) refillLocked(now time.Time) {
	if b.last.IsZero() {
		b.last = now
	}
	if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens += elapsed * b.rate
		if b.tokens > b.burst {
			b.tokens = b.burst
		}
		b.last = now
	}
}

// Allow attempts to consume cost tokens at now.
func (b *TokenBucket) Allow(cost float64, now time.Time) bool {
	if b == nil || b.rate <= 0 {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refillLocked(now)
	if b.tokens < cost {
		return false
	}
	b.tokens -= cost
	return true
}

// canAllow checks whether cost tokens are available at now without consuming them.
func (b *TokenBucket) canAllow(cost float64, now time.Time) bool {
	if b == nil || b.rate <= 0 {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.refillLocked(now)
	return b.tokens >= cost
}

// consume deducts cost tokens (caller should check canAllow under TrafficLimiter.mu first).
func (b *TokenBucket) consume(cost float64) {
	if b == nil || b.rate <= 0 {
		return
	}
	b.mu.Lock()
	b.tokens -= cost
	if b.tokens < 0 {
		b.tokens = 0
	}
	b.mu.Unlock()
}

// TrafficLimiter enforces global and per-peer packet/byte rate limits plus control-plane pacing.
type TrafficLimiter struct {
	mu sync.Mutex

	ctrlBucket *TokenBucket

	globalPkt  *TokenBucket
	globalByte *TokenBucket

	peerPPS      float64
	peerBPS      float64
	peerPkts     map[protocol.ClientId]*TokenBucket
	peerBytes    map[protocol.ClientId]*TokenBucket
}

// LimiterConfig configures TrafficLimiter thresholds.
type LimiterConfig struct {
	ControlRate        float64
	ControlBurst       int
	GlobalPPS          float64
	GlobalBytesPerSec  float64
	PerPeerPPS         float64
	PerPeerBytesPerSec float64
}

// NewTrafficLimiter initializes global, per-peer, and control-plane token buckets.
func NewTrafficLimiter(cfg LimiterConfig, now time.Time) *TrafficLimiter {
	if cfg.ControlRate <= 0 {
		cfg.ControlRate = 4
	}
	if cfg.ControlBurst <= 0 {
		cfg.ControlBurst = 8
	}
	globalPktBurst := cfg.GlobalPPS
	if globalPktBurst < 4 {
		globalPktBurst = 4
	}
	globalByteBurst := cfg.GlobalBytesPerSec
	if globalByteBurst < 1500 {
		globalByteBurst = 1500
	}
	return &TrafficLimiter{
		ctrlBucket: NewTokenBucket(cfg.ControlRate, float64(cfg.ControlBurst), now),
		globalPkt:  NewTokenBucket(cfg.GlobalPPS, globalPktBurst, now),
		globalByte: NewTokenBucket(cfg.GlobalBytesPerSec, globalByteBurst, now),
		peerPPS:    cfg.PerPeerPPS,
		peerBPS:    cfg.PerPeerBytesPerSec,
		peerPkts:   make(map[protocol.ClientId]*TokenBucket),
		peerBytes:  make(map[protocol.ClientId]*TokenBucket),
	}
}

// AllowControl checks the plugincmd control-plane bucket.
func (l *TrafficLimiter) AllowControl(now time.Time) bool {
	return l.ctrlBucket.Allow(1, now)
}

// AllowData checks and atomically consumes global and per-peer packet + byte buckets for one frame.
func (l *TrafficLimiter) AllowData(targets []protocol.ClientId, payloadBytes int, now time.Time) bool {
	return l.AllowDataBatch(targets, 1, payloadBytes, now)
}

// AllowDataBatch atomically checks and consumes tokens for packetCount frames totaling totalBytes.
// This prevents fragmented messages from transmitting partial leading fragments and then dropping
// trailing fragments (which wastes PPS budget and triggers receiver reassembly timeouts).
func (l *TrafficLimiter) AllowDataBatch(targets []protocol.ClientId, packetCount, totalBytes int, now time.Time) bool {
	if packetCount <= 0 {
		return true
	}
	pktCost := float64(packetCount)
	byteCost := float64(totalBytes)

	l.mu.Lock()
	defer l.mu.Unlock()

	if !l.globalPkt.canAllow(pktCost, now) || !l.globalByte.canAllow(byteCost, now) {
		return false
	}
	if l.peerPPS > 0 || l.peerBPS > 0 {
		for _, id := range targets {
			if l.peerPPS > 0 {
				pb := l.peerPkts[id]
				if pb == nil {
					burst := l.peerPPS
					if burst < 4 {
						burst = 4
					}
					pb = NewTokenBucket(l.peerPPS, burst, now)
					l.peerPkts[id] = pb
				}
				if !pb.canAllow(pktCost, now) {
					return false
				}
			}
			if l.peerBPS > 0 {
				bb := l.peerBytes[id]
				if bb == nil {
					burst := l.peerBPS
					if burst < 1500 {
						burst = 1500
					}
					bb = NewTokenBucket(l.peerBPS, burst, now)
					l.peerBytes[id] = bb
				}
				if !bb.canAllow(byteCost, now) {
					return false
				}
			}
		}
	}

	l.globalPkt.consume(pktCost)
	l.globalByte.consume(byteCost)
	if l.peerPPS > 0 || l.peerBPS > 0 {
		for _, id := range targets {
			if l.peerPPS > 0 {
				l.peerPkts[id].consume(pktCost)
			}
			if l.peerBPS > 0 {
				l.peerBytes[id].consume(byteCost)
			}
		}
	}
	return true
}

// RemovePeer drops per-peer buckets when a peer leaves.
func (l *TrafficLimiter) RemovePeer(id protocol.ClientId) {
	l.mu.Lock()
	delete(l.peerPkts, id)
	delete(l.peerBytes, id)
	l.mu.Unlock()
}

// ResetPeers drops all per-peer buckets (e.g. on channel switch or disable).
func (l *TrafficLimiter) ResetPeers() {
	l.mu.Lock()
	clear(l.peerPkts)
	clear(l.peerBytes)
	l.mu.Unlock()
}
