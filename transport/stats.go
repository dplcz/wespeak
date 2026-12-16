package transport

import (
	"math"
	"time"
)

const (
	trafficWindowSeconds = 60
	maxPingSamples       = 20
	pingLossWindowSize   = 60
	defaultPingExpire    = 10 * time.Second
)

type trafficBucket struct {
	sec    int64
	speech uint64
	ctrl   uint64
	keep   uint64
}

type trafficRates struct {
	speech uint64
	ctrl   uint64
	keep   uint64
	total  uint64
}

// trafficRing maintains a fixed-size 60-second sliding window of byte counts without allocations.
type trafficRing struct {
	buckets [trafficWindowSeconds]trafficBucket
}

func (r *trafficRing) add(now time.Time, speech, ctrl, keep uint64) {
	sec := now.Unix()
	idx := int(sec % trafficWindowSeconds)
	if idx < 0 {
		idx += trafficWindowSeconds
	}
	b := &r.buckets[idx]
	if b.sec != sec {
		*b = trafficBucket{sec: sec}
	}
	b.speech += speech
	b.ctrl += ctrl
	b.keep += keep
}

func (r *trafficRing) bucketAt(sec int64) trafficBucket {
	idx := int(sec % trafficWindowSeconds)
	if idx < 0 {
		idx += trafficWindowSeconds
	}
	b := r.buckets[idx]
	if b.sec != sec {
		return trafficBucket{}
	}
	return b
}

func (r *trafficRing) rates(now, connectedAt time.Time) (lastSec, lastMin trafficRates) {
	sec := now.Unix()
	cur := r.bucketAt(sec)
	prev := r.bucketAt(sec - 1)
	prevWeight := 1.0 - float64(now.Nanosecond())/1e9

	lastSec.speech = uint64(math.Round(float64(cur.speech) + float64(prev.speech)*prevWeight))
	lastSec.ctrl = uint64(math.Round(float64(cur.ctrl) + float64(prev.ctrl)*prevWeight))
	lastSec.keep = uint64(math.Round(float64(cur.keep) + float64(prev.keep)*prevWeight))
	lastSec.total = lastSec.speech + lastSec.ctrl + lastSec.keep

	var sumSpeech, sumCtrl, sumKeep uint64
	for _, b := range r.buckets {
		age := sec - b.sec
		if b.sec > 0 && age >= 0 && age < trafficWindowSeconds {
			sumSpeech += b.speech
			sumCtrl += b.ctrl
			sumKeep += b.keep
		}
	}
	windowSec := now.Sub(connectedAt).Seconds()
	if windowSec < 1.0 {
		windowSec = 1.0
	}
	if windowSec > float64(trafficWindowSeconds) {
		windowSec = float64(trafficWindowSeconds)
	}
	lastMin.speech = uint64(math.Round(float64(sumSpeech) / windowSec))
	lastMin.ctrl = uint64(math.Round(float64(sumCtrl) / windowSec))
	lastMin.keep = uint64(math.Round(float64(sumKeep) / windowSec))
	lastMin.total = lastMin.speech + lastMin.ctrl + lastMin.keep
	return lastSec, lastMin
}

// pingTracker tracks pending keepalive pings (pruning expired entries to prevent map leaks),
// rolling RTT jitter/deviation, and a sliding-window keepalive loss ratio.
type pingTracker struct {
	samples   [maxPingSamples]float64
	count     int
	nextIdx   int
	lastRTTMs float64
	pending   map[uint16]time.Time
	pingsSent uint64
	pongsRecv uint64
	pingsLost uint64

	// Sliding window of the last pingLossWindowSize completed pings (true = lost, false = received).
	outcomeRing  [pingLossWindowSize]bool
	outcomeCount int
	outcomeIdx   int
	outcomeLost  int
}

func (t *pingTracker) recordOutcome(lost bool) {
	if t.outcomeCount == pingLossWindowSize {
		if t.outcomeRing[t.outcomeIdx] {
			t.outcomeLost--
		}
	} else {
		t.outcomeCount++
	}
	t.outcomeRing[t.outcomeIdx] = lost
	if lost {
		t.outcomeLost++
	}
	t.outcomeIdx = (t.outcomeIdx + 1) % pingLossWindowSize
}

func newPingTracker() pingTracker {
	return pingTracker{
		pending: make(map[uint16]time.Time, 16),
	}
}

func (t *pingTracker) prune(now time.Time, expireAfter time.Duration) {
	if expireAfter <= 0 {
		expireAfter = defaultPingExpire
	}
	for pid, sentAt := range t.pending {
		if now.Sub(sentAt) >= expireAfter {
			delete(t.pending, pid)
			t.pingsLost++
			t.recordOutcome(true)
		}
	}
}

func (t *pingTracker) recordSend(pID uint16, now time.Time, expireAfter time.Duration) {
	t.prune(now, expireAfter)
	if _, overwriting := t.pending[pID]; overwriting {
		t.pingsLost++
		t.recordOutcome(true)
	}
	t.pending[pID] = now
	t.pingsSent++
}

func (t *pingTracker) recordPong(pID uint16, now time.Time) (float64, bool) {
	sentAt, ok := t.pending[pID]
	if !ok {
		return 0, false
	}
	delete(t.pending, pID)
	rttMs := float64(now.Sub(sentAt).Microseconds()) / 1000.0
	if rttMs < 0 {
		rttMs = 0
	}
	t.lastRTTMs = rttMs
	t.samples[t.nextIdx] = rttMs
	t.nextIdx = (t.nextIdx + 1) % maxPingSamples
	if t.count < maxPingSamples {
		t.count++
	}
	t.pongsRecv++
	t.recordOutcome(false)
	return rttMs, true
}

func (t *pingTracker) deviationMs() float64 {
	if t.count < 2 {
		return 0
	}
	var sum float64
	for i := 0; i < t.count; i++ {
		sum += t.samples[i]
	}
	mean := sum / float64(t.count)
	var sqDiff float64
	for i := 0; i < t.count; i++ {
		d := t.samples[i] - mean
		sqDiff += d * d
	}
	return math.Sqrt(sqDiff / float64(t.count))
}

func (t *pingTracker) lossRate() float32 {
	if t.outcomeCount == 0 {
		return 0
	}
	return float32(float64(t.outcomeLost) / float64(t.outcomeCount))
}
