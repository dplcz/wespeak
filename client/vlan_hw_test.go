//go:build !android && !ios

package client

import (
	"context"
	"testing"

	"ts3client/protocol"
)

func TestVLANHardwareDeferredFlags(t *testing.T) {
	c := &Client{}
	c.setVLANServerHWDeferred(true, false)
	if !c.VLANInputHWKeptActive() || c.VLANOutputHWKeptActive() {
		t.Fatalf("unexpected deferred state: in=%v out=%v", c.VLANInputHWKeptActive(), c.VLANOutputHWKeptActive())
	}
	inM, outM, inH, outH := c.takeVLANServerMutesDeferred()
	if inM || outM || !inH || outH {
		t.Fatalf("unexpected take result: inM=%v outM=%v inH=%v outH=%v", inM, outM, inH, outH)
	}
	if c.VLANInputHWKeptActive() || c.VLANOutputHWKeptActive() {
		t.Fatal("take must clear deferred hardware flags")
	}

	// Ensure keep/restore no-ops cleanly when disconnected without panicking.
	c.keepServerMutesClearedForVLAN(context.Background())
	c.restoreServerMutesAfterVLAN(context.Background())
	_ = protocol.ClientUpdate{}
}
