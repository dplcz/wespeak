package book

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"ts3client/internal/command"
	"ts3client/internal/crypto"
	"ts3client/protocol"
)

func decodeWire(t *testing.T, raw string, isLow bool) []protocol.S2CMessage {
	t.Helper()
	cmd := command.Parse(raw)
	cmd.IsLow = isLow
	msgs, known, err := protocol.DecodeS2C(cmd)
	if err != nil {
		t.Fatalf("DecodeS2C(%q) error: %v", raw, err)
	}
	if !known {
		t.Fatalf("DecodeS2C(%q) unknown command %q", raw, cmd.Name)
	}
	return msgs
}

func TestBookLoginSyncTreeAndVoiceEncryption(t *testing.T) {
	b := New()

	// Set server public key learned from handshake BEFORE initserver arrives.
	srvID, err := crypto.GenerateIdentity(0)
	if err != nil {
		t.Fatal(err)
	}
	omega, _ := srvID.Omega()
	uid := protocol.Uid(crypto.UIDFromOmega(omega))
	b.SetServerPublicKey(&srvID.PrivateKey.PublicKey, omega, uid)

	// 1. initserver
	initWire := `initserver virtualserver_name=My\sTS3\sServer virtualserver_welcomemessage=Welcome! virtualserver_platform=Linux virtualserver_version=3.13.7 virtualserver_maxclients=32 virtualserver_created=0 virtualserver_codec_encryption_mode=0 virtualserver_hostmessage=Notice virtualserver_hostmessage_mode=1 virtualserver_default_server_group=8 virtualserver_default_channel_group=8 virtualserver_hostbanner_url=https:\/\/example.com virtualserver_hostbanner_gfx_url virtualserver_hostbanner_gfx_interval=60 virtualserver_priority_speaker_dimm_modificator=-18.0000 virtualserver_id=1 virtualserver_hostbutton_tooltip virtualserver_hostbutton_url virtualserver_hostbutton_gfx_url virtualserver_name_phonetic virtualserver_ip=0.0.0.0,\s:: virtualserver_icon_id=0 virtualserver_ask_for_privilegekey=0 virtualserver_hostbanner_mode=2 virtualserver_channel_temp_delete_delay_default=30 pv=6 lt=7 aclid=12 acn=GoBot client_talk_power=50 client_needed_serverquery_view_power=75`
	b.ApplyBatch(decodeWire(t, initWire, false))

	srv := b.Server()
	if b.OwnClientID() != 12 {
		t.Fatalf("expected OwnClientID=12, got %d", b.OwnClientID())
	}
	if srv.Id != 1 || srv.Name != "My TS3 Server" || srv.License != protocol.LicenseTypeDefault {
		t.Fatalf("unexpected Server basics: %+v", srv)
	}
	if srv.Uid() != uid || srv.PublicKey.Key == nil || srv.PublicKey.Omega != omega {
		t.Fatalf("Server PublicKey was not preserved across initserver: %+v", srv.PublicKey)
	}
	if srv.HostbannerGfxInterval != 60*time.Second || srv.TempChannelDefaultDeleteDelay != 30*time.Second {
		t.Fatalf("unexpected server durations: banner=%v tempDelay=%v", srv.HostbannerGfxInterval, srv.TempChannelDefaultDeleteDelay)
	}
	if len(srv.Ips) != 2 || srv.Ips[0] != "0.0.0.0" || srv.Ips[1] != "::" {
		t.Fatalf("unexpected server IPs: %v", srv.Ips)
	}

	// 2. channellist (intentionally out of order, including encrypted channel "饥" and subchannels)
	chanWire := strings.Join([]string{
		`channellist cid=3 cpid=0 channel_name=饥 channel_topic=Voice\sEncrypted channel_codec=4 channel_codec_quality=8 channel_maxclients=10 channel_maxfamilyclients=-1 channel_order=1 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=0 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=0 channel_delete_delay=0 channel_flag_maxclients_unlimited=0 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
		`cid=1 cpid=0 channel_name=Lobby channel_topic=Default channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=0 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=1 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=1 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
		`cid=2 cpid=0 channel_name=Music channel_topic channel_codec=5 channel_codec_quality=10 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=3 channel_flag_permanent=0 channel_flag_semi_permanent=1 channel_flag_default=0 channel_flag_password=1 channel_codec_latency_factor=1 channel_codec_is_unencrypted=1 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=0 channel_flag_maxfamilyclients_inherited=1 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
		`cid=4 cpid=3 channel_name=SubRoom channel_topic channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=0 channel_flag_permanent=0 channel_flag_semi_permanent=0 channel_flag_default=0 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=0 channel_delete_delay=15 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
	}, "|")
	b.ApplyBatch(decodeWire(t, chanWire, false))

	// Verify channel properties & MaxClients / ChannelType synthesis
	chEnc, ok := b.ChannelByName("饥")
	if !ok || chEnc.Id != 3 {
		t.Fatalf("ChannelByName(饥) failed: ok=%v ch=%+v", ok, chEnc)
	}
	if chEnc.ChannelType != protocol.ChannelTypePermanent {
		t.Fatalf("expected Permanent, got %v", chEnc.ChannelType)
	}
	if chEnc.MaxClients == nil || chEnc.MaxClients.Kind != MaxClientsLimited || chEnc.MaxClients.Limit != 10 {
		t.Fatalf("unexpected MaxClients: %+v", chEnc.MaxClients)
	}
	if chEnc.MaxFamilyClients == nil || chEnc.MaxFamilyClients.Kind != MaxClientsUnlimited {
		t.Fatalf("unexpected MaxFamilyClients: %+v", chEnc.MaxFamilyClients)
	}
	if chEnc.Subscribed {
		t.Fatal("channellist channels must start unsubscribed")
	}

	chMusic, _ := b.Channel(2)
	if chMusic.ChannelType != protocol.ChannelTypeSemiPermanent || chMusic.MaxFamilyClients.Kind != MaxClientsInherited {
		t.Fatalf("unexpected Music channel: type=%v maxFam=%+v", chMusic.ChannelType, chMusic.MaxFamilyClients)
	}
	chSub, _ := b.Channel(4)
	if chSub.ChannelType != protocol.ChannelTypeTemporary || chSub.DeleteDelay == nil || *chSub.DeleteDelay != 15*time.Second {
		t.Fatalf("unexpected SubRoom: type=%v delay=%v", chSub.ChannelType, chSub.DeleteDelay)
	}

	// Verify voice encryption truth table under PerChannel, ForcedOff, ForcedOn
	if enc, ok := b.IsChannelVoiceEncrypted(3); !ok || !enc {
		t.Fatalf("expected channel 饥 (id=3) voice encrypted under PerChannel, got enc=%v ok=%v", enc, ok)
	}
	if enc, ok := b.IsChannelVoiceEncrypted(1); !ok || enc {
		t.Fatalf("expected Lobby (id=1) unencrypted under PerChannel, got enc=%v ok=%v", enc, ok)
	}

	// Server edit to ForcedOff (1) -> even channel 3 becomes unencrypted
	b.ApplyBatch(decodeWire(t, `notifyserveredited reasonid=10 invokerid=1 invokername=Admin virtualserver_codec_encryption_mode=1`, false))
	if enc, _ := b.IsChannelVoiceEncrypted(3); enc {
		t.Fatal("expected channel 3 unencrypted when server mode is ForcedOff")
	}
	// Server edit to ForcedOn (2) -> even Lobby becomes encrypted
	b.ApplyBatch(decodeWire(t, `notifyserveredited reasonid=10 invokerid=1 invokername=Admin virtualserver_codec_encryption_mode=2`, false))
	if enc, _ := b.IsChannelVoiceEncrypted(1); !enc {
		t.Fatal("expected Lobby encrypted when server mode is ForcedOn")
	}
	// Restore PerChannel (0)
	b.ApplyBatch(decodeWire(t, `notifyserveredited reasonid=10 invokerid=1 invokername=Admin virtualserver_codec_encryption_mode=0`, false))

	// 3. notifycliententerview (own client enters Lobby -> Lobby auto-subscribes per §4.8!)
	clWire := strings.Join([]string{
		`notifycliententerview cfid=0 ctid=1 reasonid=0 clid=12 client_unique_identifier=selfUid= client_nickname=GoBot client_input_muted=0 client_output_muted=0 client_outputonly_muted=0 client_input_hardware=1 client_output_hardware=1 client_meta_data client_is_recording=0 client_database_id=100 client_channel_group_id=8 client_servergroups=6,8 client_away=0 client_away_message client_type=0 client_flag_avatar client_talk_power=50 client_talk_request=0 client_talk_request_msg client_description=Bot client_is_talker=0 client_is_priority_speaker=0 client_unread_messages=0 client_nickname_phonetic client_needed_serverquery_view_power=75 client_icon_id=0 client_is_channel_commander=0 client_country=CN client_channel_group_inherited_channel_id=1 client_badges`,
		`cfid=0 ctid=1 reasonid=0 clid=20 client_unique_identifier=aliceUid= client_nickname=alice client_input_muted=1 client_output_muted=0 client_outputonly_muted=0 client_input_hardware=1 client_output_hardware=1 client_meta_data client_is_recording=0 client_database_id=101 client_channel_group_id=8 client_servergroups=8 client_away=1 client_away_message=BRB client_type=0 client_flag_avatar client_talk_power=75 client_talk_request=1700000000 client_talk_request_msg=Let\sme\sspeak client_description client_is_talker=1 client_is_priority_speaker=1 client_unread_messages=0 client_nickname_phonetic client_needed_serverquery_view_power=75 client_icon_id=0 client_is_channel_commander=1 client_country=US client_channel_group_inherited_channel_id=1 client_badges`,
		`cfid=0 ctid=1 reasonid=0 clid=15 client_unique_identifier=bobUid= client_nickname=Bob client_input_muted=0 client_output_muted=1 client_outputonly_muted=0 client_input_hardware=1 client_output_hardware=1 client_meta_data client_is_recording=0 client_database_id=102 client_channel_group_id=8 client_servergroups=8 client_away=0 client_away_message client_type=0 client_flag_avatar client_talk_power=50 client_talk_request=0 client_talk_request_msg client_description client_is_talker=0 client_is_priority_speaker=0 client_unread_messages=0 client_nickname_phonetic client_needed_serverquery_view_power=75 client_icon_id=0 client_is_channel_commander=0 client_country=DE client_channel_group_inherited_channel_id=1 client_badges`,
	}, "|")
	b.ApplyBatch(decodeWire(t, clWire, false))

	lobby, _ := b.Channel(1)
	if !lobby.Subscribed {
		t.Fatal("entering Lobby as OwnClient must mark Lobby Subscribed=true (§4.8)")
	}
	alice, ok := b.Client(20)
	if !ok || !alice.IsAway() || *alice.AwayMessage != "BRB" {
		t.Fatalf("unexpected Alice away state: %+v", alice)
	}
	if alice.TalkPowerRequest == nil || alice.TalkPowerRequest.Time != 1700000000 || alice.TalkPowerRequest.Message != "Let me speak" {
		t.Fatalf("unexpected Alice TalkPowerRequest: %+v", alice.TalkPowerRequest)
	}

	// Verify ordered channel tree: root order must be Lobby(1) -> 饥(3) [SubRoom(4)] -> Music(2)
	// Clients in Lobby must be sorted TS3-style: alice (TP=75) -> Bob (TP=50, 'b') -> GoBot (TP=50, 'g')
	tree := b.ChannelTree()
	if len(tree) != 3 {
		t.Fatalf("expected 3 root channels, got %d", len(tree))
	}
	if tree[0].Channel.Id != 1 || tree[1].Channel.Id != 3 || tree[2].Channel.Id != 2 {
		t.Fatalf("wrong root channel order: got [%d, %d, %d], want [1, 3, 2]",
			tree[0].Channel.Id, tree[1].Channel.Id, tree[2].Channel.Id)
	}
	if !tree[1].Encrypted || tree[0].Encrypted || tree[2].Encrypted {
		t.Fatalf("unexpected tree Encrypted flags: Lobby=%v 饥=%v Music=%v",
			tree[0].Encrypted, tree[1].Encrypted, tree[2].Encrypted)
	}
	if len(tree[1].Children) != 1 || tree[1].Children[0].Channel.Id != 4 || tree[1].Children[0].Depth != 1 {
		t.Fatalf("unexpected children of 饥: %+v", tree[1].Children)
	}
	if len(tree[0].Clients) != 3 || tree[0].Clients[0].Id != 20 || tree[0].Clients[1].Id != 15 || tree[0].Clients[2].Id != 12 {
		t.Fatalf("wrong TS3 client sort order in Lobby: %+v", tree[0].Clients)
	}

	rendered := FormatChannelTree(tree, b.OwnClientID())
	if !strings.Contains(rendered, "#3 饥 [enc]") || !strings.Contains(rendered, "* [12] GoBot") {
		t.Fatalf("unexpected formatted channel tree:\n%s", rendered)
	}
}

