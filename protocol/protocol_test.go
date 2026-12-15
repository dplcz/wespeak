package protocol

import (
	"errors"
	"strings"
	"testing"
	"time"

	"ts3client/internal/command"
)

func TestEnumsAndBitflags(t *testing.T) {
	if CodecOpusVoice != 4 || CodecOpusVoice.String() != "OpusVoice" || !CodecOpusVoice.Valid() {
		t.Fatalf("unexpected CodecOpusVoice: %d %q valid=%v", CodecOpusVoice, CodecOpusVoice.String(), CodecOpusVoice.Valid())
	}
	if Codec(99).Valid() {
		t.Fatalf("Codec(99) should not be valid")
	}
	if LogLevelError != 1 || LogLevelWarning != 2 || LogLevelDebug != 3 || LogLevelInfo != 4 {
		t.Fatalf("unexpected LogLevel numbering: %d %d %d %d", LogLevelError, LogLevelWarning, LogLevelDebug, LogLevelInfo)
	}
	if ReasonClientdisconnect != 8 {
		t.Fatalf("expected ReasonClientdisconnect=8, got %d", ReasonClientdisconnect)
	}

	hints := ChannelPermissionHintJoin | ChannelPermissionHintSubscribe
	if !hints.Has(ChannelPermissionHintJoin) || !hints.Has(ChannelPermissionHintSubscribe) {
		t.Fatalf("expected Join and Subscribe bits set in %v", hints)
	}
	if hints.Has(ChannelPermissionHintDelete) {
		t.Fatalf("unexpected Delete bit in %v", hints)
	}
	if got := hints.String(); got != "Join|Subscribe" {
		t.Fatalf("unexpected bitflag String(): %q", got)
	}
}

func TestErrorsAndPermissions(t *testing.T) {
	if ErrOk != 0 || ErrChannelInvalidPassword != 0x030d {
		t.Fatalf("unexpected error codes: ok=%d chanPw=0x%x", ErrOk, uint16(ErrChannelInvalidPassword))
	}
	if PermBVirtualserverJoinIgnorePassword != "b_virtualserver_join_ignore_password" {
		t.Fatalf("unexpected permission constant: %q", PermBVirtualserverJoinIgnorePassword)
	}
	if PermBVirtualserverJoinIgnorePassword.Description() == "" {
		t.Fatal("expected non-empty permission description")
	}

	okCmd := command.Parse(`error id=0 msg=ok return_code=rc-1`)
	okMsgs, err := ParseCommandError(okCmd)
	if err != nil || len(okMsgs) != 1 {
		t.Fatalf("ParseCommandError ok: %v len=%d", err, len(okMsgs))
	}
	if okMsgs[0].ToError() != nil {
		t.Fatalf("expected nil TS3Error for id=0, got %v", okMsgs[0].ToError())
	}

	failCmd := command.Parse(`error id=2568 msg=insufficient\sclient\spermissions failed_permid=137 return_code=rc-2 extra_msg=need\spower`)
	failMsgs, err := ParseCommandError(failCmd)
	if err != nil || len(failMsgs) != 1 {
		t.Fatalf("ParseCommandError fail: %v len=%d", err, len(failMsgs))
	}
	tsErr := failMsgs[0].ToError()
	if tsErr == nil {
		t.Fatal("expected non-nil TS3Error")
	}
	if !errors.Is(tsErr, ErrPermissionsClientInsufficient) {
		t.Fatalf("expected errors.Is(ErrPermissionsClientInsufficient), got %v", tsErr)
	}
	if tsErr.FailedPermissionID == nil || *tsErr.FailedPermissionID != 137 {
		t.Fatalf("unexpected failed_permid: %v", tsErr.FailedPermissionID)
	}
	if tsErr.ReturnCode != "rc-2" || tsErr.ExtraMessage != "need power" {
		t.Fatalf("unexpected metadata: %+v", tsErr)
	}
}

