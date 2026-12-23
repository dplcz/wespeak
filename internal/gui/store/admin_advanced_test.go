package store

import (
	"errors"
	"testing"

	"ts3client/service"
)

func TestChannelChangeSet(t *testing.T) {
	st := &AppStore{ActiveSessionID: "sid", Sessions: map[string]*SessionState{"sid": {}}}
	st.OpenEditChannelModal(service.ChannelDTO{ID: 7, Name: "Room", PhoneticName: "room", Topic: "title", ChannelType: "permanent",
		Codec:            "opus_music",
		CodecQuality:     6,
		HasPassword:      true,
		MaxClients:       "Unlimited",
		MaxFamilyClients: "Inherited",
		IsUnencrypted:    new(true),
		IconID:           4000000000,
		NeededTalkPower:  5,
		DeleteDelaySec:   new(uint32(8))})
	m := &st.ChannelEditorModal
	if m.MaxFamilyClientsStr != "-2" || m.MaxClientsStr != "" || m.NeededSubscribePowerStr != "" {
		t.Fatalf("unexpected initial form: %+v", m)
	}
	if _, err := m.channelChanges(); !errors.Is(err, errNoAdminChanges) {
		t.Fatalf("no-op: %v", err)
	}
	m.NeededTalkPowerStr = "0"
	r, err := m.channelChanges()
	if err != nil || r.NeededTalkPower == nil || *r.NeededTalkPower != 0 {
		t.Fatalf("edit = %+v, %v", r, err)
	}
	r.NeededTalkPower = nil
	if r != (service.EditChannelReq{SessionID: "sid", ChannelID: 7}) {
		t.Fatalf("sent unchanged properties %+v", r)
	}
	m.IsDefault = true
	if _, err := m.channelChanges(); err == nil {
		t.Fatal("password-protected default should be rejected")
	}
	m.ClearPassword = true
	m.PhoneticName = ""
	m.IconIDStr = "0"
	m.NeededSubscribePowerStr = "-8"
	m.MaxFamilyClientsStr = "0"
	m.DeleteDelayStr = "0"
	m.Encryption = 1
	r, err = m.channelChanges()
	if err != nil {
		t.Fatal(err)
	}
	if *r.Password != "" || !*r.IsDefault || *r.PhoneticName != "" || *r.IconID != 0 || *r.NeededSubscribePower != -8 ||
		*r.MaxFamilyClients != 0 || *r.DeleteDelaySec != 0 || *r.IsUnencrypted {
		t.Fatalf("explicit resets missing %+v", r)
	}
	m.IconIDStr = "4294967296"
	if _, err := m.channelChanges(); err == nil {
		t.Fatal("accepted out-of-range icon")
	}
	st.OpenCreateChannelModal(&service.ChannelDTO{ID: 7})
	m.Name = "New"
	m.MaxFamilyClientsStr = "-1"
	m.NeededTalkPowerStr = "42"
	m.IconIDStr = "4000000000"
	r, err = m.channelChanges()
	if err != nil {
		t.Fatal(err)
	}
	create := m.createRequest(r)
	if create.ParentID != 7 || *create.NeededTalkPower != 42 || *create.MaxFamilyClients != -1 || *create.IconID != 4000000000 ||
		create.IsDefault != nil || create.IsUnencrypted != nil || create.DeleteDelaySec != nil || create.NeededSubscribePower != nil {
		t.Fatalf("new channel: %+v", create)
	}
}

func TestServerChangeSet(t *testing.T) {
	srv := service.ServerSummaryDTO{Name: "Test", HostMessage: "Hello", HostBannerURL: "https://example.org", HostBannerMode: 1,
		HostButtonTooltip:             "Tooltip",
		IconID:                        4200000000,
		VoiceEncryptionMode:           service.VoiceEncryptionForcedOn,
		MaxClients:                    40,
		DefaultServerGroupID:          8,
		DefaultChannelAdminGroupID:    new(uint64(5)),
		AntifloodPointsToCommandBlock: new(uint32(80))}
	m := serverEditorState("sid", srv, 1)
	if _, err := m.serverChanges(); !errors.Is(err, errNoAdminChanges) {
		t.Fatalf("no-op: %v", err)
	}
	m.MinClientVersionStr = "0"
	r, err := m.serverChanges()
	if err != nil || r.MinClientVersion == nil || *r.MinClientVersion != 0 {
		t.Fatalf("explicit version reset: %+v, %v", r, err)
	}
	r.MinClientVersion = nil
	if r != (service.EditServerReq{SessionID: "sid"}) {
		t.Fatalf("sent unchanged properties: %+v", r)
	}
	m.HostButtonURL = "javascript:bad"
	if _, err = m.serverChanges(); err == nil {
		t.Fatal("invalid URL accepted")
	}
	m.HostButtonURL = "https://example.org/button"
	m.HostBannerURL = ""
	m.HostBannerMode = 0
	m.DefaultChannelGroupStr = "0"
	if _, err = m.serverChanges(); err == nil {
		t.Fatal("invalid group ID accepted")
	}
	m.DefaultChannelGroupStr = "99"
	m.AntifloodCommandStr = "0"
	m.ComplainAutobanStr = "300"
	m.VoiceEncryptionMode = service.VoiceEncryptionPerChannel
	r, err = m.serverChanges()
	if err != nil {
		t.Fatal(err)
	}
	m.HostButtonURL = "https://example.org/other"
	if *r.HostBannerURL != "" || *r.HostButtonURL != "https://example.org/button" || *r.HostBannerMode != 0 ||
		*r.DefaultChannelGroupID != 99 || *r.AntifloodPointsToCommandBlock != 0 || *r.ComplainAutobanTimeSec != 300 ||
		*r.VoiceEncryptionMode != service.VoiceEncryptionPerChannel || r.IconID != nil || r.Password != nil {
		t.Fatalf("unexpected changes: %+v", r)
	}
}