func TestChannelOrderMutationsAndCycleResilience(t *testing.T) {
	b := New()
	// Initial root order: A(1, order=0) -> B(2, order=1) -> C(3, order=2)
	b.ApplyBatch(decodeWire(t, strings.Join([]string{
		`channellist cid=1 cpid=0 channel_name=A channel_topic channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=0 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=1 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=1 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
		`cid=2 cpid=0 channel_name=B channel_topic channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=1 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=0 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=1 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
		`cid=3 cpid=0 channel_name=C channel_topic channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=2 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=0 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=1 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`,
	}, "|"), false))

	rootOrder := func() []protocol.ChannelId {
		tree := b.ChannelTree()
		ids := make([]protocol.ChannelId, len(tree))
		for i, n := range tree {
			ids[i] = n.Channel.Id
		}
		return ids
	}

	// 1. ChannelCreated D(4) inserted after A(1) -> [1, 4, 2, 3]
	b.ApplyBatch(decodeWire(t, `notifychannelcreated cid=4 cpid=0 invokerid=1 invokername=Admin channel_order=1 channel_name=D channel_flag_permanent=1`, false))
	if got := rootOrder(); len(got) != 4 || got[0] != 1 || got[1] != 4 || got[2] != 2 || got[3] != 3 {
		t.Fatalf("after ChannelCreated(4 after 1): got %v, want [1 4 2 3]", got)
	}
	chD, _ := b.Channel(4)
	if chD.Codec != protocol.CodecOpusVoice {
		t.Fatalf("ChannelCreated default codec must be OpusVoice, got %v", chD.Codec)
	}

	// 2. ChannelEdited: swap A(1) to come after D(4) -> [4, 1, 2, 3]
	b.ApplyBatch(decodeWire(t, `notifychanneledited cid=1 reasonid=10 channel_order=4`, false))
	if got := rootOrder(); len(got) != 4 || got[0] != 4 || got[1] != 1 || got[2] != 2 || got[3] != 3 {
		t.Fatalf("after ChannelEdited(1 after 4): got %v, want [4 1 2 3]", got)
	}

	// 3. ChannelMoved: move B(2) under parent A(1) at order=0 -> roots [4, 1, 3], A children [2]
	res := b.ApplyBatch(decodeWire(t, `notifychannelmoved cid=2 cpid=1 order=0 reasonid=1 invokerid=1 invokername=Admin`, false))
	if len(res) != 1 || res[0].OldChannelID != 0 || res[0].OldOrder != 1 {
		t.Fatalf("unexpected ChannelMoved ApplyResult: %+v", res)
	}
	if got := rootOrder(); len(got) != 3 || got[0] != 4 || got[1] != 1 || got[2] != 3 {
		t.Fatalf("after ChannelMoved(2 into 1): roots got %v, want [4 1 3]", got)
	}
	tree := b.ChannelTree()
	if len(tree[1].Children) != 1 || tree[1].Children[0].Channel.Id != 2 {
		t.Fatalf("expected B(2) as child of A(1), got %+v", tree[1].Children)
	}

	// 4. ChannelDeleted: delete A(1)? First move B(2) back to root after 4, then delete 2 -> roots [4, 1, 3]
	b.ApplyBatch(decodeWire(t, `notifychannelmoved cid=2 cpid=0 order=4 reasonid=1 invokerid=1 invokername=Admin`, false))
	if got := rootOrder(); len(got) != 4 || got[0] != 4 || got[1] != 2 || got[2] != 1 || got[3] != 3 {
		t.Fatalf("after moving 2 back after 4: got %v, want [4 2 1 3]", got)
	}
	delRes := b.ApplyBatch(decodeWire(t, `notifychanneldeleted cid=2 invokerid=1 invokername=Admin`, false))
	if len(delRes) != 1 || delRes[0].RemovedChannel == nil || delRes[0].RemovedChannel.Name != "B" {
		t.Fatalf("expected RemovedChannel B, got %+v", delRes)
	}
	if got := rootOrder(); len(got) != 3 || got[0] != 4 || got[1] != 1 || got[2] != 3 {
		t.Fatalf("after ChannelDeleted(2): got %v, want [4 1 3]", got)
	}

	// 5. Broken chain & cycle resilience in BuildChannelTree
	broken := NewConnection()
	broken.Channels[10] = &Channel{Id: 10, Parent: 0, Order: 11, Name: "CycleA"}
	broken.Channels[11] = &Channel{Id: 11, Parent: 0, Order: 10, Name: "CycleB"}
	broken.Channels[12] = &Channel{Id: 12, Parent: 999, Order: 888, Name: "Orphan"}
	brokenTree := BuildChannelTree(broken)
	if len(brokenTree) != 3 {
		t.Fatalf("broken/cyclic channels must all still appear in tree, got %d", len(brokenTree))
	}
}