func TestMultiRowInheritanceAndTolerantDecoding(t *testing.T) {
	// Row 1 omits shared required field `sgid=6` and must inherit it from row 0.
	// Row 0 has optional `client_nickname=Alice`, row 1 omits it -> must NOT inherit optional field!
	raw := `notifyservergroupclientlist sgid=6 cldbid=2 client_nickname=Alice unknown_future_field=abc|cldbid=4 client_unique_identifier=abc\/123=`
	cmd := command.Parse(raw)
	msgs, known, err := DecodeS2C(cmd)
	if err != nil || !known || len(msgs) != 2 {
		t.Fatalf("DecodeS2C failed: err=%v known=%v len=%d", err, known, len(msgs))
	}
	m0 := msgs[0].(*ServerGroupClientList)
	m1 := msgs[1].(*ServerGroupClientList)
	if m0.ServerGroupId != 6 || m0.ClientDbId != 2 || m0.Name == nil || *m0.Name != "Alice" {
		t.Fatalf("unexpected row 0: %+v", m0)
	}
	if m1.ServerGroupId != 6 || m1.ClientDbId != 4 {
		t.Fatalf("row 1 failed to inherit required sgid: %+v", m1)
	}
	if m1.Name != nil {
		t.Fatalf("row 1 should NOT inherit optional Name from row 0, got %q", *m1.Name)
	}
	if m1.Uid == nil || *m1.Uid != "abc/123=" {
		t.Fatalf("unexpected row 1 Uid: %v", m1.Uid)
	}
}

func TestChannelListAndSpecialTypes(t *testing.T) {
	raw := `channellist cid=1 cpid=0 channel_name=Main\sLobby channel_topic=Hello\pWorld channel_codec=4 channel_codec_quality=6 channel_maxclients=-1 channel_maxfamilyclients=-1 channel_order=0 channel_flag_permanent=1 channel_flag_semi_permanent=0 channel_flag_default=1 channel_flag_password=0 channel_codec_latency_factor=1 channel_codec_is_unencrypted=0 channel_delete_delay=0 channel_flag_maxclients_unlimited=1 channel_flag_maxfamilyclients_unlimited=1 channel_flag_maxfamilyclients_inherited=0 channel_needed_talk_power=0 channel_forced_silence=0 channel_name_phonetic channel_icon_id=-123456 channel_storage_quota=-1`
	cmd := command.Parse(raw)
	list, err := ParseChannelList(cmd)
	if err != nil || len(list) != 1 {
		t.Fatalf("ParseChannelList failed: err=%v len=%d", err, len(list))
	}
	ch := list[0]
	if ch.ChannelId != 1 || ch.Name != "Main Lobby" || ch.Topic != "Hello|World" {
		t.Fatalf("unexpected channel basics: %+v", ch)
	}
	if ch.Codec != CodecOpusVoice || ch.CodecQuality != 6 || ch.MaxClients != -1 || !ch.IsDefault {
		t.Fatalf("unexpected channel flags/codec: %+v", ch)
	}
	negIcon := int32(-123456)
	if ch.Icon != IconId(uint32(negIcon)) {
		t.Fatalf("unexpected negative IconId decode: %d", ch.Icon)
	}
	if ch.StorageQuota == nil || *ch.StorageQuota != ^uint32(0) {
		t.Fatalf("expected storage quota -1 to decode cleanly as max uint32, got %v", ch.StorageQuota)
	}
}

func TestClientEnterViewArrayField(t *testing.T) {
	raw := `notifycliententerview reasonid=0 ctid=1 cfid=0 clid=5 client_database_id=12 client_nickname=Bob client_type=0 client_unique_identifier=xyz= client_servergroups=6,7,8 client_talk_request=1700000000`
	cmd := command.Parse(raw)
	items, err := ParseClientEnterView(cmd)
	if err != nil || len(items) != 1 {
		t.Fatalf("ParseClientEnterView: %v", err)
	}
	ev := items[0]
	if ev.ClientId != 5 || ev.DatabaseId != 12 || ev.Name != "Bob" || ev.ClientType != ClientTypeNormal {
		t.Fatalf("unexpected client enter view: %+v", ev)
	}
	if len(ev.ServerGroups) != 3 || ev.ServerGroups[0] != 6 || ev.ServerGroups[1] != 7 || ev.ServerGroups[2] != 8 {
		t.Fatalf("unexpected ServerGroups: %v", ev.ServerGroups)
	}
	if ev.TalkPowerRequestTime.Time().Unix() != 1700000000 {
		t.Fatalf("unexpected DateTime conversion: %v", ev.TalkPowerRequestTime.Time())
	}
}

