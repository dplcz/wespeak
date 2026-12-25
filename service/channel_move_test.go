package service

import (
	"testing"
	"time"

	"ts3client/internal/ts3mock"
)

func TestMoveChannelReordersReparentsAndGuardsCycles(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	autoRec := false
	resp, err := app.Connection.Connect(t.Context(), ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "ChMover",
		AutoReconnect: &autoRec,
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Same-parent reorder must use channeledit (channel_order) to avoid TS3 error 770.
	if _, err := app.Channel.MoveChannel(t.Context(), MoveChannelReq{
		SessionID: resp.SessionID,
		ChannelID: 4,
		ParentID:  0,
		OrderID:   0,
	}); err != nil {
		t.Fatalf("MoveChannel same-parent reorder failed: %v", err)
	}
	if cid, order := srv.LastChannelEditOrder(); cid != 4 || order != 0 {
		t.Fatalf("expected channeledit order (4, 0), got (%d, %d)", cid, order)
	}
	if cid, _, _ := srv.LastChannelMove(); cid != 0 {
		t.Fatalf("same-parent reorder must not send channelmove, got cid=%d", cid)
	}

	// Self-parent rejected.
	if _, err := app.Channel.MoveChannel(t.Context(), MoveChannelReq{
		SessionID: resp.SessionID,
		ChannelID: 2,
		ParentID:  2,
		OrderID:   0,
	}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected invalid argument moving channel into itself, got %v", err)
	}

	// Reparent channel 3 under channel 2 at order 0.
	if _, err := app.Channel.MoveChannel(t.Context(), MoveChannelReq{
		SessionID: resp.SessionID,
		ChannelID: 3,
		ParentID:  2,
		OrderID:   0,
	}); err != nil {
		t.Fatalf("MoveChannel reparent failed: %v", err)
	}
	if cid, cpid, order := srv.LastChannelMove(); cid != 3 || cpid != 2 || order != 0 {
		t.Fatalf("unexpected mock channelmove args: cid=%d cpid=%d order=%d", cid, cpid, order)
	}

	// Wait until notifychannelmoved updates book tree.
	deadline := time.Now().Add(2 * time.Second)
	moved := false
	for time.Now().Before(deadline) {
		snap, err := app.Channel.GetTree(t.Context(), GetChannelTreeReq{SessionID: resp.SessionID})
		if err != nil {
			t.Fatal(err)
		}
		for _, root := range snap.Tree {
			if root.Channel.ID == 2 && len(root.Children) == 1 && root.Children[0].Channel.ID == 3 {
				moved = true
				break
			}
		}
		if moved {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !moved {
		t.Fatal("expected channel 3 to appear under channel 2 after notifychannelmoved")
	}

	// Moving channel 2 into its descendant 3 must be rejected.
	if _, err := app.Channel.MoveChannel(t.Context(), MoveChannelReq{
		SessionID: resp.SessionID,
		ChannelID: 2,
		ParentID:  3,
		OrderID:   0,
	}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected invalid argument moving channel into descendant, got %v", err)
	}

	// Permission denied on cross-parent channelmove maps to ErrCodeTS3PermissionDenied.
	srv.InjectPermissionDenied("channelmove")
	if _, err := app.Channel.MoveChannel(t.Context(), MoveChannelReq{
		SessionID: resp.SessionID,
		ChannelID: 4,
		ParentID:  2,
		OrderID:   0,
	}); CodeOf(err) != ErrCodeTS3PermissionDenied {
		t.Fatalf("expected permission denied error on channelmove, got %v", err)
	}
	// Permission denied on same-parent channeledit reorder maps to ErrCodeTS3PermissionDenied.
	srv.InjectPermissionDenied("channeledit")
	if _, err := app.Channel.MoveChannel(t.Context(), MoveChannelReq{
		SessionID: resp.SessionID,
		ChannelID: 4,
		ParentID:  0,
		OrderID:   0,
	}); CodeOf(err) != ErrCodeTS3PermissionDenied {
		t.Fatalf("expected permission denied error on channeledit, got %v", err)
	}
}