func TestAllSpecPitfallsAndOptionalSubstructs(t *testing.T) {
	b := New()
	b.ApplyBatch(decodeWire(t, `initserver virtualserver_name=Srv virtualserver_welcomemessage virtualserver_platform=Linux virtualserver_version=3.13.7 virtualserver_maxclients=32 virtualserver_created=0 virtualserver_codec_encryption_mode=0 virtualserver_hostmessage virtualserver_hostmessage_mode=0 virtualserver_default_server_group=8 virtualserver_default_channel_group=8 virtualserver_hostbanner_url virtualserver_hostbanner_gfx_url virtualserver_hostbanner_gfx_interval=0 virtualserver_priority_speaker_dimm_modificator=-18 virtualserver_id=1 virtualserver_hostbutton_tooltip virtualserver_hostbutton_url virtualserver_hostbutton_gfx_url virtualserver_name_phonetic virtualserver_icon_id=0 virtualserver_ask_for_privilegekey=0 virtualserver_hostbanner_mode=0 virtualserver_channel_temp_delete_delay_default=0 pv=6 aclid=5 acn=Me client_talk_power=0 client_needed_serverquery_view_power=75`, false))
	b.ApplyBatch(decodeWire(t, `channellist cid=1 cpid=0 channel_name=C1 channel_topic channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=0 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=1 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=1 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0|cid=2 cpid=0 channel_name=C2 channel_topic channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=1 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=0 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=0 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`, false))
	b.ApplyBatch(decodeWire(t, `notifycliententerview cfid=0 ctid=1 reasonid=0 clid=5 client_unique_identifier=me= client_nickname=OriginalNick client_input_muted=0 client_output_muted=0 client_outputonly_muted=0 client_input_hardware=1 client_output_hardware=1 client_meta_data client_is_recording=0 client_database_id=10 client_channel_group_id=8 client_servergroups=8 client_away=0 client_away_message client_type=0 client_flag_avatar client_talk_power=0 client_talk_request=0 client_talk_request_msg client_description client_is_talker=0 client_is_priority_speaker=0 client_unread_messages=0 client_nickname_phonetic client_needed_serverquery_view_power=75 client_icon_id=0 client_is_channel_commander=0 client_country client_channel_group_inherited_channel_id=1 client_badges`, false))

	// Pitfall 1: notifyservergroupclientadded/deleted MUST NOT overwrite Client.Name with group name!
	b.ApplyBatch(decodeWire(t, `notifyservergroupclientadded sgid=6 name=Server\sAdmin clid=5 cldbid=10 cluid=me= invokerid=1 invokername=Root`, false))
	me, _ := b.OwnClient()
	if me.Name != "OriginalNick" {
		t.Fatalf("VoidFun failed: Client.Name overwritten by server group name: got %q", me.Name)
	}
	if !me.ServerGroups.Has(6) || !me.ServerGroups.Has(8) {
		t.Fatalf("expected ServerGroups {6, 8}, got %v", me.ServerGroups.Slice())
	}
	b.ApplyBatch(decodeWire(t, `notifyservergroupclientdeleted sgid=6 name=Server\sAdmin clid=5 cldbid=10 cluid=me= invokerid=1 invokername=Root`, false))
	me, _ = b.OwnClient()
	if me.Name != "OriginalNick" || me.ServerGroups.Has(6) || !me.ServerGroups.Has(8) {
		t.Fatalf("unexpected state after ServerGroupRemoved: name=%q groups=%v", me.Name, me.ServerGroups.Slice())
	}

	// Pitfall 2: notifyclientchannelgroupchanged updates BOTH ChannelGroup and InheritedChannelGroupFromChannel (cgi)
	b.ApplyBatch(decodeWire(t, `notifyclientchannelgroupchanged cgid=5 cid=2 clid=5 cgi=2 invokerid=1 invokername=Root`, false))
	me, _ = b.OwnClient()
	if me.ChannelGroup != 5 || me.InheritedChannelGroupFromChannel != 2 {
		t.Fatalf("expected ChannelGroup=5 InheritedChannelGroupFromChannel=2, got %d / %d",
			me.ChannelGroup, me.InheritedChannelGroupFromChannel)
	}

	// Pitfall 3: normal ClientUpdated (e.g. input muted) MUST NOT allocate OptionalData
	b.ApplyBatch(decodeWire(t, `notifyclientupdated clid=5 client_input_muted=1 client_away=1 client_away_message=Lunch`, false))
	me, _ = b.OwnClient()
	if !me.InputMuted || !me.IsAway() || *me.AwayMessage != "Lunch" {
		t.Fatalf("unexpected ClientUpdated state: %+v", me)
	}
	if me.OptionalData != nil {
		t.Fatalf("normal ClientUpdated must NOT allocate OptionalData, got %+v", me.OptionalData)
	}
	// Clear away
	b.ApplyBatch(decodeWire(t, `notifyclientupdated clid=5 client_away=0`, false))
	me, _ = b.OwnClient()
	if me.IsAway() {
		t.Fatalf("expected AwayMessage=nil after client_away=0, got %q", *me.AwayMessage)
	}
	// clientgetvariables -> ClientUpdated with OptionalClientData
	b.ApplyBatch(decodeWire(t, `notifyclientupdated clid=5 client_version=3.6.3 client_platform=Windows client_created=1600000000 client_lastconnected=1700000000 client_totalconnections=42 client_month_bytes_uploaded=10 client_month_bytes_downloaded=20 client_total_bytes_uploaded=30 client_total_bytes_downloaded=40`, false))
	me, _ = b.OwnClient()
	if me.OptionalData == nil || me.OptionalData.Version != "3.6.3" || me.OptionalData.ConnectionsTotal != 42 {
		t.Fatalf("expected OptionalClientData populated, got %+v", me.OptionalData)
	}

	// Pitfall 4: ClientConnectionInfo parses IPv6 brackets and millisecond durations
	b.ApplyBatch(decodeWire(t, `notifyconnectioninfo clid=5 connection_ping=12.5 connection_connected_time=5000 connection_idle_time=1500 connection_client_ip=[::1] connection_client_port=54321 connection_client2server_packetloss_speech=0 connection_client2server_packetloss_keepalive=0 connection_client2server_packetloss_control=0 connection_client2server_packetloss_total=0`, false))
	me, _ = b.OwnClient()
	if me.ConnectionData == nil || me.ConnectionData.ClientAddress == nil || me.ConnectionData.ClientAddress.IP != "::1" || me.ConnectionData.ClientAddress.Port != 54321 {
		t.Fatalf("unexpected ClientAddress: %+v", me.ConnectionData)
	}
	if me.ConnectionData.ConnectedTime == nil || *me.ConnectionData.ConnectedTime != 5*time.Second || me.ConnectionData.IdleTime != 1500*time.Millisecond {
		t.Fatalf("unexpected ConnectionClientData durations: conn=%v idle=%v", me.ConnectionData.ConnectedTime, me.ConnectionData.IdleTime)
	}

	// Pitfall 5: ClientMoved for OwnClient auto-subscribes target channel + returns OldChannelID
	mvRes := b.ApplyBatch(decodeWire(t, `notifyclientmoved ctid=2 reasonid=0 clid=5`, false))
	if len(mvRes) != 1 || mvRes[0].OldChannelID != 1 {
		t.Fatalf("expected OldChannelID=1 on ClientMoved, got %+v", mvRes)
	}
	ch2, _ := b.Channel(2)
	if !ch2.Subscribed {
		t.Fatal("moving OwnClient to channel 2 must set Subscribed=true (§4.8)")
	}
	// ChannelUnsubscribed clears Subscribed
	b.ApplyBatch(decodeWire(t, `notifychannelunsubscribed cid=1`, false))
	ch1, _ := b.Channel(1)
	if ch1.Subscribed {
		t.Fatal("notifychannelunsubscribed must set Subscribed=false")
	}

	// Pitfall 6: ChannelEditedLow (CommandLow) populates OptionalChannelData & ChannelDescriptionChanged clears it
	b.ApplyBatch(decodeWire(t, `notifychanneledited cid=2 reasonid=10 channel_description=Encrypted\sRoom`, true))
	ch2, _ = b.Channel(2)
	if ch2.OptionalData == nil || ch2.OptionalData.Description != "Encrypted Room" {
		t.Fatalf("expected OptionalChannelData from ChannelEditedLow, got %+v", ch2.OptionalData)
	}
	b.ApplyBatch(decodeWire(t, `notifychanneldescriptionchanged cid=2`, false))
	ch2, _ = b.Channel(2)
	if ch2.OptionalData != nil {
		t.Fatalf("expected OptionalChannelData=nil after ChannelDescriptionChanged, got %+v", ch2.OptionalData)
	}

	// Pitfall 7: ServerUpdated populates OptionalServerData; ServerEdited invalidates it; ServerConnectionInfo uses seconds
	b.ApplyBatch(decodeWire(t, `notifyserverupdated virtualserver_uptime=3600 virtualserver_flag_password=1 virtualserver_welcomemessage=Hi2 virtualserver_maxclients=64 virtualserver_hostmessage=HM virtualserver_hostmessage_mode=2 virtualserver_default_channel_admin_group=5 virtualserver_max_download_total_bandwidth=0 virtualserver_max_upload_total_bandwidth=0 virtualserver_complain_autoban_count=5 virtualserver_complain_autoban_time=1200 virtualserver_complain_remove_time=3600 virtualserver_min_clients_in_channel_before_forced_silence=100 virtualserver_antiflood_points_tick_reduce=5 virtualserver_antiflood_points_needed_command_block=150 virtualserver_antiflood_points_needed_ip_block=250 virtualserver_antiflood_points_needed_plugin_block=150 virtualserver_client_connections=10 virtualserver_channelsonline=2 virtualserver_clientsonline=1 virtualserver_query_client_connections=0 virtualserver_queryclientsonline=0 virtualserver_download_quota=0 virtualserver_upload_quota=0 virtualserver_month_bytes_downloaded=0 virtualserver_month_bytes_uploaded=0 virtualserver_total_bytes_downloaded=0 virtualserver_total_bytes_uploaded=0 virtualserver_port=9987 virtualserver_autostart=1 virtualserver_machine_id virtualserver_needed_identity_security_level=8 virtualserver_log_client=1 virtualserver_log_query=0 virtualserver_log_channel=0 virtualserver_log_permissions=1 virtualserver_log_server=0 virtualserver_log_filetransfer=0 virtualserver_min_client_version=0 virtualserver_reserved_slots=0 virtualserver_total_packetloss_speech=0 virtualserver_total_packetloss_keepalive=0 virtualserver_total_packetloss_control=0 virtualserver_total_packetloss_total=0 virtualserver_total_ping=15.5 virtualserver_weblist_enabled=0 virtualserver_min_android_version=0 virtualserver_min_ios_version=0`, false))
	srv := b.Server()
	if srv.OptionalData == nil || srv.OptionalData.Uptime != time.Hour || !srv.OptionalData.HasPassword || srv.MaxClients != 64 {
		t.Fatalf("unexpected ServerUpdated state: max=%d opt=%+v", srv.MaxClients, srv.OptionalData)
	}
	b.ApplyBatch(decodeWire(t, `notifyserveredited reasonid=10 invokerid=1 invokername=Admin virtualserver_name=Srv2`, false))
	srv = b.Server()
	if srv.Name != "Srv2" || srv.OptionalData != nil {
		t.Fatalf("ServerEdited must update name and invalidate OptionalData: name=%q opt=%+v", srv.Name, srv.OptionalData)
	}
	b.ApplyBatch(decodeWire(t, `notifyserverconnectioninfo connection_filetransfer_bandwidth_sent=0 connection_filetransfer_bandwidth_received=0 connection_filetransfer_bytes_sent_total=0 connection_filetransfer_bytes_received_total=0 connection_packets_sent_total=10 connection_bytes_sent_total=100 connection_packets_received_total=20 connection_bytes_received_total=200 connection_bandwidth_sent_last_second_total=1 connection_bandwidth_sent_last_minute_total=2 connection_bandwidth_received_last_second_total=3 connection_bandwidth_received_last_minute_total=4 connection_connected_time=120 connection_packetloss_total=0 connection_ping=25.0`, false))
	srv = b.Server()
	if srv.ConnectionData == nil || srv.ConnectionData.ConnectedTimeTotal != 120*time.Second || srv.ConnectionData.Ping != 25*time.Millisecond {
		t.Fatalf("unexpected ServerConnectionInfo: %+v", srv.ConnectionData)
	}

	// Pitfall 8: ServerGroupList / ChannelGroupList ApplyBatch replaces stale groups
	b.ApplyBatch(decodeWire(t, `notifyservergrouplist sgid=6 name=Admin type=1 iconid=300 savedb=1 sortid=1 namemode=0 n_modifyp=75 n_member_addp=75|sgid=8 name=Guest type=1 iconid=0 savedb=0 sortid=2 namemode=0 n_modifyp=75 n_member_addp=50`, false))
	if len(b.ServerGroups()) != 2 {
		t.Fatalf("expected 2 server groups, got %d", len(b.ServerGroups()))
	}
	b.ApplyBatch(decodeWire(t, `notifyservergrouplist sgid=8 name=Guest type=1 iconid=0 savedb=0 sortid=2 namemode=0 n_modifyp=75 n_member_addp=50`, false))
	if len(b.ServerGroups()) != 1 || b.ServerGroups()[0].Id != 8 {
		t.Fatalf("ServerGroupList batch must replace deleted groups, got %+v", b.ServerGroups())
	}

	// Runtime talking state & ClientLeftView removal snapshot
	if !b.SetClientTalking(5, true, false) {
		t.Fatal("expected SetClientTalking change=true")
	}
	if b.SetClientTalking(5, true, false) {
		t.Fatal("expected duplicate SetClientTalking change=false")
	}
	leftRes := b.ApplyBatch(decodeWire(t, `notifyclientleftview cfid=2 ctid=0 reasonid=8 reasonmsg=bye clid=5`, false))
	if len(leftRes) != 1 || leftRes[0].RemovedClient == nil || !leftRes[0].RemovedClient.IsTalking {
		t.Fatalf("expected RemovedClient snapshot with IsTalking=true, got %+v", leftRes)
	}
	if _, exists := b.Client(5); exists {
		t.Fatal("client 5 should have been removed")
	}
}

