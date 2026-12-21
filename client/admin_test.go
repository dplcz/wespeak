package client_test

import (
	"context"
	"testing"
	"time"

	"ts3client/client"
	"ts3client/internal/crypto"
	"ts3client/internal/ts3mock"
	"ts3client/protocol"
)

func connectMockClient(t *testing.T, srv *ts3mock.Server) (*client.Client, context.Context, context.CancelFunc) {
	t.Helper()
	id, err := crypto.GenerateIdentity(0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(client.Config{
		Address:  srv.Addr(),
		Identity: id,
		Nickname: "AdminBot",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := c.Connect(ctx); err != nil {
		cancel()
		c.Close()
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		c.Close()
	})
	return c, ctx, cancel
}

func TestClientModerationActions(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	c, ctx, _ := connectMockClient(t, srv)

	if err := c.KickClientFromChannel(ctx, 20, "please quiet"); err != nil {
		t.Fatalf("KickClientFromChannel: %v", err)
	}
	if clid, reasonID, msg := srv.LastKick(); clid != 20 || reasonID != int(protocol.ReasonKickChannel) || msg != "please quiet" {
		t.Fatalf("unexpected channel kick: clid=%d reason=%d msg=%q", clid, reasonID, msg)
	}

	if err := c.KickClientFromServer(ctx, 20, "bye"); err != nil {
		t.Fatalf("KickClientFromServer: %v", err)
	}
	if clid, reasonID, msg := srv.LastKick(); clid != 20 || reasonID != int(protocol.ReasonKickServer) || msg != "bye" {
		t.Fatalf("unexpected server kick: clid=%d reason=%d msg=%q", clid, reasonID, msg)
	}

	if err := c.BanClient(ctx, 20, 600, "spam"); err != nil {
		t.Fatalf("BanClient(temp): %v", err)
	}
	if clid, dur, msg := srv.LastBan(); clid != 20 || dur != 600 || msg != "spam" {
		t.Fatalf("unexpected temp ban: clid=%d dur=%d msg=%q", clid, dur, msg)
	}

	if err := c.BanClient(ctx, 20, 0, "perm"); err != nil {
		t.Fatalf("BanClient(perm): %v", err)
	}
	if clid, dur, msg := srv.LastBan(); clid != 20 || dur != 0 || msg != "perm" {
		t.Fatalf("unexpected perm ban: clid=%d dur=%d msg=%q", clid, dur, msg)
	}

	if err := c.MoveClient(ctx, 20, 4, ""); err != nil {
		t.Fatalf("MoveClient: %v", err)
	}
	if clid, cid := srv.LastMove(); clid != 20 || cid != 4 {
		t.Fatalf("unexpected move: clid=%d cid=%d", clid, cid)
	}

	if err := c.SetClientTalkPowerGranted(ctx, 20, true); err != nil {
		t.Fatalf("SetClientTalkPowerGranted(true): %v", err)
	}
	if clid, granted := srv.LastTalker(); clid != 20 || !granted {
		t.Fatalf("unexpected talker grant: clid=%d granted=%v", clid, granted)
	}
	if err := c.SetClientTalkPowerGranted(ctx, 20, false); err != nil {
		t.Fatalf("SetClientTalkPowerGranted(false): %v", err)
	}
	if clid, granted := srv.LastTalker(); clid != 20 || granted {
		t.Fatalf("unexpected talker revoke: clid=%d granted=%v", clid, granted)
	}
}

func TestClientChannelAdmin(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	c, ctx, _ := connectMockClient(t, srv)

	name := "Squad Room"
	topic := "Tactics"
	pw := "plain-pass"
	codec := protocol.CodecOpusMusic
	qual := uint8(8)
	maxCl := int32(10)
	chType := "permanent"
	if err := c.CreateChannel(ctx, client.ChannelParams{
		Name:         &name,
		Topic:        &topic,
		Password:     &pw,
		Codec:        &codec,
		CodecQuality: &qual,
		MaxClients:   &maxCl,
		ChannelType:  &chType,
	}); err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}

	var createdID protocol.ChannelId
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ch, ok := c.Book().ChannelByName("Squad Room"); ok {
			createdID = ch.Id
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if createdID == 0 {
		t.Fatal("expected created channel to sync into Book")
	}

	newName := "Squad Alpha"
	emptyPw := ""
	unlimited := int32(-1)
	if err := c.EditChannel(ctx, createdID, client.ChannelParams{
		Name:       &newName,
		Password:   &emptyPw,
		MaxClients: &unlimited,
	}); err != nil {
		t.Fatalf("EditChannel: %v", err)
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ch, ok := c.Book().Channel(createdID); ok && ch.Name == "Squad Alpha" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	createdName, editedID, editedName, editedPw, _, _ := srv.LastChannelAdmin()
	if createdName != "Squad Room" || editedID != uint64(createdID) || editedName != "Squad Alpha" || editedPw != "" {
		t.Fatalf("unexpected channel admin record: created=%q editedID=%d editedName=%q editedPw=%q",
			createdName, editedID, editedName, editedPw)
	}

	if err := c.DeleteChannel(ctx, createdID, true); err != nil {
		t.Fatalf("DeleteChannel: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := c.Book().Channel(createdID); !ok {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	_, _, _, _, deletedID, force := srv.LastChannelAdmin()
	if deletedID != uint64(createdID) || !force {
		t.Fatalf("unexpected delete record: id=%d force=%v", deletedID, force)
	}
}
