package service

import (
	"errors"
	"testing"
	"time"

	"ts3client/book"
	"ts3client/internal/ts3mock"
	"ts3client/protocol"
)

func TestAdvancedAdminSummary(t *testing.T) {
	srv := book.Server{Icon: 4294967295, HostbannerGfxInterval: 12 * time.Second, HostbannerMode: protocol.HostBannerModeAdjustKeepAspect,
		HostbannerUrl:       "https://example.org",
		HostbuttonTooltip:   "More",
		DefaultServerGroup:  8,
		DefaultChannelGroup: 10}
	if s := toServerSummaryDTO(srv, 0, 0, 0); s.MinClientVersion != nil || s.ComplainAutobanCount != nil {
		t.Fatalf("invented optional values: %+v", s)
	}
	srv.OptionalData = &book.OptionalServerData{MinClientVersion: 1720000000, DefaultChannelAdminGroup: 5,
		ComplainAutobanTime:      5 * time.Minute,
		AntifloodPointsToIpBlock: 230}
	s := toServerSummaryDTO(srv, 0, 0, 0)
	if s.IconID != 4294967295 || s.HostBannerGfxIntervalSec != 12 || s.HostBannerMode != 2 || s.HostButtonTooltip != "More" ||
		s.DefaultServerGroupID != 8 || s.DefaultChannelGroupID != 10 || *s.DefaultChannelAdminGroupID != 5 ||
		*s.MinClientVersion != 1720000000 || *s.ComplainAutobanTimeSec != 300 || *s.AntifloodPointsToIPBlock != 230 {
		t.Fatalf("advanced server summary: %+v", s)
	}
	ch := toChannelDTO(&book.Channel{DeleteDelay: new(2 * time.Minute), IsUnencrypted: new(false)}, true)
	if ch.DeleteDelaySec == nil || *ch.DeleteDelaySec != 120 || ch.IsUnencrypted == nil || *ch.IsUnencrypted {
		t.Fatalf("channel summary: %+v", ch)
	}
}

func TestAdvancedAdminService(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	app, err := NewApp(AppOptions{ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager(), AllowCustomLicenseRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	ctx := t.Context()
	conn, err := app.Connection.Connect(ctx, ConnectReq{Address: srv.Addr(), Nickname: "Admin", NoAudio: true})
	if err != nil {
		t.Fatal(err)
	}
	sid := conn.SessionID
	checkCode := func(err error, want ErrorCode) {
		t.Helper()
		var se *Error
		if !errors.As(err, &se) || se.Code != want {
			t.Fatalf("want %s, got %v", want, err)
		}
	}
	for _, r := range []EditServerReq{
		{HostBannerMode: new(uint8(3))}, {HostButtonURL: new("file:///private")}, {HostBannerGfxURL: new("https://a:b@example.org")},
		{DefaultServerGroupID: new(uint64(0))}, {VoiceEncryptionMode: new("bogus")}, {NeededIdentitySecurityLevel: new(uint8(65))},
	} {
		r.SessionID = sid
		_, err := app.Connection.EditServer(ctx, r)
		checkCode(err, ErrCodeInvalidArgument)
	}
	for _, r := range []EditChannelReq{
		{}, {MaxFamilyClients: new(int32(-3))}, {MaxFamilyClients: new(int32(65536))},
		{IsDefault: new(true), ChannelType: new("temporary")}, {IsDefault: new(true), Password: new("pw")},
	} {
		r.SessionID, r.ChannelID = sid, 1
		_, err := app.Channel.EditChannel(ctx, r)
		checkCode(err, ErrCodeInvalidArgument)
	}
	srv.InjectPermissionDenied("serveredit")
	_, err = app.Connection.EditServer(ctx, EditServerReq{SessionID: sid, MinIOSVersion: new(uint32(0))})
	checkCode(err, ErrCodeTS3PermissionDenied)
	srv.InjectPermissionDenied("channeledit")
	_, err = app.Channel.EditChannel(ctx, EditChannelReq{SessionID: sid, ChannelID: 2, IconID: new(uint32(0)), NeededSubscribePower: new(int32(0))})
	if err != nil {
		t.Fatalf("permission-only edit sent channeledit: %v", err)
	}
	_, err = app.Channel.EditChannel(ctx, EditChannelReq{SessionID: sid, ChannelID: 2, NeededTalkPower: new(int32(0))})
	checkCode(err, ErrCodeTS3PermissionDenied)
	srv.InjectPermissionDenied("channeladdperm")
	_, err = app.Channel.EditChannel(ctx, EditChannelReq{SessionID: sid, ChannelID: 2, NeededSubscribePower: new(int32(0))})
	checkCode(err, ErrCodeTS3PermissionDenied)
	if errors.Is(err, ErrChannelPartiallyUpdated) {
		t.Fatal("failed permission-only request reported as saved")
	}
	_, err = app.Channel.CreateChannel(ctx, CreateChannelReq{SessionID: sid, ParentID: 2, Name: "Room 17", IconID: new(uint32(1))})
	checkCode(err, ErrCodeTS3PermissionDenied)
	if !errors.Is(err, ErrChannelPartiallyUpdated) {
		t.Errorf("creation acknowledged before denied permission: %v", err)
	}
	_, err = app.Channel.EditChannel(ctx, EditChannelReq{SessionID: sid, ChannelID: 2, PhoneticName: new(""), IconID: new(uint32(5))})
	checkCode(err, ErrCodeTS3PermissionDenied)
	if !errors.Is(err, ErrChannelPartiallyUpdated) {
		t.Errorf("edit acknowledged before denied permission: %v", err)
	}
}
