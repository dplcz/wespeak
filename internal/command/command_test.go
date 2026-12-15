package command

import "testing"

func TestEscapeUnescape(t *testing.T) {
	in := `Hello World / pipe | slash \ line` + "\n" + `tab` + "\t" + `end`
	esc := Escape(in)
	want := `Hello\sWorld\s\/\spipe\s\p\sslash\s\\\sline\ntab\tend`
	if esc != want {
		t.Fatalf("Escape mismatch:\n got: %s\nwant: %s", esc, want)
	}
	if back := Unescape(esc); back != in {
		t.Fatalf("Unescape mismatch:\n got: %q\nwant: %q", back, in)
	}
}

func TestParseAndBuilder(t *testing.T) {
	raw := `channellist cid=1 cpid=0 channel_name=Default\sChannel channel_topic|cid=2 cpid=0 channel_name=AFK\sRoom channel_topic=Be\sRight\sBack`
	cmd := Parse(raw)
	if cmd.Name != "channellist" {
		t.Fatalf("name = %q", cmd.Name)
	}
	if len(cmd.Rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(cmd.Rows))
	}
	if cmd.Rows[0].GetString("channel_name") != "Default Channel" {
		t.Fatalf("row0 channel_name = %q", cmd.Rows[0].GetString("channel_name"))
	}
	if _, ok := cmd.Rows[0].Get("channel_topic"); !ok {
		t.Fatalf("row0 bare key channel_topic missing")
	}
	if cmd.Rows[1].GetInt("cid") != 2 || cmd.Rows[1].GetString("channel_topic") != "Be Right Back" {
		t.Fatalf("row1 unexpected: %+v", cmd.Rows[1])
	}

	built := NewBuilder("clientinit").
		Param("client_nickname", "Go Bot").
		ParamBool("client_input_hardware", true).
		Param("client_meta_data", "").
		ParamUint("client_key_offset", 42).
		String()
	want := `clientinit client_nickname=Go\sBot client_input_hardware=1 client_meta_data client_key_offset=42`
	if built != want {
		t.Fatalf("Builder mismatch:\n got: %s\nwant: %s", built, want)
	}

	if back := cmd.String(); back != raw {
		t.Fatalf("Command.String round-trip mismatch:\n got: %s\nwant: %s", back, raw)
	}

	withRC := cmd.WithReturnCode("rc:7").String()
	wantRC := `channellist cid=1 cpid=0 channel_name=Default\sChannel channel_topic return_code=rc:7|cid=2 cpid=0 channel_name=AFK\sRoom channel_topic=Be\sRight\sBack`
	if withRC != wantRC {
		t.Fatalf("WithReturnCode mismatch:\n got: %s\nwant: %s", withRC, wantRC)
	}
	if app := AppendReturnCode(raw, "rc:7"); app != wantRC {
		t.Fatalf("AppendReturnCode mismatch:\n got: %s\nwant: %s", app, wantRC)
	}

	flagCmd := NewBuilder("servergroupclientlist").ParamUint("sgid", 6).Flag("names").ParamFloat("ping", 1.5, 4).String()
	if flagCmd != "servergroupclientlist sgid=6 -names ping=1.5000" {
		t.Fatalf("unexpected flag/float builder: %s", flagCmd)
	}
}