func TestDecodeS2CLowVsNormalAndUnknown(t *testing.T) {
	cmdNormal := command.Parse(`notifychanneledited cid=2 reasonid=10 channel_name=Renamed`)
	msgs, known, err := DecodeS2C(cmdNormal)
	if err != nil || !known || len(msgs) != 1 {
		t.Fatalf("normal notifychanneledited: err=%v known=%v len=%d", err, known, len(msgs))
	}
	ce, ok := msgs[0].(*ChannelEdited)
	if !ok || ce.ChannelId != 2 || ce.Name == nil || *ce.Name != "Renamed" {
		t.Fatalf("expected *ChannelEdited, got %T %+v", msgs[0], msgs[0])
	}

	cmdLow := command.Parse(`notifychanneledited cid=2 reasonid=10 channel_description=Hi\sthere`)
	cmdLow.IsLow = true
	msgsLow, known, err := DecodeS2C(cmdLow)
	if err != nil || !known || len(msgsLow) != 1 {
		t.Fatalf("low notifychanneledited: err=%v known=%v len=%d", err, known, len(msgsLow))
	}
	cel, ok := msgsLow[0].(*ChannelEditedLow)
	if !ok || cel.ChannelId != 2 || cel.Description == nil || *cel.Description != "Hi there" {
		t.Fatalf("expected *ChannelEditedLow, got %T %+v", msgsLow[0], msgsLow[0])
	}

	cmdUnknown := command.Parse(`notifyfuturefeature foo=bar`)
	msgsUnk, known, err := DecodeS2C(cmdUnknown)
	if err != nil || known || msgsUnk != nil {
		t.Fatalf("expected unknown command to return (nil, false, nil), got (%v, %v, %v)", msgsUnk, known, err)
	}
}

func TestC2SEncodingAndRoundTrip(t *testing.T) {
	upd := &ClientUpdate{
		Name:        Ptr("New Nick"),
		InputMuted:  Ptr(true),
		AwayMessage: Ptr(""), // explicitly clear away message -> bare key without '='
	}
	got := upd.EncodeString()
	want := `clientupdate client_nickname=New\sNick client_input_muted=1 client_away_message`
	if got != want {
		t.Fatalf("ClientUpdate encode:\n got: %s\nwant: %s", got, want)
	}

	// Verify return_code attachment
	withRC := upd.Encode().WithReturnCode("rc:1").String()
	if !strings.HasSuffix(withRC, " return_code=rc:1") {
		t.Fatalf("unexpected WithReturnCode output: %s", withRC)
	}

	// SendTextMessage
	msg := &SendTextMessage{
		Target:         TextMessageTargetModeClient,
		TargetClientId: Ptr(ClientId(42)),
		Message:        "hello world|test",
	}
	if s := msg.EncodeString(); s != `sendtextmessage targetmode=1 target=42 msg=hello\sworld\ptest` {
		t.Fatalf("unexpected SendTextMessage wire: %s", s)
	}

	// SetConnectionInfo float formatting
	sci := &SetConnectionInfo{
		Ping:          DurationMillisecondsFloat(12.5),
		PingDeviation: DurationMillisecondsFloat(0.25),
	}
	if sci.Ping.Duration() != 12500*time.Microsecond {
		t.Fatalf("unexpected DurationMillisecondsFloat: %v", sci.Ping.Duration())
	}
	sciWire := sci.EncodeString()
	if !strings.Contains(sciWire, "connection_ping=12.5000") || !strings.Contains(sciWire, "connection_ping_deviation=0.2500") {
		t.Fatalf("unexpected SetConnectionInfo float format: %s", sciWire)
	}

	// Disconnect
	disc := &Disconnect{
		Reason:        Ptr(ReasonClientdisconnect),
		ReasonMessage: Ptr("bye!"),
	}
	if s := disc.EncodeString(); s != `clientdisconnect reasonid=8 reasonmsg=bye!` {
		t.Fatalf("unexpected Disconnect wire: %s", s)
	}
}