func TestSnapshotIsolationJSONAndConcurrency(t *testing.T) {
	b := New()
	b.ApplyBatch(decodeWire(t, `channellist cid=1 cpid=0 channel_name=Root channel_topic=Orig channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=0 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=1 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=0 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=0`, false))
	b.ApplyBatch(decodeWire(t, `notifycliententerview cfid=0 ctid=1 reasonid=0 clid=1 client_unique_identifier=u= client_nickname=User client_input_muted=0 client_output_muted=0 client_outputonly_muted=0 client_input_hardware=1 client_output_hardware=1 client_meta_data client_is_recording=0 client_database_id=1 client_channel_group_id=8 client_servergroups=8,6 client_away=0 client_away_message client_type=0 client_flag_avatar client_talk_power=0 client_talk_request=0 client_talk_request_msg client_description client_is_talker=0 client_is_priority_speaker=0 client_unread_messages=0 client_nickname_phonetic client_needed_serverquery_view_power=75 client_icon_id=0 client_is_channel_commander=0 client_country client_channel_group_inherited_channel_id=1 client_badges`, false))

	// Mutate returned snapshot and verify Book is unaffected.
	snap := b.Snapshot()
	*snap.Channels[1].Topic = "Hacked"
	snap.Clients[1].ServerGroups.Add(99)

	ch, _ := b.Channel(1)
	if *ch.Topic != "Orig" {
		t.Fatalf("Snapshot mutated internal Channel.Topic: got %q", *ch.Topic)
	}
	cl, _ := b.Client(1)
	if cl.ServerGroups.Has(99) {
		t.Fatal("Snapshot mutated internal Client.ServerGroups")
	}

	// Verify JSON serialization produces deterministic sorted array for Set[ServerGroupId]
	rawJSON, err := json.Marshal(b.Snapshot())
	if err != nil {
		t.Fatalf("json.Marshal(Snapshot) failed: %v", err)
	}
	if !strings.Contains(string(rawJSON), `"serverGroups":[6,8]`) {
		t.Fatalf("expected sorted JSON array for ServerGroups, got: %s", string(rawJSON))
	}

	// Concurrent reader/writer smoke test
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = b.ChannelTree()
				_ = b.Snapshot()
				_, _ = b.IsChannelVoiceEncrypted(1)
			}
		}()
	}
	for i := 0; i < 100; i++ {
		b.SetClientTalking(1, i%2 == 0, false)
		b.Apply(&protocol.ChannelEdited{ChannelId: 1, Topic: protocol.Ptr("Updated")})
	}
	wg.Wait()
}
