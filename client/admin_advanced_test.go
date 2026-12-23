package client

import (
	"testing"

	"ts3client/protocol"
)

func TestAdvancedChannelWire(t *testing.T) {
	p := ChannelParams{
		IsDefault:            new(true),
		PhoneticName:         new("Hello World"),
		NeededTalkPower:      new(int32(-4)),
		MaxFamilyClients:     new(int32(-2)),
		DeleteDelaySec:       new(uint32(0)),
		IsUnencrypted:        new(false),
		IconID:               new(uint32(10)),
		NeededSubscribePower: new(int32(20)),
	}
	create := p.channelCreateCommand(&protocol.ChannelCreate{Name: "Room"})
	edit := &protocol.ChannelEdit{ChannelId: 9}
	p.applyChannelEdit(edit)
	for _, msg := range []protocol.C2SMessage{create, edit} {
		got := msg.Encode().First()
		want := map[string]string{
			"channel_flag_default": "1", "channel_name_phonetic": "Hello World", "channel_needed_talk_power": "-4",
			"channel_maxfamilyclients": "-1", "channel_flag_maxfamilyclients_unlimited": "0",
			"channel_flag_maxfamilyclients_inherited": "1", "channel_delete_delay": "0", "channel_codec_is_unencrypted": "0",
		}
		if len(got) != len(want)+1 {
			t.Fatalf("unexpected properties %s", msg.EncodeString())
		}
		for key, value := range want {
			if got.GetString(key) != value {
				t.Errorf("%s: want %s=%s, got %s", msg.CommandName(), key, value, msg.EncodeString())
			}
		}
	}
	for _, tc := range []struct {
		limit                int32
		unlimited, inherited bool
	}{
		{-2, false, true}, {-1, true, false}, {0, false, false}, {65535, false, false},
	} {
		p := ChannelParams{MaxFamilyClients: &tc.limit}
		_, unlimited, inherited := p.familyLimit()
		if *unlimited != tc.unlimited || *inherited != tc.inherited {
			t.Fatalf("bad family flags for %d", tc.limit)
		}
	}
}

func TestAdvancedServerWire(t *testing.T) {
	zero := new(uint32(0))
	p := ServerEditParams{
		HostBannerURL:                 new(""),
		HostBannerGfxURL:              new("https://example.org/a.png"),
		HostBannerGfxIntervalSec:      zero,
		HostBannerMode:                new(uint8(2)),
		HostButtonTooltip:             new("Click me"),
		HostButtonURL:                 new("https://example.org"),
		HostButtonGfxURL:              new(""),
		IconID:                        new(uint32(4294967295)),
		CodecEncryptionMode:           new(protocol.CodecEncryptionModePerChannel),
		DefaultServerGroupID:          new(uint64(8)),
		DefaultChannelGroupID:         new(uint64(12)),
		DefaultChannelAdminGroupID:    new(uint64(5)),
		MinClientVersion:              new(uint32(1760000000)),
		MinAndroidVersion:             zero,
		MinIOSVersion:                 new(uint32(1780000000)),
		AntifloodPointsTickReduce:     new(uint32(6)),
		AntifloodPointsToCommandBlock: new(uint32(7)),
		AntifloodPointsToIPBlock:      new(uint32(8)),
		AntifloodPointsToPluginBlock:  new(uint32(9)),
		ComplainAutobanCount:          new(uint32(10)),
		ComplainAutobanTimeSec:        new(uint32(11)),
		ComplainRemoveTimeSec:         new(uint32(12)),
	}
	if err := p.ValidateAdvanced(); err != nil {
		t.Fatal(err)
	}
	cmd := p.serverEditCommand(&protocol.ServerEdit{})
	got := cmd.Encode().First()
	want := map[string]string{
		"hostbanner_url": "", "hostbanner_gfx_url": "https://example.org/a.png", "hostbanner_gfx_interval": "0", "hostbanner_mode": "2",
		"hostbutton_tooltip": "Click me", "hostbutton_url": "https://example.org", "hostbutton_gfx_url": "", "icon_id": "4294967295",
		"codec_encryption_mode": "0", "default_server_group": "8", "default_channel_group": "12", "default_channel_admin_group": "5",
		"min_client_version": "1760000000", "min_android_version": "0", "min_ios_version": "1780000000",
		"antiflood_points_tick_reduce": "6", "antiflood_points_needed_command_block": "7", "antiflood_points_needed_ip_block": "8",
		"antiflood_points_needed_plugin_block": "9", "complain_autoban_count": "10", "complain_autoban_time": "11", "complain_remove_time": "12",
	}
	if len(got) != len(want) {
		t.Fatalf("unexpected properties %s", cmd.EncodeString())
	}
	for key, value := range want {
		if v, ok := got.Get("virtualserver_" + key); !ok || v != value {
			t.Errorf("%s=%q, want %q", key, v, value)
		}
	}
	one := ServerEditParams{MinClientVersion: zero}
	if got := one.serverEditCommand(&protocol.ServerEdit{}).EncodeString(); got != "serveredit virtualserver_min_client_version=0" {
		t.Fatalf("partial edit sent extra properties: %s", got)
	}
}
