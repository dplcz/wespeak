package transport

import (
	"testing"
	"time"
)

func TestPingTrackerSlidingWindowRecovery(t *testing.T) {
	pt := newPingTracker()
	t0 := time.Now()

	// 1 early ping expires (lost).
	pt.recordSend(1, t0, 5*time.Second)
	pt.prune(t0.Add(6*time.Second), 5*time.Second)
	if pt.pingsLost != 1 {
		t.Fatalf("expected pingsLost=1, got %d", pt.pingsLost)
	}
	if rate := pt.lossRate(); rate <= 0 {
		t.Fatalf("expected non-zero lossRate after 1 expired ping, got %f", rate)
	}

	// Followed by a full clean sliding window of pingLossWindowSize successful pongs.
	for i := 0; i < pingLossWindowSize; i++ {
		pid := uint16(10 + i)
		sentAt := t0.Add(time.Duration(10+i) * time.Second)
		pt.recordSend(pid, sentAt, 5*time.Second)
		if _, ok := pt.recordPong(pid, sentAt.Add(25*time.Millisecond)); !ok {
			t.Fatalf("recordPong failed for pid=%d", pid)
		}
	}

	if rate := pt.lossRate(); rate != 0 {
		t.Fatalf("expected sliding-window lossRate to recover to 0.0 after %d clean pings, got %f", pingLossWindowSize, rate)
	}
}
