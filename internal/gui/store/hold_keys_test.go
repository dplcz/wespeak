package store

import (
	"testing"
	"time"
)

func TestRapidHoldChangesStayOrdered(t *testing.T) {
	st := &AppStore{}
	gate := make(chan struct{})
	var received []int
	st.queueHoldChange(func() { <-gate })
	for i := range 30 {
		st.queueHoldChange(func() { received = append(received, i) })
	}
	close(gate)
	select {
	case <-st.holdDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out delivering hold key transitions")
	}
	if len(received) != 30 {
		t.Fatalf("received %d transitions", len(received))
	}
	for i, got := range received {
		if i != got {
			t.Fatalf("event %d received in position %d", got, i)
		}
	}
}
