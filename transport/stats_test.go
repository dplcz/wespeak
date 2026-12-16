package transport

import (
	"testing"
	"time"
)

func TestTrafficRingSlidingWindow(t *testing.T) {
	var r trafficRing
	start := time.Unix(1700000000, 0)

	// Record 1000 speech + 200 ctrl + 100 keep at t=0
	r.add(start, 1000, 200, 100)
	// Record 500 speech at t=1.5s
	t1 := start.Add(1500 * time.Millisecond)
	r.add(t1, 500, 0, 0)

	last1s, last1m := r.rates(t1, start)
	// At t=1.5s, prevWeight = 0.5, so last1s.speech = 500 + 1000*0.5 = 1000
	if last1s.speech != 1000 || last1s.ctrl != 100 || last1s.keep != 50 {
		t.Fatalf("unexpected 1s rates at t+1.5s: %+v", last1s)
	}
	if last1s.total != 1150 {
		t.Fatalf("unexpected 1s total: %d", last1s.total)
	}
	// Over 1.5s elapsed, sumSpeech=1500 -> 1500/1.5 = 1000 B/s
	if last1m.speech != 1000 {
		t.Fatalf("unexpected 1m speech rate: %+v", last1m)
	}

	// Advance past 60s window: old buckets should expire
	t2 := start.Add(65 * time.Second)
	r.add(t2, 600, 0, 0)
	last1s2, last1m2 := r.rates(t2, start)
	if last1s2.speech != 600 || last1m2.speech != 10 {
		t.Fatalf("unexpected rates after 65s: 1s=%+v 1m=%+v", last1s2, last1m2)
	}
}

func TestPingTrackerDeviationAndLeakPruning(t *testing.T) {
	pt := newPingTracker()
	base := time.Unix(1700000000, 0)

	// Record two pongs with 10ms and 30ms RTT -> mean=20ms, stddev=10ms
	pt.recordSend(1, base, 5*time.Second)
	if rtt, ok := pt.recordPong(1, base.Add(10*time.Millisecond)); !ok || rtt != 10 {
		t.Fatalf("expected 10ms rtt, got %v ok=%v", rtt, ok)
	}
	pt.recordSend(2, base.Add(1*time.Second), 5*time.Second)
	if rtt, ok := pt.recordPong(2, base.Add(1030*time.Millisecond)); !ok || rtt != 30 {
		t.Fatalf("expected 30ms rtt, got %v ok=%v", rtt, ok)
	}
	if dev := pt.deviationMs(); dev < 9.9 || dev > 10.1 {
		t.Fatalf("expected ~10ms deviation, got %.3f", dev)
	}

	// Send pings that never receive a pong -> must be pruned instead of leaking map entries.
	for i := uint16(10); i < 30; i++ {
		pt.recordSend(i, base.Add(2*time.Second), 5*time.Second)
	}
	if len(pt.pending) != 20 {
		t.Fatalf("expected 20 pending pings, got %d", len(pt.pending))
	}
	pt.prune(base.Add(8*time.Second), 5*time.Second)
	if len(pt.pending) != 0 {
		t.Fatalf("expected all expired pings pruned, got %d remaining", len(pt.pending))
	}
	if pt.pingsLost != 20 {
		t.Fatalf("expected 20 lost pings, got %d", pt.pingsLost)
	}
	if loss := pt.lossRate(); loss <= 0.8 || loss >= 1.0 {
		t.Fatalf("expected loss rate ~20/22, got %.4f", loss)
	}
}
