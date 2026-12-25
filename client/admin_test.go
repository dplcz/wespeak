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
		Address:                srv.Addr(),
		Identity:               id,
		Nickname:               "AdminBot",
		AllowCustomLicenseRoot: true,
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

func TestClientBatch2GroupsTokensServerBans(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	c, ctx, _ := connectMockClient(t, srv)

	// 1. Groups assignment & Book sync.
	if err := c.AddClientToServerGroup(ctx, 6, 200); err != nil {
		t.Fatalf("AddClientToServerGroup: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cl, ok := c.Book().Client(20); ok && cl.ServerGroups.Has(6) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if cl, ok := c.Book().Client(20); !ok || !cl.ServerGroups.Has(6) {
		t.Fatalf("expected Alice to have server group 6, got ok=%v cl=%+v", ok, cl)
	}

	if err := c.RemoveClientFromServerGroup(ctx, 6, 200); err != nil {
		t.Fatalf("RemoveClientFromServerGroup: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cl, ok := c.Book().Client(20); ok && !cl.ServerGroups.Has(6) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if cl, ok := c.Book().Client(20); !ok || cl.ServerGroups.Has(6) {
		t.Fatalf("expected Alice to have server group 6 removed, got ok=%v cl=%+v", ok, cl)
	}

	if err := c.SetClientChannelGroup(ctx, 5, 2, 200); err != nil {
		t.Fatalf("SetClientChannelGroup: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cl, ok := c.Book().Client(20); ok && cl.ChannelGroup == 5 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if cl, ok := c.Book().Client(20); !ok || cl.ChannelGroup != 5 || cl.InheritedChannelGroupFromChannel != 2 {
		t.Fatalf("unexpected channel group state: ok=%v cl=%+v", ok, cl)
	}

	// 2. Privilege keys (empty -> add -> list -> delete), including privilegekey* fallback.
	if keys, err := c.ListPrivilegeKeys(ctx); err != nil || len(keys) != 0 {
		t.Fatalf("expected empty token list with nil err, got len=%d err=%v", len(keys), err)
	}
	tok1, err := c.AddPrivilegeKey(ctx, protocol.TokenTypeServerGroup, 6, 0, "Admin invite")
	if err != nil || tok1 == "" {
		t.Fatalf("AddPrivilegeKey(server): tok=%q err=%v", tok1, err)
	}
	srv.SetRejectTokenAdminCmd(true)
	tok2, err := c.AddPrivilegeKey(ctx, protocol.TokenTypeChannelGroup, 5, 1, "CA invite")
	if err != nil || tok2 == "" {
		t.Fatalf("AddPrivilegeKey(channel fallback): tok=%q err=%v", tok2, err)
	}
	if cmd := srv.LastTokenAdminCmd(); cmd != "privilegekeyadd" {
		t.Fatalf("expected privilegekeyadd fallback, got %q", cmd)
	}
	keys, err := c.ListPrivilegeKeys(ctx)
	if err != nil || len(keys) != 2 {
		t.Fatalf("ListPrivilegeKeys(fallback): len=%d err=%v", len(keys), err)
	}
	if cmd := srv.LastTokenAdminCmd(); cmd != "privilegekeylist" {
		t.Fatalf("expected privilegekeylist fallback, got %q", cmd)
	}
	if err := c.DeletePrivilegeKey(ctx, tok1); err != nil {
		t.Fatalf("DeletePrivilegeKey(fallback): %v", err)
	}
	if cmd := srv.LastTokenAdminCmd(); cmd != "privilegekeydelete" {
		t.Fatalf("expected privilegekeydelete fallback, got %q", cmd)
	}
	srv.SetRejectTokenAdminCmd(false)
	if keys, err := c.ListPrivilegeKeys(ctx); err != nil || len(keys) != 1 || keys[0].Token != tok2 {
		t.Fatalf("expected only tok2 remaining, got %+v err=%v", keys, err)
	}

	// 3. Server edit refreshes both notifyserveredited fields and servergetvariables fields.
	newName := "WeSpeak HQ"
	newWelcome := "Welcome to HQ"
	newHostMsg := "Maintenance at 03:00"
	newHostMode := protocol.HostMessageModeModal
	newPw := "topsecret"
	newMax := uint16(64)
	newSec := uint8(16)
	if err := c.EditServer(ctx, client.ServerEditParams{
		Name:                        &newName,
		WelcomeMessage:              &newWelcome,
		HostMessage:                 &newHostMsg,
		HostMessageMode:             &newHostMode,
		Password:                    &newPw,
		MaxClients:                  &newMax,
		NeededIdentitySecurityLevel: &newSec,
	}); err != nil {
		t.Fatalf("EditServer: %v", err)
	}
	srvSnap := c.Book().Server()
	if srvSnap.Name != newName || srvSnap.WelcomeMessage != newWelcome || srvSnap.Hostmessage != newHostMsg ||
		srvSnap.HostmessageMode != newHostMode || srvSnap.MaxClients != newMax || srvSnap.OptionalData == nil ||
		!srvSnap.OptionalData.HasPassword || srvSnap.OptionalData.NeededIdentitySecurityLevel != newSec {
		t.Fatalf("unexpected refreshed Server state: %+v opt=%+v", srvSnap, srvSnap.OptionalData)
	}
	emptyPw := ""
	if err := c.EditServer(ctx, client.ServerEditParams{Password: &emptyPw}); err != nil {
		t.Fatalf("EditServer clear password: %v", err)
	}
	if srvSnap = c.Book().Server(); srvSnap.OptionalData == nil || srvSnap.OptionalData.HasPassword {
		t.Fatalf("expected server password cleared, got opt=%+v", srvSnap.OptionalData)
	}

	// 4. Ban list / add / delete.
	if bans, err := c.ListBans(ctx); err != nil || len(bans) != 0 {
		t.Fatalf("expected empty ban list with nil err, got len=%d err=%v", len(bans), err)
	}
	if err := c.AddBan(ctx, client.BanAddParams{IP: "203.0.113.5", Name: "Troll", DurationSec: 3600, Reason: "Spam"}); err != nil {
		t.Fatalf("AddBan: %v", err)
	}
	bans, err := c.ListBans(ctx)
	if err != nil || len(bans) != 1 || string(bans[0].Ip) != "203.0.113.5" || bans[0].Reason != "Spam" || bans[0].Duration != 3600 {
		t.Fatalf("unexpected bans after AddBan: %+v err=%v", bans, err)
	}
	if err := c.DeleteBan(ctx, bans[0].BanId); err != nil {
		t.Fatalf("DeleteBan: %v", err)
	}
	if bans, err := c.ListBans(ctx); err != nil || len(bans) != 0 {
		t.Fatalf("expected empty ban list after DeleteBan, got %+v err=%v", bans, err)
	}
}
